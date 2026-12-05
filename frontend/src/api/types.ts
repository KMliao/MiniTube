export interface User {
  id: number
  username: string
  created_at: string
}

export interface AuthResponse {
  token: string
  user: User
}

export type VideoStatus =
  | 'uploading'
  | 'uploaded'
  | 'processing'
  | 'ready'
  | 'failed'
  | 'aborted'
  | (string & {})

/** 视频/Feed 的公共视图。feed 流不返回 version，视频接口会返回。 */
export interface VideoLite {
  id: number
  user_id: number
  title: string
  description: string
  status: VideoStatus
  version?: number
  created_at: string
  updated_at: string
}

export interface VideoListResponse {
  videos: VideoLite[]
  next_cursor: number
  has_more: boolean
}

/** 当前用户全部 ready 视频，不分页。 */
export interface ReadyVideosResponse {
  videos: VideoLite[]
}

/** 当前用户未完成的上传/转码任务。 */
export interface UploadTask extends VideoLite {
  file_size: number
  file_sha256: string
  part_size: number
  can_resume: boolean
}

export interface UploadTasksResponse {
  tasks: UploadTask[]
}

/** Feed 视频在基础视频字段之外，额外返回互动统计。 */
export interface FeedVideo extends VideoLite {
  /** 匿名访问时省略；登录后明确返回 true/false。 */
  liked_by_me?: boolean
  favorited_by_me?: boolean
  like_count: number
  favorite_count: number
  comment_count: number
  view_count: number
}

/** 热榜产品类型：实时、自然日、自然周。 */
export type HotBoard = 'realtime' | 'daily' | 'weekly'

export interface HotItem {
  video: FeedVideo
  score: number
}

export interface RecommendItem {
  video: FeedVideo
  score: number
  reasons: string[]
}

export interface HotFeedResponse {
  feed: HotItem[]
  board: HotBoard | string
  window_start: string
  window_end: string
}

export interface FollowingFeedResponse {
  feed: FeedVideo[]
  next_cursor: number
  has_more: boolean
}

export interface RecommendFeedResponse {
  feed: RecommendItem[]
  next_cursor: string
  has_more: boolean
}

export interface Comment {
  id: number
  user_id: number
  content: string
  created_at: string
}

export interface CommentPage {
  comments: Comment[]
  next_cursor: number
  has_more: boolean
}

export interface LikeResult {
  liked: boolean
  like_count: number
}

export interface FavoriteResult {
  favorited: boolean
  favorite_count: number
}

export interface UploadPart {
  part_number: number
  method: string
  url: string
  expires_at: string
}

export interface UploadPartsResponse {
  parts: UploadPart[]
}

export interface UploadedPart {
  part_number: number
  etag: string
  size: number
}

export interface UploadedPartsResponse {
  parts: UploadedPart[]
}

/**
 * 公开用户资料。
 * 后端只返回最小字段，不包含头像、简介或粉丝/作品统计。
 */
export type PublicUserProfile = User
