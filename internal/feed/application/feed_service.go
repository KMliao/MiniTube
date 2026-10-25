package application

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"
	"log/slog"
	"sort"
	"time"
)

const (
	// 关注流支持翻页：不传 limit 用默认，传太大就限制到上限
	defaultFollowingPageSize = 20
	maxFollowingPageSize     = 50
	// Hot流的时间周期，目前是7天热榜
	hotWindowDays = 7
	// Hot流候选视频最多拿1000条，给更多视频参与机会，同时明确限制刷新成本
	hotCandidateLimit = 1000
	// 最终的Hot榜坑位有50个
	hotBoardSize = 50
)

type FeedService struct {
	// 关注流infra接口，提供关注流的全部能力
	following domain.FollowingFeedRepository
	// 下面都是Hot流的
	// 1.浏览量读取infra接口
	views domain.HotViewCounter
	// 2.数据库读取接口, 榜刷新取候选，和按ID回填FeedVideo
	hotStore domain.HotFeedStore
	// 3.热榜接口，重建热榜和获取热榜视频
	ranking domain.HotFeedRanking
	// now 抽成函数是为了测试时固定时间，验证时间衰减。
	now func() time.Time
}

func NewFeedService(
	following domain.FollowingFeedRepository,
	hotStore domain.HotFeedStore,
	ranking domain.HotFeedRanking,
	views domain.HotViewCounter,
) *FeedService {
	return &FeedService{
		following: following,
		hotStore:  hotStore,
		ranking:   ranking,
		views:     views,
		now:       time.Now,
	}
}

// 规范关注流的页大小的工具函数
func normalizeFollowingLimit(limit int) int {
	if limit <= 0 {
		return defaultFollowingPageSize
	}
	if limit > maxFollowingPageSize {
		return maxFollowingPageSize
	}
	return limit
}

// 关注流分页业务形状
type FollowingPage struct {
	Items []domain.FeedVideo
	NextCursor int64
	HasMore bool
}

// 关注流获取分页数据
func (s *FeedService) Following(ctx context.Context, userID int64, cursor int64, limit int) (*FollowingPage, error) {
	limit = normalizeFollowingLimit(limit)

	// 返回最多 limit+1 条；多出的一条只用来判断 HasMore
	rows, err := s.following.ListFollowing(ctx, userID, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("获取用户%d的关注流视频分页: %w", userID, err)
	}
	page := &FollowingPage{Items: rows}
	// 若取到了limit+1条，hasmore为true，裁掉最后一条数据
	// 没取到，hasmore为false（刚好是零值），不裁掉最后一个数据
	if len(rows) > limit {
		page.HasMore = true
		page.Items = rows[:limit]
	}
	// 如果不是空的，就取最后一条数据的id作为nextcursor
	// 否则也让nextcursor保持零值, 刚好是0
	if n := len(page.Items); n > 0 {
		page.NextCursor = page.Items[n-1].ID
	}
	return page, nil
}

// Hot流读取当前热榜视频
func (s *FeedService) Hot(ctx context.Context) ([]domain.HotItem, error) {
	// 从Redis中读取出完整的热榜（entry是id + 分数的搭配）
	entries, err := s.ranking.Top(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取Redis热榜失败:%w", err)
	}
	// 把id打包一下，批量回源成FeedVideo形状
	// 注意，第二个参数是当前长度，第三个是容量
	// 如果忽略容量, 那么len(entries)会解释为当前长度, 会直接得到一个含有很多0的切片
	// 此时再往里append数据就错了,前面一堆无效数据
	ids := make([]int64, 0, len(entries))
	hotVideos := make([]domain.HotItem, 0, len(entries))
	for _, v := range entries {
		ids = append(ids, v.VideoID)
	}
	// 回源视频
	feedVideos, err := s.hotStore.VideosByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("将视频id回源为feedvideo失败:%w", err)
	}
	// 把每一个FeedVideo整理成一个视频id和FeedVideo的映射表
	byID := make(map[int64]domain.FeedVideo, len(feedVideos))
	for _, v := range feedVideos {
		byID[v.ID] = v
	}
	// 有了映射表之后，就可以按id给最终的domain.HotItem装配了
	// 目的是把热榜视频的形状从domain.HotRankingEntry进一步包装成domain.HotItem
	// 遍历entries，使用映射表去找到对应的feedvideo即可
	for _, entry := range entries {
		feedVideo, ok := byID[entry.VideoID]
		// 这个!ok的意思是，如果回源视频的时候发现视频被删了
		// 那映射表就会少一个，导致热榜最终也会少一个视频
		// 但是这个是可以接受的不一致, 下次榜单刷新就会从Redis中去掉不存在的视频
		if !ok {
			continue
		}
	 	hotVideos = append(hotVideos, domain.HotItem{
			Video: feedVideo,
			Score: entry.Score,
		})
	}
	return hotVideos, nil
}

// Hot流刷新热榜的方法
func (s *FeedService) RefreshHot(ctx context.Context) error {
	// 只统计最近 7 天发布的视频
	since := s.now().Add(-hotWindowDays * 24 * time.Hour)
	// 获取热榜候选视频
	candidates, err := s.hotStore.RecentPublished(ctx, since, hotCandidateLimit)
	if err != nil {
		return fmt.Errorf("获取热榜候选视频: %w", err)
	}
	// 收集所有候选视频 ID，然后批量从 Redis 读浏览量，拿到 map[视频id]浏览量 的映射表
	ids := make([]int64, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.VideoID)
	}
	views, err := s.views.ViewCounts(ctx, ids)
	if err != nil {
		return fmt.Errorf("读取候选视频的浏览量: %w", err)
	}
	// 现在手上有了HotCandidateStats（内部有视频id，点赞量和评论量） + 浏览量
	// 结合三种社交行为算分，将HotCandidateStats进一步打包为HotRankingEntry形状
	now := s.now()
	entries := make([]domain.HotRankingEntry, 0, len(candidates))
	for _, candidate := range candidates {
		score := domain.HotScore(
			views[candidate.VideoID],
			candidate.Likes,
			candidate.Comments,
			candidate.PublishedAt,
			now,
		)
		entries = append(entries, domain.HotRankingEntry{
			VideoID: candidate.VideoID,
			Score:   score,
		})
	}
	// 对HotRankingEntry排序，score 高在前；同分时 ID 大在前
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Score != entries[j].Score {
			return entries[i].Score > entries[j].Score
		}
		return entries[i].VideoID > entries[j].VideoID
	})
	// 榜单只保留固定 50 个坑位，裁剪一下
	if len(entries) > hotBoardSize {
		entries = entries[:hotBoardSize]
	}
	// 把整理好的entries传给Redis，实现热榜的无缝替换
	if err := s.ranking.Rebuild(ctx, entries); err != nil {
		return fmt.Errorf("更新Hot榜单: %w", err)
	}
	return nil
}

// 启动一个线程去做热榜定时刷新，由main函数在启动时调用，
func StartHotFeedRefresh(ctx context.Context, svc *FeedService, interval time.Duration, log *slog.Logger) {
	go func() {
		// 启动时先刷一次，否则 API 刚起来时热榜可能是空的。
		if err := svc.RefreshHot(ctx); err != nil {
			log.Warn("hot榜单启动时刷新", "error", err)
		}
		// 定时器，效果是每隔 interval，往一个 channel 发一个信号
		ticker := time.NewTicker(interval)
		// 线程退出时关闭定时器
		defer ticker.Stop()
		// 无限循环监听两种情况 
		for {
			select {
			// 1.主函数退出了，由主函数传入的上下文取消了，跟着主函数一起退出 
			case <-ctx.Done():
				return
			// 2.监听定时器那个定时chan，能拿到值就说明刷新间隔到了，于是尝试刷新 
			case <-ticker.C:
				// 刷榜失败不影响用户读旧榜，记录日志，等下个周期再试
				if err := svc.RefreshHot(ctx); err != nil {
					log.Warn("热榜刷新失败", "error", err)
				}
			}
		}
	}()
}