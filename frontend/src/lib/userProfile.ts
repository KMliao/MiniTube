import { reactive } from 'vue'
import { ApiError } from '@/api/client'
import { getPublicUser } from '@/api/users'
import type { User } from '@/api/types'

/** 公开用户资料只有 id / username / created_at，头像统一由前端渐变生成。 */
export interface UserView {
  id: number
  username: string
  createdAt: string | null
}

const cache = reactive<Record<number, User>>({})
const inflight = new Map<number, Promise<User>>()
const missing = new Set<number>()

export function userViewOf(id: number, knownUsername?: string): UserView {
  const profile = cache[id]
  return {
    id,
    username: knownUsername || profile?.username || `用户 #${id}`,
    createdAt: profile?.created_at ?? null,
  }
}

/** 将批量用户资料写入缓存，避免随后为每个头像重复请求资料。 */
export function cacheUserProfiles(users: User[]): void {
  for (const user of users) {
    cache[user.id] = user
    missing.delete(user.id)
  }
}

/** 读取公开资料，多个组件同时请求同一用户时共享同一个 Promise。 */
export async function fetchUserProfile(id: number): Promise<User> {
  const cached = cache[id]
  if (cached) return cached

  const existing = inflight.get(id)
  if (existing) return existing

  const task = getPublicUser(id)
    .then((profile) => {
      cache[profile.id] = profile
      missing.delete(profile.id)
      return profile
    })
    .catch((error: unknown) => {
      if (error instanceof ApiError && error.status === 404) missing.add(id)
      throw error
    })
    .finally(() => {
      inflight.delete(id)
    })

  inflight.set(id, task)
  return task
}

/**
 * 供头像等非关键路径使用：失败时静默回退到“用户 #id”。
 * 404 会缓存，避免对不存在的用户反复请求。
 */
export async function ensureUserProfile(id: number): Promise<User | null> {
  if (cache[id]) return cache[id]
  if (missing.has(id)) return null

  try {
    return await fetchUserProfile(id)
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) missing.add(id)
    return null
  }
}

export function profileCacheOf(id: number): User | undefined {
  return cache[id]
}
