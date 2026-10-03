package service

import (
	"MiniTube/internal/model"
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/description"
)

type VideoService struct {
	repo VideoRepository
}

type VideoRepository interface {
	Create(ctx context.Context, video *model.Video) error
	FindByID(ctx context.Context, id int64) (*model.Video, error)
	List(ctx context.Context, cursor int64, limit int) ([]model.Video, error)
	Save(ctx context.Context, video *model.Video) error
	Delete(ctx context.Context, id int64) error
}

func NewVideoService(repo VideoRepository) *VideoService {
	return &VideoService{repo: repo} 
}

// 上面都是User做过的事情了，Video这里多一个业务约束：页大小
// 如果前端要求的页大小超出限制，就返回最大上限
var (
	defaultPageSize = 20
	maxPageSize = 50
)

// 下面是业务逻辑

// 创建一条视频
// 参数不应该传*model.Video，要创建一个视频，怎么会有*model.Video，应该传入所有需要的信息，然后构造*model.Video入库并返回给上层
func (s *VideoService) Create(ctx context.Context, userID int64, title, description, coverURL, playURL string) (*model.Video, error) {
	video := &model.Video{
		Title: title,
		Description: description,
		CoverURL: coverURL,
		PlayURL: playURL,
		UserID: userID,
		// 乐观锁计数从1开始
		Version: 1,
		Status: "ready",
	}
	if err := s.repo.Create(ctx, video); err != nil {
		return nil, fmt.Errorf("创建视频:%w", err)
	}
	return video, nil
}

// 按id拿一个视频
func (s *VideoService)Get(ctx context.Context, id int64) (*model.Video, error) {
	video, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("查找视频失败:%w", err)
	}
	return video, nil
}

// 获取一页的视频数据（这里是上面定义的页大小限制发挥作用的地方）
// 但是先定义一个分页的业务形状
// 为什么不在dto里？因为dto只能handler用，service不应该涉及任何跟http相关的东西，所以只能放这里
type VideoPage struct {
	Items []model.Video
	NextCursor int64
	HasMore bool
}


func (s *VideoService) List(ctx context.Context, cursor int64, limit int) (*VideoPage, error) {
	// 额外判断一下游标合不合法, 不合法就翻译上抛
	// 其实翻译错误这个应该放在repo中，但这个是前端传入造成的错误，并非数据库类型的错误，所以还是放在这里吧
	if cursor < 0 {
		return nil, model.ErrVideoCursorInvalid
	}
	// 如果前端没传limit或者传了一个非法limit，就换成default或者max
	if limit <= 0 {
		limit = defaultPageSize
	} else if limit > maxPageSize {
		limit = maxPageSize
	}
	videos, err := s.repo.List(ctx, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("查找视频分页数据失败:%w", err)
	}
	var page VideoPage
	if len(videos) > limit {
		// 如果返回的数据长度>limit(其实就是limit+1)，则裁掉最后一个数据，这个也是hasmore赋值的依据
		videos = videos[:len(videos)-1]
		page.Items = videos
		page.HasMore = true
		page.NextCursor = videos[len(videos)-1].ID
	} else {
		// 说明不够一页的数据(或者为空), 那就不裁掉，且游标取最后(或0)，hasmore设置为false
		// 特别要注意空切片的情况，很常见！！
		page.Items = videos
		page.HasMore = false
		if len(videos) != 0 {
			page.NextCursor = videos[len(videos)-1].ID
		}
		// 不用写else分支，因为NextCursor int64的零值就是我们要的“0”
	}		
	return &page, nil
}

// 更新视频
// 流程：查出来 + 验owner权限 + 改 + 落库
// 注意，需要修改的字段以指针类型传入(判断是不是nil来区分是没传还是传了个零值)，额外传入视频id和用户id用来定位视频和验证权限
func (s *VideoService) Update(ctx context.Context, userID, videoID int64, title, description, coverURL *string) (*model.Video, error) {
	// 先查出来
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("更新前查找视频:%w", err)
	}
	// 验证是不是视频持有者, 不匹配就翻译上抛
	if userID != video.UserID {
		return nil, model.ErrNotVideoOwner
	}
	// 改动所有非nil的字段
	if title != nil {
		video.Title = *title
	}
	if description != nil {
		video.Description = *description
	}
	if coverURL != nil {
		video.CoverURL = *coverURL
	}
	// 入库，内部有乐观锁保证一致性
	if err := s.repo.Save(ctx, video); err != nil {
		// 错误上抛，handler中负责翻译成409
		return nil, fmt.Errorf("更新视频:%w", err)
	}
	return video, nil
}

// 删除视频
// 跟更新几乎一样，也要验证权限
func (s *VideoService) Delete(ctx context.Context, videoID, userID int64) error {
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return fmt.Errorf("删除前查找视频:%w", err)
	}
	if userID != video.UserID {
		return model.ErrNotVideoOwner
	}
	if err := s.repo.Delete(ctx, videoID); err != nil {
		return fmt.Errorf("删除视频失败:%w", err)
	}
	return nil
}