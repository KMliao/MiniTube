package videohttp

import (
	"MiniTube/internal/video/domain"
	"time"
)

// 1.Request结构体：创建视频 + 更新视频

// 四个字段定义一个视频：标题 + 描述 + 封面url + 视频url
// 目前url由客户端提供，只是占位，后续会改成MinIO存视频的时候生成
type CreateVideoRequest struct {
	// 标题必须有, max长度限制最大128字节
	Title string `json:"title" binding:"required,max=128"`
	// 描述可以没有
	Description string `json:"description" binding:"max=1024"`
	// 这两个是占位的
	PlayURL  string `json:"play_url" binding:"max=512"`
	CoverURL string `json:"cover_url" binding:"max=512"`
}

type UpdateVideoRequest struct {
	// 下面这三个字段有可能会被更新，视频本身的URL一般不会更新
	// 指针类型！！！如果前端没传就是nil，表示这个字段不需要更新，如果用string类型的话无法判断前端是没传还是传了""
	// gin的新校验注解“omitempty”，表示如果没传的话跳过后续所有校验，在这里就是不管长度了
	Title       *string `json:"title" binding:"omitempty,max=128"`
	Description *string `json:"description" binding:"omitempty,max=1024"`
	CoverURL    *string `json:"cover_url" binding:"omitempty,max=512"`
}

// 2.Response结构体：video的对外视图 + 游标分页响应(里面持有video对外视图的切片，即返回一页数据)

// 为什么要加上json注解？这里虽然跟绑定没关系（绑定在上面的Request里），但是它依然可以起到决定返回给前端的字段名的作用
// 把驼峰转成前端期望的蛇形命名
type VideoResponse struct {
	ID int64 `json:"id"`
	// 外键，对应User表的ID，表示视频的持有者
	UserID      int64  `json:"user_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	CoverURL    string `json:"cover_url"`
	PlayURL     string `json:"play_url"`
	// 表示视频的处理状态，留待后续上传转码使用
	Status string `json:"status"`
	// “乐观锁”的核心，用于感知是否被别的线程修改过
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type VideoListResponse struct {
	// 本页的全部数据
	Videos []VideoResponse `json:"videos"`
	// 本页的最后一个视频的id，作为下一页的游标，如果是第一页就取0（id从1开始）
	NextCursor int64 `json:"next_cursor"`
	// 下一页中是否还有数据
	HasMore bool `json:"has_more"`
}

// 返回一个视频脱敏视图，但是视频其实没什么好脱敏的
// 返回值选值还是指针，看它是「数据快照」还是「有状态对象」，这里只需要快照就可以，并不需要全局共享一个*VideoResponse
// 下面的NewVideoListResponse同理
func NewVideoResponse(v *domain.Video) VideoResponse {
	return VideoResponse{
		ID:          v.ID,
		UserID:      v.UserID,
		Title:       v.Title,
		Description: v.Description,
		PlayURL:     v.PlayURL,
		CoverURL:    v.CoverURL,
		Status:      v.Status,
		Version:     v.Version,
		CreatedAt:   v.CreatedAt,
		UpdatedAt:   v.UpdatedAt,
	}
}

// 返回视频游标分页响应，传入视频对象切片，游标，hasmore，在内部依次调用NewVideoResponse脱敏
// 涉及传入一个切片的不传指针，因为slice只包含表头（底层数组的指针 + len + cap），所以实际上只拷贝了表头，很划算
func NewVideoListResponse(items []domain.Video, nextCursor int64, hasMore bool) VideoListResponse {
	out := make([]VideoResponse, 0, len(items))
	for _, v := range items {
		out = append(out, NewVideoResponse(&v))
	}
	return VideoListResponse{
		Videos:     out,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}
}
