package videohttp

import (
	"MiniTube/internal/video/application"
	"MiniTube/internal/video/domain"
	"time"
)

// 1.Request结构体：创建视频 + 更新视频

// 两个字段定义一个视频：标题 + 描述，播放链接由对象存储签发
type CreateUploadRequest struct {
	// 标题必须有, max长度限制最大128字节
	Title string `json:"title" binding:"required,max=128"`
	// 描述可以没有
	Description string `json:"description" binding:"max=1024"`
	// FileSize 和 FileSHA256 成对提供时启用断点续传元数据；省略两者可兼容旧客户端。
	FileSize   int64  `json:"file_size" binding:"omitempty,gt=0"`
	FileSHA256 string `json:"file_sha256" binding:"omitempty,len=64"`
}

// UploadPartsRequest 用于申请分片上传 URL；每次最多为 100 个分片签发地址。
type UploadPartsRequest struct {
	PartNumbers []int `json:"part_numbers" binding:"required,min=1,max=100,dive,min=1,max=10000"`
}

// CompleteUploadRequest 允许一次提交完整上传所需的全部分片号，最多符合 S3 的 10,000 片限制。
type CompleteUploadRequest struct {
	PartNumbers []int `json:"part_numbers" binding:"required,min=1,max=10000,dive,min=1,max=10000"`
}

type UpdateVideoRequest struct {
	// 指针类型！！！如果前端没传就是nil，表示这个字段不需要更新，如果用string类型的话无法判断前端是没传还是传了""
	// gin的新校验注解“omitempty”，表示如果没传的话跳过后续所有校验，在这里就是不管长度了
	Title       *string `json:"title" binding:"omitempty,max=128"`
	Description *string `json:"description" binding:"omitempty,max=1024"`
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
	// 表示视频处理状态；公开视频接口只返回 ready，其他状态由用户任务接口展示。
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

// ready 视频列表不分页，使用单独响应避免返回无意义的游标字段。
type ReadyVideosResponse struct {
	Videos []VideoResponse `json:"videos"`
}

// UploadTaskResponse 只用于当前用户的上传任务接口，包含断点续传需要的文件元数据。
type UploadTaskResponse struct {
	VideoResponse
	FileSize   int64  `json:"file_size"`
	FileSHA256 string `json:"file_sha256"`
	PartSize   int64  `json:"part_size"`
	// CanResume 表示任务状态和数据库元数据允许尝试续传；对象存储会话仍需由分片查询接口确认。
	CanResume bool `json:"can_resume"`
}

// UploadTasksResponse 返回当前登录用户所有未 ready 的上传及转码任务。
type UploadTasksResponse struct {
	Tasks []UploadTaskResponse `json:"tasks"`
}

// 一个分片的限时直传URL响应
type UploadPartResponse struct {
	PartNumber int       `json:"part_number"`
	Method     string    `json:"method"`
	URL        string    `json:"url"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// 一堆分片的限时直传URL响应
type UploadPartsResponse struct {
	Parts []UploadPartResponse `json:"parts"`
}

// 一个对象存储确认存在的分片的响应
type UploadedPartResponse struct {
	PartNumber int    `json:"part_number"`
	ETag       string `json:"etag"`
	Size       int64  `json:"size"`
}

// 一堆对象存储确认存在的分片的响应
type UploadedPartsResponse struct {
	Parts []UploadedPartResponse `json:"parts"`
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

// NewReadyVideosResponse 将当前用户的 ready 视频转换为 HTTP 展示结构，并确保空结果序列化为 []。
func NewReadyVideosResponse(items []domain.Video) ReadyVideosResponse {
	out := make([]VideoResponse, 0, len(items))
	for _, v := range items {
		out = append(out, NewVideoResponse(&v))
	}
	return ReadyVideosResponse{Videos: out}
}

// NewUploadTaskResponse 将用户任务及其续传元数据转换为 HTTP 响应。
func NewUploadTaskResponse(video *domain.Video) UploadTaskResponse {
	return UploadTaskResponse{
		VideoResponse: NewVideoResponse(video),
		FileSize:      video.FileSize,
		FileSHA256:    video.FileSHA256,
		PartSize:      video.UploadPartSize,
		CanResume: video.Status == domain.StatusUploading && video.FileSize > 0 &&
			video.FileSHA256 != "" && video.UploadPartSize > 0 && video.StorageUploadID != "",
	}
}

// NewUploadTasksResponse 转换用户任务列表，并确保空列表序列化为 []。
func NewUploadTasksResponse(items []domain.Video) UploadTasksResponse {
	tasks := make([]UploadTaskResponse, 0, len(items))
	for i := range items {
		tasks = append(tasks, NewUploadTaskResponse(&items[i]))
	}
	return UploadTasksResponse{Tasks: tasks}
}

// 返回一堆分片的限时直传URL响应，注意传入的是业务层定义的直传URL业务形状
func NewUploadPartsResponse(parts []application.UploadPartURL) UploadPartsResponse {
	out := make([]UploadPartResponse, 0, len(parts))
	for _, part := range parts {
		out = append(out, UploadPartResponse{
			PartNumber: part.PartNumber,
			Method:     "PUT",
			URL:        part.URL,
			ExpiresAt:  part.ExpiresAt,
		})
	}
	return UploadPartsResponse{Parts: out}
}

// 返回一堆分片的对象存储确认响应
// 注意传入的是domain.CompletedPart，遍历里面的确认分片构造响应
func NewUploadedPartsResponse(parts []domain.CompletedPart) UploadedPartsResponse {
	out := make([]UploadedPartResponse, 0, len(parts))
	for _, part := range parts {
		out = append(out, UploadedPartResponse{
			PartNumber: part.PartNumber,
			ETag:       part.ETag,
			Size:       part.Size,
		})
	}
	return UploadedPartsResponse{Parts: out}
}
