import { ref } from 'vue'
import { defineStore } from 'pinia'
import { followUser, likeVideo, unfollowUser, unlikeVideo } from '@/api/interactions'
import { ApiError } from '@/api/client'
import type { FeedVideo } from '@/api/types'

interface PersistedInteractions {
  liked: number[]
  following: number[]
}

function storageKey(userId: number): string {
  return `minitube.interactions.${userId}`
}

function readPersisted(userId: number): PersistedInteractions {
  try {
    const raw = localStorage.getItem(storageKey(userId))
    if (!raw) return { liked: [], following: [] }
    const parsed = JSON.parse(raw) as Partial<PersistedInteractions>
    return {
      liked: Array.isArray(parsed.liked) ? parsed.liked.filter((id): id is number => typeof id === 'number') : [],
      following: Array.isArray(parsed.following)
        ? parsed.following.filter((id): id is number => typeof id === 'number')
        : [],
    }
  } catch {
    return { liked: [], following: [] }
  }
}

/**
 * 点赞/关注状态。
 *
 * Feed 会返回 liked_by_me / like_count / comment_count / view_count，
 * 关注列表接口也会同步当前用户的关注对象。这里保留 localStorage，
 * 作为页面加载前和请求失败时的即时状态来源。
 */
export const useInteractionStore = defineStore('interactions', () => {
  const userId = ref<number | null>(null)
  const liked = ref<number[]>([])
  const following = ref<number[]>([])
  const likeCounts = ref<Record<number, number>>({})
  const commentCounts = ref<Record<number, number>>({})
  const viewCounts = ref<Record<number, number>>({})
  const pendingLikes = ref<number[]>([])
  const pendingFollows = ref<number[]>([])

  function persist(): void {
    if (!userId.value) return
    localStorage.setItem(
      storageKey(userId.value),
      JSON.stringify({ liked: liked.value, following: following.value } satisfies PersistedInteractions),
    )
  }

  function loadForUser(id: number | null): void {
    userId.value = id
    likeCounts.value = {}
    pendingLikes.value = []
    pendingFollows.value = []
    if (!id) {
      liked.value = []
      following.value = []
      return
    }
    const persisted = readPersisted(id)
    liked.value = persisted.liked
    following.value = persisted.following
  }

  function reset(): void {
    loadForUser(null)
  }

  function isLiked(videoId: number): boolean {
    return liked.value.includes(videoId)
  }

  function isLiking(videoId: number): boolean {
    return pendingLikes.value.includes(videoId)
  }

  function likeCountOf(videoId: number): number | undefined {
    return likeCounts.value[videoId]
  }

  function setLikeCount(videoId: number, count: number): void {
    likeCounts.value = { ...likeCounts.value, [videoId]: count }
  }

  function hydrateLikeCount(videoId: number, count: number | undefined): void {
    // 服务端快照可以覆盖旧值，但不要打断正在进行的点赞请求。
    if (typeof count === 'number' && !pendingLikes.value.includes(videoId)) {
      setLikeCount(videoId, count)
    }
  }

  /** 用 Feed 返回的权威字段初始化点赞状态与互动统计。 */
  function hydrateFromFeed(video: FeedVideo): void {
    if (video.liked_by_me !== undefined) {
      setLiked(video.id, video.liked_by_me)
    }
    hydrateLikeCount(video.id, video.like_count)
    commentCounts.value = { ...commentCounts.value, [video.id]: video.comment_count }
    viewCounts.value = { ...viewCounts.value, [video.id]: video.view_count }
  }

  function commentCountOf(videoId: number): number | undefined {
    return commentCounts.value[videoId]
  }

  function viewCountOf(videoId: number): number | undefined {
    return viewCounts.value[videoId]
  }

  /** 评论发布成功后，仅在已有 Feed 快照时把评论数 +1。 */
  function noteCommentAdded(videoId: number): void {
    const current = commentCounts.value[videoId]
    if (typeof current === 'number') {
      commentCounts.value = { ...commentCounts.value, [videoId]: current + 1 }
    }
  }

  function setLiked(videoId: number, value: boolean): void {
    if (value && !liked.value.includes(videoId)) {
      liked.value = [...liked.value, videoId]
    } else if (!value) {
      liked.value = liked.value.filter((id) => id !== videoId)
    }
    persist()
  }

  async function toggleLike(videoId: number): Promise<'liked' | 'unliked'> {
    if (pendingLikes.value.includes(videoId)) {
      return isLiked(videoId) ? 'liked' : 'unliked'
    }
    const wasLiked = isLiked(videoId)
    const previousCount = likeCounts.value[videoId]

    pendingLikes.value = [...pendingLikes.value, videoId]
    setLiked(videoId, !wasLiked)
    if (previousCount !== undefined) {
      setLikeCount(videoId, Math.max(0, previousCount + (wasLiked ? -1 : 1)))
    }

    try {
      const result = wasLiked ? await unlikeVideo(videoId) : await likeVideo(videoId)
      setLiked(videoId, result.liked)
      setLikeCount(videoId, result.like_count)
      return result.liked ? 'liked' : 'unliked'
    } catch (error) {
      setLiked(videoId, wasLiked)
      if (previousCount !== undefined) setLikeCount(videoId, previousCount)
      throw error
    } finally {
      pendingLikes.value = pendingLikes.value.filter((id) => id !== videoId)
    }
  }

  function isFollowing(id: number): boolean {
    return following.value.includes(id)
  }

  /** 使用关注列表接口的结果同步本地关注状态，同时保留正在进行的乐观更新。 */
  function hydrateFollowing(ids: number[]): void {
    const next = new Set(ids)
    for (const id of pendingFollows.value) {
      if (following.value.includes(id)) next.add(id)
      else next.delete(id)
    }
    following.value = [...next]
    persist()
  }

  function isFollowPending(id: number): boolean {
    return pendingFollows.value.includes(id)
  }

  function setFollowing(id: number, value: boolean): void {
    if (value && !following.value.includes(id)) {
      following.value = [...following.value, id]
    } else if (!value) {
      following.value = following.value.filter((item) => item !== id)
    }
    persist()
  }

  async function toggleFollow(targetId: number): Promise<boolean> {
    if (pendingFollows.value.includes(targetId)) {
      return isFollowing(targetId)
    }
    const wasFollowing = isFollowing(targetId)
    pendingFollows.value = [...pendingFollows.value, targetId]
    setFollowing(targetId, !wasFollowing)

    try {
      if (wasFollowing) {
        await unfollowUser(targetId)
      } else {
        await followUser(targetId)
      }
      return !wasFollowing
    } catch (error) {
      setFollowing(targetId, wasFollowing)
      throw error
    } finally {
      pendingFollows.value = pendingFollows.value.filter((id) => id !== targetId)
    }
  }

  function isAuthError(error: unknown): boolean {
    return error instanceof ApiError && error.status === 401
  }

  return {
    userId,
    liked,
    following,
    likeCounts,
    commentCounts,
    viewCounts,
    pendingLikes,
    pendingFollows,
    loadForUser,
    reset,
    isLiked,
    isLiking,
    likeCountOf,
    hydrateLikeCount,
    hydrateFromFeed,
    commentCountOf,
    viewCountOf,
    noteCommentAdded,
    setLikeCount,
    toggleLike,
    isFollowing,
    isFollowPending,
    hydrateFollowing,
    toggleFollow,
    isAuthError,
  }
})
