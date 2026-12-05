package infrastructure

import (
	// 改个名叫amqp方便写
	"MiniTube/internal/video/domain"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	amqp "github.com/rabbitmq/amqp091-go"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

// 包含M05阶段对media的domain中定义的生产者接口的实现，但是domain中不包含消费者的接口实现，逻辑放在了这里
// 由消费者指定一个handler接口，包含处理转码任务和记录视频转码失败两个方法，这属于业务操作，由application来实现两个函数（media_service.go），main函数注入
// 使用rabbitMQ将耗时的转码任务解耦出来,这里将完成转码任务的生产者和消费者的编写
//   - RabbitMQMediaPublisher：API 侧发布转码任务，开启生产者发布消息确认
//   - RabbitMQMediaConsumer：Worker 侧消费，manual Ack + 有限重试 + DLQ
// 补充知识：Confirm(false) 开启的是 Publisher Confirm 模式，是通道级别的，用来确认“API 发布的消息已经被 RabbitMQ 接收”，和消费侧自动确认区分开
// 另外一个东西是Qos，这个也是通道级别的，但是这个是消费者所用通道配置
// 生产者和消费者应该使用不同的通道，就是各自从conn中拿一个出来，配置所需的东西，这些配置都不是队列/交换机的属性，只影响通过这条通道进行的发布/消费行为

// 队列/交换机/配置常量
const (
	// 转码主队列和交换机
	mediaQueue           = "media.transcode"
	mediaExchange        = "minitube.media"
	mediaClaimRetryQueue = "media.transcode.claim-retry"
	// 死信队列和死信交换机
	mediaDLQ = "media.transcode.dlq"
	mediaDLX = "minitube.media.dlx"
	// 转码路由键
	mediaRoutingKey = "transcode"
	// retryCountHeader 自增计数：失败重发布时携带，达到上限进 DLQ
	retryCountHeader = "x-retry-count"
)

// 幂等声明交换机/队列，并且绑定队列到交换机上，不会因为用了不同的channel来声明就变成两套队列
// 发布者和消费者都调用一下这个函数，这样谁先启动就无所谓
func declareMediaTopology(ch *amqp.Channel) error {
	// 主交换机和死信交换机的声明
	// 路由模式下配置为direct，且绑定队列到交换机上时需要指定key来让交换机知道消息往哪里投
	if err := ch.ExchangeDeclare(mediaExchange, "direct", true, false, false, false, nil); err != nil {
		return fmt.Errorf("声明转码交换机: %w", err)
	}
	if err := ch.ExchangeDeclare(mediaDLX, "direct", true, false, false, false, nil); err != nil {
		return fmt.Errorf("声明死信交换机: %w", err)
	}
	// 主队列和死信队列的声明，只声明，所以返回值里的队列丢掉
	if _, err := ch.QueueDeclare(mediaQueue, true, false, false, false, amqp.Table{
		// 给主队列配置死信交换机，失败的消息投递到死信交换机中
		"x-dead-letter-exchange": mediaDLX,
	}); err != nil {
		return fmt.Errorf("声明转码队列: %w", err)
	}
	if _, err := ch.QueueDeclare(mediaDLQ, true, false, false, false, nil); err != nil {
		return fmt.Errorf("声明死信队列: %w", err)
	}
	// 领取冲突消息先进入延迟队列，租约到期后通过死信路由回到主队列重新竞争。
	if _, err := ch.QueueDeclare(mediaClaimRetryQueue, true, false, false, false, amqp.Table{
		"x-dead-letter-exchange":    mediaExchange,
		"x-dead-letter-routing-key": mediaRoutingKey,
	}); err != nil {
		return fmt.Errorf("声明转码领取冲突延迟队列: %w", err)
	}
	// 分别绑定主队列和死信队列到交换机上
	// 它们的key相同，但是交换机不同，所以没问题
	if err := ch.QueueBind(mediaQueue, mediaRoutingKey, mediaExchange, false, nil); err != nil {
		return fmt.Errorf("绑定主队列: %w", err)
	}
	if err := ch.QueueBind(mediaDLQ, mediaRoutingKey, mediaDLX, false, nil); err != nil {
		return fmt.Errorf("绑定死信队列: %w", err)
	}
	return nil
}

// 转码任务发布者
type RabbitMQMediaPublisher struct {
	// 持有一个 amqp.Channel 对象，用来发布任务
	ch *amqp.Channel
	// 因为同一个通道产生的发布任务不是并发安全的，所以引入互斥锁让它能串行发布，吞吐量会低一点
	mu sync.Mutex
}

// 传入amqp连接，进一步从里面拿出通道建立一个转码任务发布者
func NewRabbitMQMediaPublisher(conn *amqp.Connection) (*RabbitMQMediaPublisher, error) {
	// 拿通道
	ch, err := conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("获取转码任务发布者通道: %w", err)
	}
	// 幂等声明交换机/队列，并且绑定队列到交换机上
	if err := declareMediaTopology(ch); err != nil {
		ch.Close()
		return nil, err
	}
	// 开启发布消息确认，这样才能确认消息是真的投出去了，跟消费者的自动确认分开
	// 仅影响这个channel中的publish行为,不会影响到其他发布者/消费者
	// 它也不是交换机/队列的属性
	if err := ch.Confirm(false); err != nil {
		ch.Close()
		return nil, fmt.Errorf("开启发布消息确认模式: %w", err)
	}
	return &RabbitMQMediaPublisher{ch: ch}, nil
}

// 实现发布任务接口
// 发布任务并等到 broker 回执才算成功
func (p *RabbitMQMediaPublisher) PublishTranscodeJob(ctx context.Context, job domain.TranscodeJob) error {
	// 把消息体序列化，得到[]byte类型的消息体，刚好就是rabbitMQ要求的样子
	body, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("序列化转码消息体: %w", err)
	}
	// 加锁
	p.mu.Lock()
	// 发布任务结束时解锁
	defer p.mu.Unlock()
	// 记住这个用法，有ctx + confirm 的时候用PublishWithDeferredConfirmWithContext而不是Publish
	confirm, err := p.ch.PublishWithDeferredConfirmWithContext(
		ctx,
		mediaExchange,
		mediaRoutingKey,
		false,
		false,
		amqp.Publishing{
			ContentType: "application/json",
			// 配合消息队列持久化可以扛重启
			DeliveryMode: amqp.Persistent,
			MessageId:    job.EventID,
			Timestamp:    time.Now(),
			Body:         body,
		})
	if err != nil {
		return fmt.Errorf("发布转码任务: %w", err)
	}
	// 等待broker的发布消息确认
	ok, err := confirm.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("等待发布消息确认: %w", err)
	}
	if !ok {
		// broker极少见内部异常，但按失败处理：调用方决定重试或记对账日志。
		return fmt.Errorf("发布转码任务: broker nacked event %s", job.EventID)
	}
	return nil
}

// 转码消息处理接口，它会在application中被实现
// 它负责承担视频转码的业务操作，表示需要某几种业务操作来完成转码和重试次数耗尽后标记失败
// 接口位置不是由 MQ 的生产者/消费者身份决定的，而是由依赖方向决定的
// TranscodeJobPublisher 是 application 需要的出站端口，所以放 domain
// MediaJobHandler 是 RabbitMQ consumer 需要的入站处理边界，而且目前只有这个 consumer 使用
// 所以放在 infra 更符合 Go 的“小接口、按需定义”
// 就一句话,如果接口不会被很多人使用,直接原地定义就行,不一定放在domain中
type MediaJobHandler interface {
	ProcessJob(ctx context.Context, job domain.TranscodeJob) error
	MarkFailed(ctx context.Context, videoID int64) error
}

// 转码任务消费者
type RabbitMQMediaConsumer struct {
	conn *amqp.Connection
	// 持有一个转码消息处理接口对象,使用它完成转码业务操作
	handler    MediaJobHandler
	maxRetry   int
	jobTimeout time.Duration
}

func NewRabbitMQMediaConsumer(conn *amqp.Connection, handler MediaJobHandler, maxRetry int, jobTimeout time.Duration) *RabbitMQMediaConsumer {
	// 一些数值校验，不合规就给一个默认值
	if maxRetry <= 0 {
		maxRetry = 3
	}
	if jobTimeout <= 0 {
		jobTimeout = 5 * time.Minute
	}
	return &RabbitMQMediaConsumer{conn: conn, handler: handler, maxRetry: maxRetry, jobTimeout: jobTimeout}
}

// 从消息header中读取重试次数，如果没有则视为第一次失败，返回0
func deliveryRetryCount(d amqp.Delivery) int {
	if v, ok := d.Headers[retryCountHeader].(int64); ok {
		return int(v)
	}
	return 0
}

// 把消息投递到死信队列的方法，额外传入一个reason记录投递的原因
func publishToDLQ(ctx context.Context, ch *amqp.Channel, d amqp.Delivery, reason string) error {
	// 消息的header附带一些消息的相关信息，拿出来
	headers := d.Headers
	// 如果没有header就手动加一个
	if headers == nil {
		headers = amqp.Table{}
	}
	// 把为什么投递到死信队列的理由写上
	headers["x-death-reason"] = reason
	// 依然是带ctx和confirm的投递
	confirm, err := ch.PublishWithDeferredConfirmWithContext(ctx,
		mediaDLX, mediaRoutingKey, false, false,
		amqp.Publishing{
			ContentType:  d.ContentType,
			DeliveryMode: amqp.Persistent,
			MessageId:    d.MessageId,
			Headers:      headers,
			Body:         d.Body,
		})
	if err != nil {
		return fmt.Errorf("投递死信队列: %w", err)
	}
	// 等投递确认
	ok, err := confirm.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("等待死信投递确认: %w", err)
	}
	if !ok {
		return fmt.Errorf("死信投递失败")
	}
	return nil
}

// 带计数的重发布任务，由外层维护重试次数，这里面只负责往header中记录重试次数
func republishWithRetryCount(ctx context.Context, ch *amqp.Channel, d amqp.Delivery, nextRetry int) error {
	// 拿出header，用来更新重试次数
	headers := d.Headers
	if headers == nil {
		// 没有就加一个空的header
		headers = amqp.Table{}
	}
	// 维护重试次数
	headers[retryCountHeader] = int64(nextRetry)
	// 带ctx和带投递确认，重新投递任务
	confirm, err := ch.PublishWithDeferredConfirmWithContext(ctx,
		mediaExchange, mediaRoutingKey, false, false,
		amqp.Publishing{
			ContentType:  d.ContentType,
			DeliveryMode: amqp.Persistent,
			MessageId:    d.MessageId,
			Headers:      headers,
			Body:         d.Body,
		})
	if err != nil {
		return fmt.Errorf("重新发布转码任务b: %w", err)
	}
	ok, err := confirm.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("等待重投转码任务确认: %w", err)
	}
	if !ok {
		return fmt.Errorf("转码任务重投失败")
	}
	return nil
}

// republishAfterClaimLease 暂存重复任务直到当前领取租约结束，不增加业务转码失败次数。
func republishAfterClaimLease(ctx context.Context, ch *amqp.Channel, d amqp.Delivery, delay time.Duration) error {
	if delay <= 0 {
		delay = time.Second
	}
	delayMilliseconds := delay.Milliseconds()
	if time.Duration(delayMilliseconds)*time.Millisecond < delay {
		delayMilliseconds++
	}
	if delayMilliseconds < 1 {
		delayMilliseconds = 1
	}

	confirm, err := ch.PublishWithDeferredConfirmWithContext(
		ctx,
		"", mediaClaimRetryQueue, false, false,
		amqp.Publishing{
			ContentType:  d.ContentType,
			DeliveryMode: amqp.Persistent,
			MessageId:    d.MessageId,
			Headers:      d.Headers,
			Expiration:   strconv.FormatInt(delayMilliseconds, 10),
			Body:         d.Body,
		},
	)
	if err != nil {
		return fmt.Errorf("延迟重投已被领取的转码任务: %w", err)
	}
	ok, err := confirm.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("等待领取冲突重投确认: %w", err)
	}
	if !ok {
		return fmt.Errorf("领取冲突重投被 broker 拒绝")
	}
	return nil
}

// 一个转码任务的生命周期，调用到上面的 读重试次数 + 带计数重发布 + 投递死信的三个函数
func (c *RabbitMQMediaConsumer) handle(ctx context.Context, ch *amqp.Channel, d amqp.Delivery) {
	// 准备一个转码消息体，把消息中的消息体反序列化到上面解码
	var job domain.TranscodeJob
	if err := json.Unmarshal(d.Body, &job); err != nil || job.VideoID == 0 {
		// 解码错误或者视频id不合法直接丢进死信队列
		slog.Error("“毒信”，投递到死信队列中", "message_id", d.MessageId, "error", err)
		if dlqErr := publishToDLQ(ctx, ch, d, "毒信"); err != nil {
			// 连死信都投不出去,那就稍后重试
			slog.Error("死信投递失败", "error", dlqErr)
			return
		}
		// 投到死信队列了,确认一下然后返回
		_ = d.Ack(false)
		return
	}
	// 消息合法,从这里开始处理转码
	// handler接口中的两个方法就派上用场了
	processJobERR := c.handler.ProcessJob(ctx, job)
	if processJobERR == nil {
		// 注意是err == nil，说明没问题，那么就尝试确认消息
		if ackErr := d.Ack(false); ackErr != nil {
			slog.Error("确认转码任务失败", "event_id", job.EventID, "error", ackErr)
		}
		return
	}
	var claimBusy *domain.TranscodeClaimBusyError
	if errors.As(processJobERR, &claimBusy) {
		// 有效租约代表其他 worker 正在处理；延迟副本不计入转码失败重试次数。
		delay := claimBusy.RetryAfter + 250*time.Millisecond
		if err := republishAfterClaimLease(ctx, ch, d, delay); err != nil {
			slog.Error("延迟重投领取冲突任务失败", "event_id", job.EventID, "error", err)
			_ = d.Nack(false, true)
			return
		}
		if err := d.Ack(false); err != nil {
			slog.Error("确认已延迟的重复转码任务失败", "event_id", job.EventID, "error", err)
		}
		return
	}
	// 能到这里就说明转码任务有问题，尝试有限重发布
	// 不要requeue，requeue 会立刻回到队头，会无限循环，重发布则会送到队尾
	// 先读取当前重试次数, 判读要不要继续重试
	retry := deliveryRetryCount(d)
	if retry < c.maxRetry {
		// 重发布，并且传入当前重试次数+1
		republishErr := republishWithRetryCount(ctx, ch, d, retry+1)
		if republishErr != nil {
			// 说明重投失败，那就将消息Nack，稍后重投
			slog.Error("重发布转码任务失败; nacking", "event_id", job.EventID, "error", republishErr)
			_ = d.Nack(false, false)
			return
		}
		// 重投成功，确认当前消息并返回
		_ = d.Ack(false)
		slog.Warn("转码任务失败，将会重试", "event_id", job.EventID, "video_id", job.VideoID, "attempt", retry+1, "error", processJobERR)
		return
	}
	// 到这里说明重试次数超限，那么直接进死信队列
	// 调用handler接口中的第二个函数MarkFailed，刷新数据库状态为failed
	// 别忘了确认当前消息，每次确认都放在每个阶段处理的最后一行，确保确认之前要做的事都做完了
	slog.Error("达到重试上限，投递到死信队列", "event_id", job.EventID, "video_id", job.VideoID, "error", processJobERR)
	if dlqErr := publishToDLQ(ctx, ch, d, "达到重试上限"); dlqErr != nil {
		slog.Error("死信投递失败; leaving unacked", "event_id", job.EventID, "error", dlqErr)
		return
	}
	if markErr := c.handler.MarkFailed(ctx, job.VideoID); markErr != nil {
		// 标记failed失败的操作失败了只影响可见状态，记日志即可
		slog.Error("标记视频转码失败失败", "video_id", job.VideoID, "error", markErr)
	}
	_ = d.Ack(false)
}

// 消费者的启动方法，无限循环持续运行直到ctx取消或连接异常
// 内部调用上面给RabbitMQMediaConsumer附加的handle方法完成转码任务
func (c *RabbitMQMediaConsumer) Run(ctx context.Context) error {
	ch, err := c.conn.Channel()
	if err != nil {
		return fmt.Errorf("获取消费者通道: %w", err)
	}
	defer ch.Close()
	if err := declareMediaTopology(ch); err != nil {
		return err
	}
	// 设置Qos，让消费者最多持有一条未确认完成的转码任务
	// 通道级别，影响这个通道中产生的所有消费行为
	if err := ch.Qos(1, 0, false); err != nil {
		return fmt.Errorf("设置Qos: %w", err)
	}
	// 设置发布确认！重试重发/死信投递都在这个通道上用
	if err := ch.Confirm(false); err != nil {
		return fmt.Errorf("设置消费通道为confirm模式: %w", err)
	}
	// 消费，第一个false是关闭自动确认，采用手动确认，返回一个chan，消费者就监听这个chan，从里面等任务
	deliveries, err := ch.Consume(mediaQueue, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("消费转码队列: %w", err)
	}
	// 精华所在,启动无限循环，循环中监听两种异常情况
	// 引入一个sync.WaitGroup,相当于一个在途任务计数器,用它实现指定位置阻塞
	// case1,顶级上下文被取消,意味着程序要退出了,此时不能跟着程序退出,要等在途的任务处理完,但是不再接受新任务
	// case2,消费chan被取消,说明amqp连接断开了之类的,处理方式跟第一种情况类似,要等在途的任务处理完,但是不再接受新任务
	// 若不是这两种情况，就wg.Add(1)，正常处理转码任务，处理完了wg.Done()，这个方法和Add成对出现，正常处理的逻辑跟case2可合并写一起
	// 如何实现在途任务不跟着顶级上下文一起取消？context.WithoutCancel可实现，就是戒断了从顶级上下文派生出来的取消牵连
	var wg sync.WaitGroup
	for {
		select {
		// 第一种情况
		// ctx.Done() 返回的是一个 channel，平时不会有人往里面发值
		// context 取消时，这个 channel 会被 close，如果close，尝试从里面取值就会立刻返回零值，这个case就可以被命中
		// 其他情况下都是被阻塞，就不命中
		case <-ctx.Done():
			// 阻塞在这里，等在途任务结束
			wg.Wait()
			// 到这里说明在途任务结束了，返回
			return nil
		case d, ok := <-deliveries:
			if !ok {
				// 说明消费通道被关闭了，阻塞等在途任务结束
				wg.Wait()
				return fmt.Errorf("转码任务消费通道关闭")
			}
			// 通道没关就正常处理转码
			wg.Add(1)
			// *重点，context.WithoutCancel让在途任务不跟着顶级上下文一起取消
			// 从顶级上下文派生出来一个截断了取消链的上下文，并且套上转码timeout
			// 这个上下文只会在超时/手动取消时取消，不再跟着顶级上下文走
			jobCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.jobTimeout)
			// *重点，启动一个线程去单独做转码任务，函数只做任务发布，不做具体的转码
			go func(d amqp.Delivery) {
				// 退出时在途任务计数减一 + 手动取消在途任务上下文
				defer wg.Done()
				defer cancel()
				c.handle(jobCtx, ch, d)
			}(d)
		}
	}
}
