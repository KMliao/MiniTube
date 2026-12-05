import { api } from '@/api/client'
import type { CommentPage, LikeResult } from '@/api/types'

export function likeVideo(videoId: number): Promise<LikeResult> {
  return api<LikeResult>(`/videos/${videoId}/like`, { method: 'POST' })
}

export function unlikeVideo(videoId: number): Promise<LikeResult> {
  return api<LikeResult>(`/videos/${videoId}/like`, { method: 'DELETE' })
}

export function listComments(
  videoId: number,
  cursor = 0,
  limit = 20,
  signal?: AbortSignal,
): Promise<CommentPage> {
  const params = new URLSearchParams({ limit: String(limit) })
  if (cursor > 0) params.set('cursor', String(cursor))
  return api<CommentPage>(`/videos/${videoId}/comments?${params.toString()}`, { signal })
}

export function addComment(videoId: number, content: string): Promise<import('@/api/types').Comment> {
  return api(`/videos/${videoId}/comments`, {
    method: 'POST',
    body: { content },
  })
}

export function followUser(userId: number): Promise<void> {
  return api<void>(`/users/${userId}/follow`, { method: 'POST' })
}

export function unfollowUser(userId: number): Promise<void> {
  return api<void>(`/users/${userId}/follow`, { method: 'DELETE' })
}
