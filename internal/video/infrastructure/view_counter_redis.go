package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// 依托redis中的ZSet数据结构实现浏览表，即有序集合
// 是这个样子的：key -> 多个 member，每个 member 都有一个 score
const (
	viewCounterKey       = "videos:views"
	viewSessionKeyPrefix = "videos:view_sessions"
	viewSessionTTL       = 24 * time.Hour
)

// recordPlaybackScript 在 Redis 内原子地登记播放会话并递增浏览量，避免并发重试重复计数。
var recordPlaybackScript = redis.NewScript(`
if redis.call('SET', KEYS[1], '1', 'NX', 'EX', ARGV[1]) then
	return redis.call('ZINCRBY', KEYS[2], 1, ARGV[2])
end
return 0
`)

type RedisViewCounter struct {
	rdb *redis.Client
}

func NewRedisViewCounter(rdb *redis.Client) *RedisViewCounter {
	return &RedisViewCounter{rdb: rdb}
}

// IncrView 按调用增加一次浏览量，计数长期保存在共享 ZSet 中。
func (h *RedisViewCounter) IncrView(ctx context.Context, videoID int64) error {
	// 注意member要求string,所以把视频id转成string再传
	if err := h.rdb.ZIncrBy(ctx, viewCounterKey, 1, strconv.FormatInt(videoID, 10)).Err(); err != nil {
		return fmt.Errorf("给视频%d浏览量+1: %w", videoID, err)
	}
	return nil
}

// IncrViewOnce 对同一视频的同一播放会话只计数一次；去重标记保留 24 小时。
func (h *RedisViewCounter) IncrViewOnce(ctx context.Context, videoID int64, playbackSessionID string) error {
	if playbackSessionID == "" {
		return fmt.Errorf("播放会话ID不能为空")
	}

	videoMember := strconv.FormatInt(videoID, 10)
	sessionKey := fmt.Sprintf("%s:%s:%s", viewSessionKeyPrefix, videoMember, playbackSessionID)
	if err := recordPlaybackScript.Run(
		ctx,
		h.rdb,
		[]string{sessionKey, viewCounterKey},
		int64(viewSessionTTL/time.Second),
		videoMember,
	).Err(); err != nil {
		return fmt.Errorf("记录视频%d播放会话浏览量: %w", videoID, err)
	}
	return nil
}

// 编译期检查，必须完整实现 domain.ViewCounter。
var _ domain.ViewCounter = (*RedisViewCounter)(nil)
