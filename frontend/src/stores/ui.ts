import { ref } from 'vue'
import { defineStore } from 'pinia'
import type { HotBoard, VideoLite } from '@/api/types'

export type HomeTab = 'recommend' | 'hot' | 'following'

const MUTE_KEY = 'minitube.muted.v1'
const HOT_BOARD_KEY = 'minitube.hot-board.v1'

export const useUiStore = defineStore('ui', () => {
  const muted = ref(localStorage.getItem(MUTE_KEY) !== 'false')
  const homeTab = ref<HomeTab>('hot')
  const storedHotBoard = localStorage.getItem(HOT_BOARD_KEY)
  const hotBoard = ref<HotBoard>(
    storedHotBoard === 'daily' || storedHotBoard === 'weekly' ? storedHotBoard : 'realtime',
  )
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

  function setHotBoard(board: HotBoard): void {
    hotBoard.value = board
    localStorage.setItem(HOT_BOARD_KEY, board)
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
    hotBoard,
    commentsTarget,
    loginPrompt,
    setMuted,
    toggleMuted,
    setHomeTab,
    setHotBoard,
    openComments,
    closeComments,
    requireLogin,
    closeLoginPrompt,
  }
})
