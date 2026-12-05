import { api } from '@/api/client'
import type {
  ReadyVideosResponse,
  UploadTasksResponse,
  VideoLite,
  VideoListResponse,
  UploadPartsResponse,
  UploadedPartsResponse,
} from '@/api/types'

export function getVideo(id: number, signal?: AbortSignal): Promise<VideoLite> {
  return api<VideoLite>(`/videos/${id}`, { signal })
}

export function listVideos(cursor = 0, limit = 20): Promise<VideoListResponse> {
  const params = new URLSearchParams({ cursor: String(cursor), limit: String(limit) })
  // 注意后端列表路由带尾斜杠：GET /videos/
  return api<VideoListResponse>(`/videos/?${params.toString()}`)
}

/**
 * 后端当前没有“按用户查公开视频”的接口。
 * 这里从公开视频列表里翻几页再按 user_id 过滤，作为公开用户主页的降级实现。
 * 公开列表现在只包含 ready 视频；后端补 GET /users/:id/videos 后，只需替换本函数。
 */
export async function listVideosByUser(userId: number, maxPages = 5): Promise<VideoLite[]> {
  const collected: VideoLite[] = []
  const seen = new Set<number>()
  let cursor = 0

  for (let page = 0; page < maxPages; page += 1) {
    const result = await listVideos(cursor, 50)
    for (const video of result.videos) {
      if (video.user_id === userId && !seen.has(video.id)) {
        seen.add(video.id)
        collected.push(video)
      }
    }
    if (!result.has_more || result.next_cursor === cursor) break
    cursor = result.next_cursor
  }
  return collected
}

/** 当前登录用户全部已转码完成的视频。 */
export function listMyReadyVideos(): Promise<ReadyVideosResponse> {
  return api<ReadyVideosResponse>('/videos/mine/ready')
}

/** 当前登录用户仍在进行中的上传/转码任务。 */
export function listMyTasks(signal?: AbortSignal): Promise<UploadTasksResponse> {
  return api<UploadTasksResponse>('/videos/mine/tasks', { signal })
}

export function createUpload(
  title: string,
  description: string,
  fileSize?: number,
  fileSha256?: string,
): Promise<VideoLite> {
  const body: Record<string, unknown> = { title, description }
  // 两个字段必须成对提供；缺失时后端保留旧客户端的上传行为。
  if (fileSize && fileSha256) {
    body.file_size = fileSize
    body.file_sha256 = fileSha256
  }
  return api<VideoLite>('/videos/upload', { method: 'POST', body })
}

export function updateVideo(
  id: number,
  patch: { title?: string; description?: string },
): Promise<VideoLite> {
  return api<VideoLite>(`/videos/${id}`, { method: 'PATCH', body: patch })
}

export function signPartUrls(videoId: number, partNumbers: number[]): Promise<UploadPartsResponse> {
  return api<UploadPartsResponse>(`/videos/${videoId}/parts/urls`, {
    method: 'POST',
    body: { part_numbers: partNumbers },
  })
}

export function listUploadedParts(videoId: number): Promise<UploadedPartsResponse> {
  return api<UploadedPartsResponse>(`/videos/${videoId}/parts`)
}

export function completeUpload(videoId: number, partNumbers: number[]): Promise<VideoLite> {
  return api<VideoLite>(`/videos/${videoId}/complete`, {
    method: 'POST',
    body: { part_numbers: partNumbers },
  })
}
