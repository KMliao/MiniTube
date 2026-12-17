import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { VideoLite } from '@/api/types'

export type HomeTab = 'recommend' | 'hot' | 'following'

const MUTE_KEY = 'minitube.muted.v1'

export const useUiStore = defineStore('ui', () => {
  const muted = ref(localStorage.getItem(MUTE_KEY) !== 'false')
  const homeTab = ref<HomeTab>('hot')
  const commentsTarget = ref<VideoLite | null>(null)
  const loginPrompt = ref<string | null>(null)

  function setMuted(value: boolean): void {
    muted.value = value
    localStorage.setItem(MUTE_KEY, String(value))
  }

  function toggleMuted(): void {
    setMuted(!muted.value)
  }

  function setHomeTab(tab: HomeTab): void {
    homeTab.value = tab
  }

  function openComments(video: VideoLite): void {
    commentsTarget.value = video
  }

  function closeComments(): void {
    commentsTarget.value = null
  }

  function requireLogin(message = '登录后即可继续操作'): void {
    loginPrompt.value = message
  }

  function closeLoginPrompt(): void {
    loginPrompt.value = null
  }

  return {
    muted,
    homeTab,
    commentsTarget,
    loginPrompt,
    setMuted,
    toggleMuted,
    setHomeTab,
    openComments,
    closeComments,
    requireLogin,
    closeLoginPrompt,
  }
})
