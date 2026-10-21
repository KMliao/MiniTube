package infrastructure

import (
	"MiniTube/internal/interaction/domain"
	"context"
	"fmt"

	"gorm.io/gorm"
)

// 对domain接口的实现
// 注意,只有评论这个有实体的东西使用了gorm方法提供的api操作数据库
// 点赞和关注都是让gorm直接执行sql语句做的, 没有实体的东西写sql语句更直白. 且有些幂等的操作sql语句不会报错

type InteractionRepository struct {
	// 持有一个gormDB对象即可
	db *gorm.DB
}

func NewInteractionRepository(db *gorm.DB) *InteractionRepository {
	return &InteractionRepository{db: db}
}

// 点赞的方法
// 1.幂等点赞，点多少次都一样
// 重点，表结构中定义了UNIQUE KEY uk_video_likes_user_video (user_id, video_id)
// 相当于自己定义了一个复合Key，取名叫uk_video_likes_user_video，且数据库会为它自动建立索引
func (r *InteractionRepository) InsertLike(ctx context.Context, userID, videoID int64) error {
	// 带ctx执行sql语句，ON DUPLICATE KEY UPDATE id = id 的意思是什么都不做
	// 这样当第二次点赞时也不会报错，实现幂等点赞且不用处理错误
	err := r.db.WithContext(ctx).Exec(
		"INSERT INTO video_likes (user_id, video_id) VALUE (?, ?) ON DUPLICATE KEY UPDATE id = id ",
		userID, videoID).Error
	if err != nil {
		return fmt.Errorf("插入用户%d对视频%d点赞: %w", userID, videoID, err)
	}
	return nil
}

// 2.幂等取消点赞，删不到点赞影响行数为0，说明已经取消过了，不视为错误
func (r *InteractionRepository) DeleteLike(ctx context.Context, userID, videoID int64) error {
	if err := r.db.WithContext(ctx).Exec(
		"DELETE FROM video_likes WHERE user_id = ? AND video_id = ?",
		userID, videoID).Error; err != nil {
		return fmt.Errorf("取消用户%d对视频%d的点赞: %w", userID, videoID, err)
	}
	return nil
}

// 3.统计某个视频的点赞总数
func (r *InteractionRepository) CountLikes(ctx context.Context, videoID int64) (int64, error) {
	// gorm用.Scan(某个指针)把查询结果塞进单变量里面，可以是一个变量或者一个结构体（对应一行数据）
	// 之前碰到的.Find(某个切片指针)对应多行查询结果的拿取方法，塞一个切片指针进去
	var count int64
	err := r.db.WithContext(ctx).Raw(
		"SELECT COUNT(*) FROM video_likes WHERE video_id = ?", videoID).
		Scan(&count).Error
	if err != nil {
		return 0, fmt.Errorf("统计视频%d的点赞数: %w", videoID, err)
	}
	return count, nil
}

// 关注的方法,跟点赞一模一样
// 1.幂等关注
// follower是发起关注的人，followee是被关注的人
func (r *InteractionRepository) InsertFollow(ctx context.Context, followerID, followeeID int64) error {
	err := r.db.WithContext(ctx).Exec(
		"INSERT INTO follows (follower_id, followee_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE id = id",
		followerID, followeeID).Error
	if err != nil {
		return fmt.Errorf("插入关注关系 %d -> %d: %w", followerID, followeeID, err)
	}
	return nil
}

// 2.幂等取关
func (r *InteractionRepository) DeleteFollow(ctx context.Context, followerID, followeeID int64) error {
	if err := r.db.WithContext(ctx).Exec(
		"DELETE FROM follows WHERE follower_id = ? AND followee_id = ?",
		followerID, followeeID).Error; err != nil {
		return fmt.Errorf("删除关注关系 %d -> %d: %w", followerID, followeeID, err)
	}
	return nil
}

// 评论的方法
// 1.给某个视频评论，这个就不要幂等了，重复评论等于多条评论
// 用户id和视频id在comment实体内部了，所以不用传，直接往数据库评论表里插
func (r *InteractionRepository) InsertComment(ctx context.Context, c *domain.Comment) error {
	if err := r.db.WithContext(ctx).Create(c).Error; err != nil {
		return fmt.Errorf("给视频%d插入用户%d的评论: %w", c.VideoID, c.UserID, err)
	}
	return nil
}

// 2.返回某个视频的一页评论，游标分页，按评论id降序，相当于让新的评论在前面
// 这里只管返回[]domain.Comment，由application进一步包装成业务分页形状
func (r *InteractionRepository) ListComments(ctx context.Context, videoID, cursor int64, limit int) ([]domain.Comment, error) {
	// 先拼查询条件，再根据cursor判断是不是第一页来决定要不要滤掉id大于cursor的评论
	// 注意条件里有两个id，按视频id筛出来评论和按评论id降序排序
	// 多取一条用来判断hasmore是否为true
	q := r.db.Where("video_id = ?", videoID).Order("id DESC").Limit(limit + 1)
	if cursor > 0 {
		// 别忘了赋值回来，链式执行断了就要记得赋值回来
		// 还有别忘了写？占位符，不是直接id < cursor
		q = q.Where("id < ?", cursor)
	}
	var comments []domain.Comment
	if err := q.Find(&comments).Error; err != nil {
		return nil, fmt.Errorf("获取视频%d的一页评论: %w", videoID, err)
	}
	return comments, nil
}