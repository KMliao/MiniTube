<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowLeft,
  Bookmark,
  Check,
  Heart,
  LoaderCircle,
  Maximize2,
  MessageCircle,
  Minimize2,
  Plus,
  Share2,
  Sparkles,
} from '@lucide/vue'
import Avatar from '@/components/Avatar.vue'
import CommentPanel from '@/components/CommentPanel.vue'
import { getVideo } from '@/api/videos'
import { ApiError } from '@/api/client'
import type { VideoLite } from '@/api/types'
import { coverUrl, playUrl } from '@/lib/media'
import { formatCount, formatRelativeTime, statusLabel } from '@/lib/format'
import { userViewOf } from '@/lib/userProfile'
import { useAuthStore } from '@/stores/auth'
import { useInteractionStore } from '@/stores/interactions'
import { useUiStore } from '@/stores/ui'
import { toast } from '@/composables/useToast'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const interactions = useInteractionStore()
const ui = useUiStore()

const video = ref<VideoLite | null>(null)
const loading = ref(true)
const error = ref('')
const videoError = ref(false)
const commentsOpen = ref(true)
const stageEl = ref<HTMLElement | null>(null)
const nativeFullscreen = ref(false)
const theater = ref(false)
let fullscreenFallbackTimer: number | null = null
let bodyOverflowBeforeTheater = ''

const isFullscreen = computed(() => nativeFullscreen.value || theater.value)

const id = computed(() => Number(route.params.id))
const author = computed(() => {
  if (!video.value) return null
  const own = auth.user?.id === video.value.user_id ? auth.user.username : undefined
  return userViewOf(video.value.user_id, own)
})
const isSelf = computed(() => Boolean(video.value && auth.user?.id === video.value.user_id))
const playable = computed(() => Boolean(video.value && ['uploaded', 'processing', 'ready'].includes(video.value.status)))
const liked = computed(() => (video.value ? interactions.isLiked(video.value.id) : false))
const likeCount = computed(() => (video.value ? interactions.likeCountOf(video.value.id) : undefined))
const favorited = computed(() => (video.value ? interactions.isFavorited(video.value.id) : false))
const favoritePending = computed(() => (video.value ? interactions.isFavoriting(video.value.id) : false))
const favoriteCount = computed(() => (video.value ? interactions.favoriteCountOf(video.value.id) : undefined))
const commentCount = computed(() => (video.value ? interactions.commentCountOf(video.value.id) : undefined))
const following = computed(() => (video.value ? interactions.isFollowing(video.value.user_id) : false))
const followPending = computed(() => (video.value ? interactions.isFollowPending(video.value.user_id) : false))

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  videoError.value = false
  try {
    video.value = await getVideo(id.value)
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      error.value = '视频不存在或已下架'
    } else {
      error.value = err instanceof Error ? err.message : '视频加载失败'
    }
  } finally {
    loading.value = false
  }
}

function goBack(): void {
  if (window.history.length > 1) router.back()
  else void router.push('/')
}

async function handleLike(): Promise<void> {
  if (!video.value) return
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后就可以点赞了')
    return
  }
  try {
    await interactions.toggleLike(video.value.id)
  } catch (err) {
    if (interactions.isAuthError(err)) {
      ui.requireLogin('登录状态已失效，请重新登录')
      return
    }
    toast(err instanceof Error ? err.message : '点赞失败', 'error')
  }
}

async function handleFavorite(): Promise<void> {
  if (!video.value) return
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后就可以收藏视频')
    return
  }
  if (favoritePending.value) return
  try {
    const result = await interactions.toggleFavorite(video.value.id)
    toast(result === 'favorited' ? '已收藏' : '已取消收藏', 'success')
  } catch (err) {
    if (interactions.isAuthError(err)) {
      ui.requireLogin('登录状态已失效，请重新登录')
      return
    }
    toast(err instanceof Error ? err.message : '收藏失败', 'error')
  }
}

async function handleFollow(): Promise<void> {
  if (!video.value || isSelf.value) return
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后就可以关注作者了')
    return
  }
  try {
    const nowFollowing = await interactions.toggleFollow(video.value.user_id)
    toast(nowFollowing ? '已关注作者' : '已取消关注', 'success')
  } catch (err) {
    if (interactions.isAuthError(err)) {
      ui.requireLogin('登录状态已失效，请重新登录')
      return
    }
    toast(err instanceof Error ? err.message : '操作失败', 'error')
  }
}

async function share(): Promise<void> {
  if (!video.value) return
  const url = `${window.location.origin}/videos/${video.value.id}`
  try {
    await navigator.clipboard.writeText(url)
    toast('链接已复制', 'success')
  } catch {
    toast(url, 'info', 6000)
  }
}

function clearFullscreenFallback(): void {
  if (fullscreenFallbackTimer !== null) {
    window.clearTimeout(fullscreenFallbackTimer)
    fullscreenFallbackTimer = null
  }
}

function enterTheater(): void {
  if (!theater.value) {
    bodyOverflowBeforeTheater = document.body.style.overflow
    theater.value = true
  }
  document.body.style.overflow = 'hidden'
}

function leaveTheater(): void {
  if (!theater.value) return
  theater.value = false
  document.body.style.overflow = bodyOverflowBeforeTheater
  bodyOverflowBeforeTheater = ''
}

function syncFullscreenState(): void {
  nativeFullscreen.value = Boolean(document.fullscreenElement)
  if (nativeFullscreen.value) {
    clearFullscreenFallback()
    leaveTheater()
  }
}

function onFullscreenError(): void {
  clearFullscreenFallback()
  enterTheater()
}

async function toggleFullscreen(): Promise<void> {
  if (theater.value) {
    leaveTheater()
    return
  }

  if (document.fullscreenElement) {
    try {
      await document.exitFullscreen()
    } catch {
      nativeFullscreen.value = false
    }
    return
  }

  const stage = stageEl.value
  if (!stage) return

  // 某些嵌入式浏览器会让 requestFullscreen 一直挂起，超时后改用页面内全屏。
  clearFullscreenFallback()
  fullscreenFallbackTimer = window.setTimeout(() => {
    fullscreenFallbackTimer = null
    if (!document.fullscreenElement) enterTheater()
  }, 700)

  try {
    await stage.requestFullscreen()
    clearFullscreenFallback()
    nativeFullscreen.value = true
  } catch {
    clearFullscreenFallback()
    enterTheater()
  }
}

function onKeydown(event: KeyboardEvent): void {
  const target = event.target as HTMLElement | null
  if (target?.closest('input, textarea, select, [contenteditable="true"]')) return

  if (event.key === 'Escape' && theater.value) {
    event.preventDefault()
    leaveTheater()
    return
  }

  if ((event.key === 'f' || event.key === 'F') && !event.metaKey && !event.ctrlKey && !event.altKey) {
    event.preventDefault()
    void toggleFullscreen()
  }
}

watch(id, () => void load())
onMounted(() => {
  void load()
  document.addEventListener('fullscreenchange', syncFullscreenState)
  document.addEventListener('fullscreenerror', onFullscreenError)
  window.addEventListener('keydown', onKeydown)
})
onBeforeUnmount(() => {
  clearFullscreenFallback()
  document.removeEventListener('fullscreenchange', syncFullscreenState)
  document.removeEventListener('fullscreenerror', onFullscreenError)
  window.removeEventListener('keydown', onKeydown)
  leaveTheater()
})
</script>

<template>
  <div class="detail-page">
    <button type="button" class="back-btn" @click="goBack">
      <ArrowLeft :size="18" />
      返回
    </button>

    <div v-if="loading" class="detail-loading">
      <LoaderCircle class="spin" :size="26" />
      <span>正在打开视频…</span>
    </div>

    <div v-else-if="error || !video" class="detail-error">
      <span class="detail-error__icon"><Sparkles :size="28" /></span>
      <strong>{{ error || '视频不存在' }}</strong>
      <p>可能已被作者删除，或者链接有误。</p>
      <RouterLink to="/" class="primary-btn">回首页</RouterLink>
    </div>

    <div v-else class="detail-layout">
      <section ref="stageEl" class="detail-stage" :class="{ 'is-theater': theater }">
        <div class="detail-stage__ambient" :style="{ backgroundImage: `url(${coverUrl(video.id)})` }" />

        <video
          v-if="playable"
          class="detail-video"
          :src="playUrl(video.id)"
          :poster="coverUrl(video.id)"
          controls
          controlslist="nofullscreen"
          autoplay
          muted
          loop
          playsinline
          @error="videoError = true"
        />

        <div v-else class="stage-placeholder">
          <strong>{{ statusLabel(video.status) }}</strong>
          <span>视频还在处理，稍后刷新页面再来看看。</span>
        </div>

        <div v-if="videoError" class="stage-placeholder stage-placeholder--overlay">
          <strong>播放地址加载失败</strong>
          <span>视频暂时无法播放，请稍后重试。</span>
        </div>

        <div class="stage-top">
          <span class="stage-status" :class="{ 'is-ready': video.status === 'ready' }">
            {{ statusLabel(video.status) }}
          </span>
          <button
            v-if="playable && !videoError"
            type="button"
            class="stage-fs"
            :class="{ 'is-active': isFullscreen }"
            :aria-label="isFullscreen ? '退出全屏' : '全屏播放'"
            :title="isFullscreen ? '退出全屏 (Esc)' : '全屏播放 (F)'"
            @click="toggleFullscreen"
          >
            <Minimize2 v-if="isFullscreen" :size="17" />
            <Maximize2 v-else :size="17" />
            <span>{{ isFullscreen ? '退出全屏' : '全屏' }}</span>
          </button>
        </div>
      </section>

      <aside class="detail-side">
        <div class="detail-info">
          <div class="detail-author">
            <RouterLink :to="`/u/${video.user_id}`" class="detail-author__link">
              <Avatar :user-id="video.user_id" :username="author?.username" :size="44" ring />
              <span class="detail-author__text">
                <strong>{{ author?.username }}</strong>
                <small>{{ formatRelativeTime(video.created_at) }}发布</small>
              </span>
            </RouterLink>

            <button
              v-if="!isSelf"
              type="button"
              class="mini-follow"
              :class="{ 'is-following': following }"
              :disabled="followPending"
              @click="handleFollow"
            >
              <Check v-if="following" :size="13" :stroke-width="2.6" />
              <Plus v-else :size="14" :stroke-width="2.6" />
              {{ following ? '已关注' : '关注' }}
            </button>
          </div>

          <h1>{{ video.title }}</h1>
          <p v-if="video.description" class="detail-desc">{{ video.description }}</p>

          <div class="detail-actions">
            <button type="button" class="action-chip" :class="{ 'is-liked': liked }" @click="handleLike">
              <Heart :size="18" :fill="liked ? 'currentColor' : 'none'" />
              <span>{{ likeCount !== undefined ? formatCount(likeCount) : '点赞' }}</span>
            </button>
            <button
              type="button"
              class="action-chip"
              :class="{ 'is-favorited': favorited }"
              :disabled="favoritePending"
              @click="handleFavorite"
            >
              <Bookmark :size="18" :fill="favorited ? 'currentColor' : 'none'" />
              <span>{{ favoriteCount !== undefined ? formatCount(favoriteCount) : favorited ? '已收藏' : '收藏' }}</span>
            </button>
            <button type="button" class="action-chip" @click="commentsOpen = !commentsOpen">
              <MessageCircle :size="18" />
              <span>
                {{ commentsOpen ? '收起评论' : '查看评论' }}
                <template v-if="commentCount !== undefined"> · {{ formatCount(commentCount) }}</template>
              </span>
            </button>
            <button type="button" class="action-chip" @click="share">
              <Share2 :size="18" />
              <span>分享</span>
            </button>
          </div>
        </div>

        <div v-show="commentsOpen" class="detail-comments">
          <div class="detail-comments__head">
            <span>
              评论
              <template v-if="commentCount !== undefined"> · {{ formatCount(commentCount) }}</template>
            </span>
            <span class="detail-comments__hint">按时间倒序</span>
          </div>
          <CommentPanel :video-id="video.id" />
        </div>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.detail-page {
  min-height: 100dvh;
  height: 100dvh;
  padding: calc(var(--header-h) + 18px) 24px 22px;
  display: flex;
  flex-direction: column;
}

.back-btn {
  position: absolute;
  top: calc(var(--header-h) + 14px);
  left: 24px;
  z-index: 5;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 12px;
  border: 1px solid rgba(255, 255, 255, 0.1);
  border-radius: 9px;
  background: rgba(14, 14, 20, 0.62);
  color: rgba(255, 255, 255, 0.72);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
  backdrop-filter: blur(12px);
}

.back-btn:hover {
  color: #fff;
  background: rgba(28, 28, 38, 0.8);
}

.detail-loading,
.detail-error {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  color: rgba(255, 255, 255, 0.45);
  font-size: 13px;
  text-align: center;
}

.detail-error__icon {
  width: 64px;
  height: 64px;
  display: grid;
  place-items: center;
  border-radius: 20px;
  background: linear-gradient(135deg, rgba(254, 44, 85, 0.16), rgba(37, 244, 238, 0.1));
  border: 1px solid rgba(255, 255, 255, 0.1);
  color: #fff;
}

.detail-error strong {
  font-size: 17px;
  color: rgba(255, 255, 255, 0.86);
}

.detail-error p {
  margin: 0 0 6px;
  font-size: 12.5px;
}

.detail-layout {
  flex: 1;
  min-height: 0;
  width: min(1480px, 100%);
  margin: 0 auto;
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(360px, 420px);
  gap: 18px;
}

.detail-stage {
  position: relative;
  min-height: 0;
  border-radius: 20px;
  overflow: hidden;
  background: #050507;
  border: 1px solid rgba(255, 255, 255, 0.07);
}

.detail-stage__ambient {
  position: absolute;
  inset: -10%;
  background-position: center;
  background-size: cover;
  filter: blur(70px) brightness(0.42) saturate(1.4);
  opacity: 0.7;
  pointer-events: none;
}

.detail-video {
  position: relative;
  z-index: 1;
  width: 100%;
  height: 100%;
  object-fit: contain;
  background: transparent;
}

.stage-placeholder {
  position: relative;
  z-index: 1;
  height: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: rgba(255, 255, 255, 0.5);
  font-size: 12px;
  text-align: center;
}

.stage-placeholder strong {
  color: rgba(255, 255, 255, 0.85);
  font-size: 17px;
}

.stage-placeholder--overlay {
  position: absolute;
  inset: 0;
  background: rgba(5, 5, 7, 0.68);
  backdrop-filter: blur(4px);
}

.stage-top {
  position: absolute;
  top: 34px;
  left: 16px;
  right: 16px;
  z-index: 3;
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  pointer-events: none;
}

/* 全屏时没有页面级返回按钮，顶部工具条可以贴近边缘。 */
.detail-stage:fullscreen .stage-top,
.detail-stage.is-theater .stage-top {
  top: 16px;
  left: 20px;
  right: 20px;
}

.stage-status {
  padding: 5px 10px;
  border-radius: 999px;
  background: rgba(10, 10, 14, 0.6);
  border: 1px solid rgba(255, 255, 255, 0.12);
  color: rgba(255, 255, 255, 0.56);
  font-size: 10px;
  backdrop-filter: blur(8px);
}

.stage-status.is-ready {
  border-color: rgba(37, 244, 238, 0.24);
  color: #b8fffd;
}

.stage-fs {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 12px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  border-radius: 10px;
  background: rgba(8, 8, 13, 0.68);
  color: rgba(255, 255, 255, 0.86);
  font: inherit;
  font-size: 11.5px;
  font-weight: 650;
  cursor: pointer;
  pointer-events: auto;
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
  transition:
    background 160ms ease,
    border-color 160ms ease,
    color 160ms ease;
}

.stage-fs:hover {
  background: rgba(22, 22, 30, 0.88);
  color: #fff;
}

.stage-fs.is-active {
  border-color: rgba(37, 244, 238, 0.38);
  background: rgba(8, 24, 26, 0.76);
  color: #b8fffd;
}

/* 原生全屏：让舞台占满屏幕，保留自定义退出按钮。 */
.detail-stage:fullscreen {
  width: 100vw;
  height: 100vh;
  border: 0;
  border-radius: 0;
  background: #000;
}

.detail-stage:fullscreen::backdrop {
  background: #000;
}

/* 浏览器不支持或挂起 Fullscreen API 时的页面内全屏回退。 */
.detail-stage.is-theater {
  position: fixed;
  inset: 0;
  z-index: 220;
  width: 100vw;
  height: 100dvh;
  border: 0;
  border-radius: 0;
  background: #000;
}

.detail-side {
  min-height: 0;
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  overflow: hidden;
  background: rgba(16, 16, 23, 0.78);
  border: 1px solid rgba(255, 255, 255, 0.08);
  backdrop-filter: blur(16px);
}

.detail-info {
  flex: 0 0 auto;
  padding: 20px 20px 16px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
}

.detail-author {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.detail-author__link {
  display: flex;
  align-items: center;
  gap: 11px;
  min-width: 0;
  text-decoration: none;
}

.detail-author__text {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.detail-author__text strong {
  color: #fff;
  font-size: 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.detail-author__text small {
  color: rgba(255, 255, 255, 0.38);
  font-size: 10.5px;
}

.mini-follow {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 30px;
  padding: 0 11px;
  border: 1px solid rgba(254, 44, 85, 0.32);
  border-radius: 8px;
  background: rgba(254, 44, 85, 0.12);
  color: #ffb3c0;
  font: inherit;
  font-size: 11.5px;
  font-weight: 650;
  cursor: pointer;
}

.mini-follow.is-following {
  border-color: rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.05);
  color: rgba(255, 255, 255, 0.56);
}

.detail-info h1 {
  margin: 16px 0 0;
  font-size: clamp(19px, 2vw, 24px);
  line-height: 1.35;
  letter-spacing: -0.025em;
}

.detail-desc {
  margin: 8px 0 0;
  color: rgba(255, 255, 255, 0.58);
  font-size: 13px;
  line-height: 1.7;
  white-space: pre-wrap;
}

.detail-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 15px;
}

.action-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 12px;
  border: 1px solid rgba(255, 255, 255, 0.09);
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.04);
  color: rgba(255, 255, 255, 0.66);
  font: inherit;
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
}

.action-chip:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #fff;
}

.action-chip.is-liked {
  border-color: rgba(254, 44, 85, 0.32);
  background: rgba(254, 44, 85, 0.12);
  color: #ff7d94;
}

.action-chip.is-favorited {
  border-color: rgba(255, 209, 102, 0.32);
  background: rgba(255, 209, 102, 0.12);
  color: #ffd166;
}

.action-chip:disabled {
  opacity: 0.65;
  cursor: wait;
}

.detail-comments {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.detail-comments__head {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 13px 18px 10px;
  color: rgba(255, 255, 255, 0.8);
  font-size: 12.5px;
  font-weight: 650;
}

.detail-comments__hint {
  color: rgba(255, 255, 255, 0.3);
  font-size: 10px;
  font-weight: 400;
}

@media (max-width: 980px) {
  .detail-page {
    height: auto;
    min-height: 100dvh;
    padding: calc(var(--header-h) + 54px) 14px 40px;
  }
  .back-btn {
    left: 14px;
  }
  .detail-layout {
    grid-template-columns: 1fr;
  }
  .detail-stage {
    height: 58dvh;
  }
  .stage-top {
    top: 12px;
  }
  .detail-side {
    min-height: 540px;
  }
  .detail-comments {
    min-height: 380px;
  }
}

@media (max-width: 560px) {
  .detail-stage {
    height: 48dvh;
  }
  .stage-top {
    top: 10px;
    left: 12px;
    right: 12px;
  }
  .stage-fs {
    width: 34px;
    padding: 0;
    justify-content: center;
  }
  .stage-fs span {
    display: none;
  }
  .detail-info {
    padding: 16px;
  }
  .detail-comments__head {
    padding-left: 16px;
    padding-right: 16px;
  }
}
</style>
