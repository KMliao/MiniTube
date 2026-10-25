package infrastructure

// 涉及访问“redis”的domain接口放在这个infra里面实现
// 具体来说只服务一个事情, 负责实现HOT流中的HotViewCounter接口，实现从Redis中拿到对应视频的浏览量
// 回忆一下，浏览量是以ZSet的形式持久存在redis里的，视频id是member，分数是浏览量
// 所以浏览量实际上不需要申请别的业务的服务，直接从redis读取就可以

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"
	"strconv"
	"github.com/redis/go-redis/v9"
)

// 存浏览量的ZSet在redis中的Key，之前是在internal\video\infrastructure\view_counter_redis.go中定义的
// 这里也声明为常量方便使用
const viewKey = "view:videos:v1"

type RedisHotViewCounter struct {
	rdb *redis.Client
}

func NewRedisHotViewCounter(rdb *redis.Client) *RedisHotViewCounter {
	return &RedisHotViewCounter{rdb: rdb}
}

// 实现接口方法ViewCounts，传入一批视频id，返回一个视频id与浏览量的map
func (r *RedisHotViewCounter) ViewCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error) {
	// 准备浏览量map坑位
	out := make(map[int64]int64, len(videoIDs))
	// 兜底
	if len(videoIDs) == 0 {
		return out, nil
	}
	// 使用pipeline去批量读redis，一次读要消耗一次网络往返时间
	// 它把很多条 Redis 命令先在客户端排队，最后一次通过网络发出去，然后一次性读取所有命令的返回结果，用来减少多次网络往返
	pipe := r.rdb.Pipeline()
	// 声明*redis.FloatCmd类型的切片用来暂存pipeline中的每一条命令，后续可以用它进一步得到输出结果和err
	// 为了执行命令后能拿到后续的结果，所以是指针类型
	cmds := make([]*redis.FloatCmd, len(videoIDs))
	for i, id := range videoIDs {
		// 给pipeline给传入的每一个视频id登记一条命令，并存入cmds中
		cmds[i] = pipe.ZScore(ctx, viewKey, strconv.FormatInt(id, 10))
	}
	// 执行pipeline
	_, err := pipe.Exec(ctx)
	// err != redis.Nil是指浏览表还不存在的时候不算错，存在了又出错才算出错
	if err != nil && err != redis.Nil {
		return nil, fmt.Errorf("redis批量读取视频浏览量: %w", err)
	}
	// 执行完了遍历cmds中登记的命令,加一个.Result()拿到浏览量和err
	for i, id := range videoIDs {
		score, err := cmds[i].Result()
		// 假如错误是redis.Nil说明redis里没有这个视频，它还没被播放过，浏览量给个0
		if err == redis.Nil {
			out[id] = 0
			continue
		}
		// 其他错误是真正的 Redis/网络/协议错误，要交给上层记录
		if err != nil {
			return nil, fmt.Errorf("读取视频%d的浏览量: %w", id, err)
		}
		// 浏览量从float64转回int64记录到map中
		out[id] = int64(score)
	}
	// 返回 视频id -> 浏览量 的map表
	return out, nil
}

// 编译期检查,确保这个infra确实实现了domain里的接口
var _ domain.HotViewCounter = (*RedisHotViewCounter)(nil)
