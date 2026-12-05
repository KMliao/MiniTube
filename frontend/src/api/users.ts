import { api } from '@/api/client'
import type { PublicUserProfile } from '@/api/types'

/**
 * 公开用户资料：GET /users/:id
 * 返回 id / username / created_at，不包含头像、简介或统计字段。
 */
export function getPublicUser(id: number, signal?: AbortSignal): Promise<PublicUserProfile> {
  return api<PublicUserProfile>(`/users/${id}`, { signal })
}

/** 当前登录用户关注的用户列表。 */
export function listFollowingUsers(signal?: AbortSignal): Promise<PublicUserProfile[]> {
  return api<PublicUserProfile[]>('/users/following', { signal })
}
