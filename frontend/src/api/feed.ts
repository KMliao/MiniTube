import { api } from '@/api/client'
import type {
  FollowingFeedResponse,
  HotBoard,
  HotFeedResponse,
  RecommendFeedResponse,
} from '@/api/types'

const hotPaths: Record<HotBoard, string> = {
  realtime: '/feed/hot',
  daily: '/feed/hot/daily',
  weekly: '/feed/hot/weekly',
}

export function hotFeed(
  board: HotBoard = 'realtime',
  signal?: AbortSignal,
): Promise<HotFeedResponse> {
  return api<HotFeedResponse>(hotPaths[board], { signal })
}

export function followingFeed(
  cursor = 0,
  limit = 20,
  signal?: AbortSignal,
): Promise<FollowingFeedResponse> {
  const params = new URLSearchParams({ limit: String(limit) })
  if (cursor > 0) params.set('cursor', String(cursor))
  return api<FollowingFeedResponse>(`/feed/following?${params.toString()}`, { signal })
}

export function favoritesFeed(
  cursor = 0,
  limit = 20,
  signal?: AbortSignal,
): Promise<FollowingFeedResponse> {
  const params = new URLSearchParams({ limit: String(limit) })
  if (cursor > 0) params.set('cursor', String(cursor))
  return api<FollowingFeedResponse>(`/feed/favorites?${params.toString()}`, { signal })
}

export function recommendFeed(
  cursor = '',
  limit = 20,
  signal?: AbortSignal,
): Promise<RecommendFeedResponse> {
  const params = new URLSearchParams({ limit: String(limit) })
  if (cursor) params.set('cursor', cursor)
  return api<RecommendFeedResponse>(`/feed/recommend?${params.toString()}`, { signal })
}
