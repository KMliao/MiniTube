<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  Bookmark,
  CalendarDays,
  CalendarRange,
  Check,
  Ellipsis,
  Eye,
  Flame,
  Heart,
  MessageCircle,
  Music2,
  Play,
  Plus,
  Share2,
  Sparkles,
  Volume2,
  VolumeX,
} from '@lucide/vue'
import Avatar from '@/components/Avatar.vue'
import { coverUrl, playUrl } from '@/lib/media'
import { formatCount, reasonLabel, statusLabel } from '@/lib/format'
import { userViewOf } from '@/lib/userProfile'
import { useAuthStore } from '@/stores/auth'
import { useInteractionStore } from '@/stores/interactions'
import { useUiStore } from '@/stores/ui'
import { toast } from '@/composables/useToast'
import type { FeedVideo, HotBoard } from '@/api/types'

const props = withDefaults(
  defineProps<{
    video: FeedVideo
    active: boolean
    near: boolean
    rank?: number
    score?: number
    reasons?: string[]
    board?: HotBoard
  }>(),
  { rank: 0, score: 0, reasons: () => [], board: 'realtime' },
)

const auth = useAuthStore()
const interactions = useInteractionStore()
const ui = useUiStore()

const videoEl = ref<HTMLVideoElement | null>(null)
const paused = ref(true)
const mediaError = ref(false)
const coverFailed = ref(false)
const progress = ref(0)
const burst = ref(false)
let clickTimer: number | null = null

const author = computed(() => {
  const own = auth.user?.id === props.video.user_id ? auth.user?.username : undefined
  return userViewOf(props.video.user_id, own)
})
const isSelf = computed(() => auth.user?.id === props.video.user_id)
// Feed/List/Hot/Recommend 现在只返回 ready 视频。
const playable = computed(() => props.video.status === 'ready')
const showPauseState = computed(
  () => props.active && paused.value && playable.value && !mediaError.value,
)
const videoSrc = computed(() => (props.near && playable.value ? playUrl(props.video.id) : undefined))
// 后端把封面 302 也计入全局限流，Feed 一次性挂载几十条时不能同时拉所有封面。
// 只为当前项和前后各一条加载封面，滚动到附近时再按需请求。
const poster = computed(() => (props.near ? coverUrl(props.video.id) : undefined))
const liked = computed(() => interactions.isLiked(props.video.id))
const likePending = computed(() => interactions.isLiking(props.video.id))
const likeCount = computed(
  () => interactions.likeCountOf(props.video.id) ?? props.video.like_count,
)
const favorited = computed(() => interactions.isFavorited(props.video.id))
const favoritePending = computed(() => interactions.isFavoriting(props.video.id))
const favoriteCount = computed(
  () => interactions.favoriteCountOf(props.video.id) ?? props.video.favorite_count,
)
const commentCount = computed(
  () => interactions.commentCountOf(props.video.id) ?? props.video.comment_count,
)
const viewCount = computed(
  () => interactions.viewCountOf(props.video.id) ?? props.video.view_count,
)
const following = computed(() => interactions.isFollowing(props.video.user_id))
const followPending = computed(() => interactions.isFollowPending(props.video.user_id))
const reasons = computed(() => (props.reasons ?? []).slice(0, 3).map(reasonLabel))
const rankLabel = computed(() => {
  if (props.board === 'daily') return '日榜'
  if (props.board === 'weekly') return '周榜'
  return '实时'
})
const rankIcon = computed(() => {
  if (props.board === 'daily') return CalendarDays
  if (props.board === 'weekly') return CalendarRange
  return Flame
})

const ambientStyle = computed(() => {
  if (!props.near || coverFailed.value || !poster.value) {
    return {
      background: `radial-gradient(circle at 50% 30%, hsl(${(props.video.id * 37) % 360} 48% 18% / 0.7), transparent 70%)`,
    }
  }
  return { backgroundImage: `url("${poster.value}")` }
})

function tryPlay(): void {
  const el = videoEl.value
  if (!el || !props.active) return
  el.muted = ui.muted
  el.play()
    .then(() => {
      paused.value = false
      mediaError.value = false
    })
    .catch(() => {
      paused.value = true
    })
}

function pause(): void {
  videoEl.value?.pause()
  paused.value = true
}

function watchActive(): void {
  if (props.active) {
    void nextTick(tryPlay)
  } else {
    pause()
  }
}

watch(() => props.active, watchActive)
watch(() => videoSrc.value, () => nextTick(watchActive))
watch(
  () => ui.muted,
  (muted) => {
    if (videoEl.value) videoEl.value.muted = muted
  },
)
// 用后端 Feed 快照初始化点赞状态与计数；登录/匿名切换后重新拉取的 Feed 会再次覆盖。
watch(() => props.video, (video) => interactions.hydrateFromFeed(video), { immediate: true })

function onCanPlay(): void {
  if (props.active && paused.value) tryPlay()
}

function clearClickTimer(): void {
  if (clickTimer !== null) {
    window.clearTimeout(clickTimer)
    clickTimer = null
  }
}

function onVideoClick(event: MouseEvent): void {
  // 等待双击判定，避免双击点赞时先触发一次暂停/播放。
  if (event.detail > 1) {
    clearClickTimer()
    return
  }
  clearClickTimer()
  clickTimer = window.setTimeout(() => {
    clickTimer = null
    togglePlay()
  }, 220)
}

function togglePlay(): void {
  if (!playable.value) {
    toast(statusLabel(props.video.status) + '，暂时无法播放', 'info')
    return
  }
  if (mediaError.value) {
    mediaError.value = false
    videoEl.value?.load()
    void nextTick(tryPlay)
    return
  }
  if (paused.value) {
    tryPlay()
  } else {
    pause()
  }
}

function onTimeUpdate(): void {
  const el = videoEl.value
  if (!el || !el.duration || !Number.isFinite(el.duration)) return
  progress.value = (el.currentTime / el.duration) * 100
}

function onMediaError(): void {
  mediaError.value = true
  paused.value = true
}

async function handleLike(): Promise<void> {
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后就可以点赞了')
    return
  }
  if (likePending.value) return
  try {
    const result = await interactions.toggleLike(props.video.id)
    if (result === 'liked') {
      burst.value = true
      window.setTimeout(() => (burst.value = false), 700)
    }
  } catch (error) {
    if (interactions.isAuthError(error)) {
      ui.requireLogin('登录状态已失效，请重新登录')
      return
    }
    toast(error instanceof Error ? error.message : '点赞失败，请稍后再试', 'error')
  }
}

async function handleFavorite(): Promise<void> {
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后就可以收藏视频')
    return
  }
  if (favoritePending.value) return
  try {
    const result = await interactions.toggleFavorite(props.video.id)
    toast(result === 'favorited' ? '已收藏，可在个人主页查看' : '已取消收藏', 'success')
  } catch (error) {
    if (interactions.isAuthError(error)) {
      ui.requireLogin('登录状态已失效，请重新登录')
      return
    }
    toast(error instanceof Error ? error.message : '收藏失败，请稍后再试', 'error')
  }
}

async function handleDoubleClick(): Promise<void> {
  clearClickTimer()
  if (!liked.value) {
    await handleLike()
  } else {
    burst.value = true
    window.setTimeout(() => (burst.value = false), 700)
  }
}

async function handleFollow(): Promise<void> {
  if (isSelf.value) return
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后就可以关注作者了')
    return
  }
  if (followPending.value) return
  try {
    const nowFollowing = await interactions.toggleFollow(props.video.user_id)
    toast(nowFollowing ? `已关注 ${author.value.username}` : '已取消关注', 'success')
  } catch (error) {
    if (interactions.isAuthError(error)) {
      ui.requireLogin('登录状态已失效，请重新登录')
      return
    }
    toast(error instanceof Error ? error.message : '操作失败，请稍后再试', 'error')
  }
}

function openComments(): void {
  ui.openComments(props.video)
}

async function share(): Promise<void> {
  const url = `${window.location.origin}/videos/${props.video.id}`
  try {
    await navigator.clipboard.writeText(url)
    toast('链接已复制，去分享给朋友吧', 'success')
  } catch {
    toast(url, 'info', 6000)
  }
}

onMounted(() => {
  if (props.active) void nextTick(tryPlay)
})
onBeforeUnmount(() => {
  clearClickTimer()
  videoEl.value?.pause()
})
</script>

<template>
  <article class="video-slide" :class="{ 'is-active': active }">
    <div class="video-slide__ambient" :style="ambientStyle" />
    <div class="video-shell">
      <video
        ref="videoEl"
        class="video-el"
        :src="videoSrc"
        :poster="poster"
        loop
        playsinline
        preload="metadata"
        :aria-label="video.title"
        @canplay="onCanPlay"
        @timeupdate="onTimeUpdate"
        @error="onMediaError"
        @play="paused = false"
        @pause="paused = true"
        @click="onVideoClick"
        @dblclick="handleDoubleClick"
      />

      <img
        v-if="!coverFailed && near"
        class="cover-probe"
        :src="poster"
        alt=""
        aria-hidden="true"
        @error="coverFailed = true"
      />

      <button
        type="button"
        class="pause-state"
        :class="{ 'is-visible': showPauseState }"
        :aria-hidden="!showPauseState"
        :tabindex="showPauseState ? 0 : -1"
        aria-label="视频已暂停，点击继续播放"
        @click.stop="togglePlay"
      >
        <span class="pause-state__disc">
          <Play :size="40" fill="currentColor" :stroke-width="3" />
        </span>
      </button>

      <div v-if="!playable || mediaError" class="media-notice">
        <strong>{{ mediaError ? '视频暂时无法播放' : statusLabel(video.status) }}</strong>
        <span v-if="video.status === 'processing'">视频正在处理中，请稍后再来看看</span>
        <span v-else-if="mediaError">视频暂时无法播放，请稍后重试</span>
        <span v-else>视频尚未就绪</span>
      </div>

      <div class="bottom-scrim" />

      <div
        v-if="rank > 0 && rank <= 10"
        class="rank-badge"
        :class="[`rank-badge--${board}`, `rank-${Math.min(rank, 4)}`]"
      >
        <span class="rank-badge__icon">
          <component :is="rankIcon" :size="14" :stroke-width="2.2" />
        </span>
        <span class="rank-badge__no">{{ String(rank).padStart(2, '0') }}</span>
        <span class="rank-badge__label">{{ rankLabel }}</span>
      </div>

      <div class="slide-meta">
        <RouterLink :to="`/u/${video.user_id}`" class="author-link">
          @{{ author.username }}
        </RouterLink>

        <h2 class="slide-title">{{ video.title }}</h2>
        <p v-if="video.description" class="slide-desc">{{ video.description }}</p>

        <div v-if="reasons.length" class="reason-chips">
          <span v-for="reason in reasons" :key="reason" class="reason-chip">
            <Sparkles :size="11" />
            {{ reason }}
          </span>
        </div>

        <div class="music-line">
          <Eye :size="14" :stroke-width="2.2" />
          <span class="music-line__text">{{ formatCount(viewCount) }} 次播放</span>
          <span class="music-line__sep">·</span>
          <Music2 :size="14" :stroke-width="2.2" />
          <span class="music-line__text">原创音乐 · {{ author.username }}</span>
        </div>
      </div>

      <aside class="action-rail" aria-label="视频操作">
        <div class="rail-avatar">
          <RouterLink :to="`/u/${video.user_id}`" class="rail-avatar__link">
            <Avatar :user-id="video.user_id" :username="author.username" :size="50" ring />
          </RouterLink>
          <button
            v-if="!isSelf"
            type="button"
            class="follow-badge"
            :class="{ 'is-following': following }"
            :disabled="followPending"
            :title="following ? '取消关注' : '关注作者'"
            @click="handleFollow"
          >
            <Check v-if="following" :size="12" :stroke-width="3" />
            <Plus v-else :size="14" :stroke-width="3" />
          </button>
        </div>

        <button type="button" class="rail-action" :class="{ 'is-liked': liked }" @click="handleLike">
          <span class="rail-action__disc">
            <Heart :size="25" :stroke-width="2" :fill="liked ? 'currentColor' : 'none'" />
          </span>
          <span class="rail-action__label">{{ formatCount(likeCount) }}</span>
        </button>

        <button
          type="button"
          class="rail-action"
          :class="{ 'is-favorited': favorited }"
          :disabled="favoritePending"
          :aria-label="favorited ? '取消收藏' : '收藏'"
          :title="favorited ? '取消收藏' : '收藏'"
          @click="handleFavorite"
        >
          <span class="rail-action__disc">
            <Bookmark :size="24" :stroke-width="2" :fill="favorited ? 'currentColor' : 'none'" />
          </span>
          <span class="rail-action__label">{{ formatCount(favoriteCount) }}</span>
        </button>

        <button type="button" class="rail-action" @click="openComments">
          <span class="rail-action__disc"><MessageCircle :size="25" :stroke-width="2" /></span>
          <span class="rail-action__label">{{ formatCount(commentCount) }}</span>
        </button>

        <button type="button" class="rail-action" @click="share">
          <span class="rail-action__disc"><Share2 :size="24" :stroke-width="2" /></span>
          <span class="rail-action__label">分享</span>
        </button>

        <RouterLink class="rail-action" :to="`/videos/${video.id}`">
          <span class="rail-action__disc"><Ellipsis :size="25" :stroke-width="2" /></span>
          <span class="rail-action__label">详情</span>
        </RouterLink>
      </aside>

      <button type="button" class="mute-btn" :aria-label="ui.muted ? '取消静音' : '静音'" @click="ui.toggleMuted()">
        <VolumeX v-if="ui.muted" :size="18" />
        <Volume2 v-else :size="18" />
      </button>

      <div class="play-progress"><span :style="{ width: `${progress}%` }" /></div>

      <Transition name="burst">
        <div v-if="burst" class="heart-burst"><Heart :size="92" fill="currentColor" :stroke-width="0" /></div>
      </Transition>
    </div>
  </article>
</template>

<style scoped>
.video-slide {
  position: relative;
  width: 100%;
  height: 100dvh;
  scroll-snap-align: start;
  scroll-snap-stop: always;
  overflow: hidden;
  background: #050507;
}

.video-slide__ambient {
  position: absolute;
  inset: -8%;
  background-position: center;
  background-size: cover;
  filter: blur(64px) saturate(1.35) brightness(0.55);
  transform: scale(1.15);
  opacity: 0.55;
  pointer-events: none;
}

.video-shell {
  position: relative;
  width: 100%;
  height: 100%;
  margin: 0 auto;
  display: flex;
  align-items: center;
  justify-content: center;
}

.video-el {
  width: 100%;
  height: 100%;
  /* 桌面端铺满宽度；移动端保留完整画面，避免竖屏裁切过重。 */
  object-fit: cover;
  background: transparent;
  cursor: pointer;
}

@media (max-width: 900px) {
  .video-el {
    object-fit: contain;
  }
}

.cover-probe {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
  pointer-events: none;
}

.pause-state {
  position: absolute;
  left: 50%;
  top: 50%;
  z-index: 3;
  display: grid;
  place-items: center;
  padding: 0;
  border: 0;
  background: transparent;
  color: #fff;
  font: inherit;
  opacity: 0;
  visibility: hidden;
  pointer-events: none;
  transform: translate(-50%, -50%) scale(0.92);
  transition:
    opacity 240ms cubic-bezier(0.4, 0, 0.2, 1),
    transform 260ms cubic-bezier(0.4, 0, 0.2, 1),
    visibility 0s linear 260ms;
  cursor: pointer;
}

.pause-state.is-visible {
  opacity: 1;
  visibility: visible;
  pointer-events: auto;
  transform: translate(-50%, -50%) scale(1);
  transition:
    opacity 300ms cubic-bezier(0.22, 1, 0.36, 1),
    transform 340ms cubic-bezier(0.16, 1, 0.3, 1),
    visibility 0s;
}

.pause-state__disc {
  width: 88px;
  height: 88px;
  display: grid;
  place-items: center;
  border: 1px solid rgba(255, 255, 255, 0.18);
  border-radius: 50%;
  background:
    radial-gradient(circle at 50% 22%, rgba(255, 255, 255, 0.14), transparent 58%),
    rgba(8, 8, 14, 0.42);
  box-shadow:
    0 16px 48px rgba(0, 0, 0, 0.36),
    inset 0 1px 0 rgba(255, 255, 255, 0.14);
  color: rgba(255, 255, 255, 0.9);
  transition:
    transform 180ms ease,
    background 180ms ease,
    border-color 180ms ease;
}

.pause-state:hover .pause-state__disc {
  border-color: rgba(255, 255, 255, 0.28);
  background:
    radial-gradient(circle at 50% 22%, rgba(255, 255, 255, 0.2), transparent 58%),
    rgba(8, 8, 14, 0.54);
  transform: scale(1.05);
}

.pause-state:focus-visible {
  outline: none;
}

.pause-state:focus-visible .pause-state__disc {
  outline: 2px solid rgba(37, 244, 238, 0.7);
  outline-offset: 3px;
}

.pause-state__disc svg {
  margin-left: 4px;
  opacity: 0.86;
}

.media-notice {
  position: absolute;
  left: 50%;
  top: 46%;
  width: min(320px, 70vw);
  padding: 18px 20px;
  border-radius: 16px;
  background: rgba(14, 14, 20, 0.78);
  border: 1px solid rgba(255, 255, 255, 0.1);
  backdrop-filter: blur(18px);
  transform: translate(-50%, -50%);
  text-align: center;
}

.media-notice strong {
  display: block;
  margin-bottom: 6px;
  font-size: 15px;
}

.media-notice span {
  color: rgba(255, 255, 255, 0.55);
  font-size: 12px;
  line-height: 1.6;
}

.bottom-scrim {
  position: absolute;
  inset: auto 0 0 0;
  height: 46%;
  background: linear-gradient(180deg, transparent, rgba(0, 0, 0, 0.42) 46%, rgba(0, 0, 0, 0.78));
  pointer-events: none;
}

.rank-badge {
  position: absolute;
  left: 104px;
  top: 92px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px 8px 9px;
  border-radius: 12px;
  /* 深色底保证在亮色/杂色视频上也有稳定对比度。 */
  background: rgba(8, 8, 13, 0.78);
  border: 1px solid rgba(255, 255, 255, 0.16);
  box-shadow:
    0 8px 24px rgba(0, 0, 0, 0.4),
    inset 0 1px 0 rgba(255, 255, 255, 0.08);
  backdrop-filter: blur(18px) saturate(1.15);
  -webkit-backdrop-filter: blur(18px) saturate(1.15);
  isolation: isolate;
  overflow: hidden;
}

/* 榜单色只作为低饱和氛围层，不能牺牲文字可读性。 */
.rank-badge::before {
  content: '';
  position: absolute;
  inset: 0;
  z-index: -1;
  pointer-events: none;
}

.rank-badge > * {
  position: relative;
  z-index: 1;
}

.rank-badge__icon {
  width: 22px;
  height: 22px;
  display: grid;
  place-items: center;
  border-radius: 7px;
  color: #ffd27a;
  background: rgba(255, 210, 122, 0.16);
}

.rank-badge__no {
  font-size: 24px;
  font-weight: 800;
  letter-spacing: -0.06em;
  line-height: 1;
  background: linear-gradient(135deg, #ffe28a, #ff9a3d);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
  filter: drop-shadow(0 1px 3px rgba(0, 0, 0, 0.75));
}

.rank-badge__label {
  color: #f2f2f6;
  font-size: 10px;
  font-weight: 700;
  letter-spacing: 0.14em;
  text-shadow: 0 1px 3px rgba(0, 0, 0, 0.8);
}

/* 实时榜：暖色火焰 */
.rank-badge--realtime {
  border-color: rgba(255, 154, 61, 0.4);
}
.rank-badge--realtime::before {
  background: linear-gradient(135deg, rgba(254, 44, 85, 0.26), rgba(255, 154, 61, 0.12));
}
.rank-badge--realtime .rank-badge__icon {
  color: #ffb15c;
  background: rgba(255, 154, 61, 0.2);
}

/* 日榜：青蓝日历 */
.rank-badge--daily {
  border-color: rgba(37, 244, 238, 0.4);
}
.rank-badge--daily::before {
  background: linear-gradient(135deg, rgba(37, 244, 238, 0.22), rgba(69, 125, 255, 0.12));
}
.rank-badge--daily .rank-badge__icon {
  color: #8ffffb;
  background: rgba(37, 244, 238, 0.18);
}
.rank-badge--daily .rank-badge__no {
  background: linear-gradient(135deg, #d7ffff, #25f4ee);
  -webkit-background-clip: text;
  background-clip: text;
}

/* 周榜：紫粉日历范围 */
.rank-badge--weekly {
  border-color: rgba(196, 167, 255, 0.42);
}
.rank-badge--weekly::before {
  background: linear-gradient(135deg, rgba(196, 167, 255, 0.24), rgba(254, 44, 85, 0.1));
}
.rank-badge--weekly .rank-badge__icon {
  color: #d3bdff;
  background: rgba(196, 167, 255, 0.2);
}
.rank-badge--weekly .rank-badge__no {
  background: linear-gradient(135deg, #f0e7ff, #b391ff);
  -webkit-background-clip: text;
  background-clip: text;
}

/* 前三名的数字保留金属质感，但每个榜单有自己的色系。 */
.rank-badge--realtime.rank-1 .rank-badge__no {
  background: linear-gradient(135deg, #fff2a8, #ffb21f);
  -webkit-background-clip: text;
  background-clip: text;
}
.rank-badge--realtime.rank-2 .rank-badge__no {
  background: linear-gradient(135deg, #f1f4ff, #aebdff);
  -webkit-background-clip: text;
  background-clip: text;
}
.rank-badge--realtime.rank-3 .rank-badge__no {
  background: linear-gradient(135deg, #ffd0ad, #ff875c);
  -webkit-background-clip: text;
  background-clip: text;
}

.rank-badge--daily.rank-1 .rank-badge__no {
  background: linear-gradient(135deg, #ffffff, #25f4ee);
  -webkit-background-clip: text;
  background-clip: text;
}
.rank-badge--daily.rank-2 .rank-badge__no {
  background: linear-gradient(135deg, #dffeff, #6b9cff);
  -webkit-background-clip: text;
  background-clip: text;
}
.rank-badge--daily.rank-3 .rank-badge__no {
  background: linear-gradient(135deg, #bfe9ff, #408cff);
  -webkit-background-clip: text;
  background-clip: text;
}

.rank-badge--weekly.rank-1 .rank-badge__no {
  background: linear-gradient(135deg, #fff0ff, #b391ff);
  -webkit-background-clip: text;
  background-clip: text;
}
.rank-badge--weekly.rank-2 .rank-badge__no {
  background: linear-gradient(135deg, #f3e9ff, #d27dff);
  -webkit-background-clip: text;
  background-clip: text;
}
.rank-badge--weekly.rank-3 .rank-badge__no {
  background: linear-gradient(135deg, #ffd9f1, #a86eff);
  -webkit-background-clip: text;
  background-clip: text;
}

.slide-meta {
  position: absolute;
  left: 104px;
  bottom: 58px;
  width: min(560px, 52vw);
  z-index: 2;
  text-shadow: 0 2px 18px rgba(0, 0, 0, 0.5);
}

.author-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: #fff;
  font-size: 17px;
  font-weight: 700;
  text-decoration: none;
}

.author-link:hover {
  color: #b8fffd;
}

.slide-title {
  margin: 10px 0 0;
  color: #fff;
  font-size: clamp(19px, 2vw, 25px);
  line-height: 1.35;
  font-weight: 750;
  letter-spacing: -0.02em;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.slide-desc {
  margin: 8px 0 0;
  color: rgba(255, 255, 255, 0.74);
  font-size: 14px;
  line-height: 1.65;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.reason-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 12px;
}

.reason-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 9px;
  border-radius: 999px;
  background: rgba(37, 244, 238, 0.1);
  border: 1px solid rgba(37, 244, 238, 0.22);
  color: #a9fffd;
  font-size: 11px;
  font-weight: 600;
  text-shadow: none;
  backdrop-filter: blur(8px);
}

.music-line {
  display: flex;
  align-items: center;
  gap: 7px;
  margin-top: 14px;
  color: rgba(255, 255, 255, 0.58);
  font-size: 12px;
}

.music-line__text {
  max-width: 260px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.music-line__sep {
  opacity: 0.45;
}

.action-rail {
  position: absolute;
  right: 26px;
  bottom: 62px;
  z-index: 3;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 18px;
}

.rail-avatar {
  position: relative;
  margin-bottom: 6px;
}

.rail-avatar__link {
  display: block;
  border-radius: 50%;
  transition: transform 180ms ease;
}

.rail-avatar__link:hover {
  transform: scale(1.05);
}

.follow-badge {
  position: absolute;
  left: 50%;
  bottom: -10px;
  width: 22px;
  height: 22px;
  display: grid;
  place-items: center;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: #fe2c55;
  color: #fff;
  transform: translateX(-50%);
  cursor: pointer;
  box-shadow: 0 4px 14px rgba(254, 44, 85, 0.4);
  transition:
    transform 160ms ease,
    background 160ms ease;
}

.follow-badge:hover {
  transform: translateX(-50%) scale(1.12);
}

.follow-badge.is-following {
  background: #2c2c38;
  color: #a9fffd;
}

.follow-badge:disabled {
  opacity: 0.6;
  cursor: wait;
}

.rail-action {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  padding: 0;
  border: 0;
  background: transparent;
  color: #fff;
  text-decoration: none;
  cursor: pointer;
}

.rail-action__disc {
  width: 52px;
  height: 52px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: rgba(16, 16, 22, 0.5);
  border: 1px solid rgba(255, 255, 255, 0.1);
  backdrop-filter: blur(14px);
  -webkit-backdrop-filter: blur(14px);
  transition:
    transform 170ms ease,
    background 170ms ease,
    color 170ms ease;
}

.rail-action:hover .rail-action__disc {
  transform: translateY(-2px) scale(1.04);
  background: rgba(36, 36, 46, 0.72);
}

.rail-action.is-liked {
  color: #fe2c55;
}

.rail-action.is-liked .rail-action__disc {
  background: rgba(254, 44, 85, 0.14);
  border-color: rgba(254, 44, 85, 0.34);
  box-shadow: 0 0 24px rgba(254, 44, 85, 0.24);
}

.rail-action.is-favorited {
  color: #ffd166;
}

.rail-action.is-favorited .rail-action__disc {
  background: rgba(255, 209, 102, 0.14);
  border-color: rgba(255, 209, 102, 0.34);
  box-shadow: 0 0 24px rgba(255, 209, 102, 0.22);
}

.rail-action:disabled {
  opacity: 0.65;
  cursor: wait;
}

.rail-action__label {
  font-size: 11px;
  font-weight: 600;
  color: rgba(255, 255, 255, 0.82);
  text-shadow: 0 1px 8px rgba(0, 0, 0, 0.6);
}

.mute-btn {
  position: absolute;
  right: 28px;
  bottom: 16px;
  width: 36px;
  height: 36px;
  display: grid;
  place-items: center;
  border: 1px solid rgba(255, 255, 255, 0.1);
  border-radius: 50%;
  background: rgba(12, 12, 18, 0.5);
  color: rgba(255, 255, 255, 0.72);
  backdrop-filter: blur(12px);
  cursor: pointer;
}

.mute-btn:hover {
  color: #fff;
  background: rgba(28, 28, 38, 0.72);
}

.play-progress {
  position: absolute;
  inset: auto 0 0 0;
  height: 2px;
  background: rgba(255, 255, 255, 0.12);
  z-index: 3;
}

.play-progress span {
  display: block;
  height: 100%;
  background: linear-gradient(90deg, #25f4ee, #fe2c55);
  box-shadow: 0 0 10px rgba(254, 44, 85, 0.65);
  transition: width 120ms linear;
}

.heart-burst {
  position: absolute;
  left: 50%;
  top: 46%;
  z-index: 5;
  color: #fe2c55;
  transform: translate(-50%, -50%);
  filter: drop-shadow(0 0 28px rgba(254, 44, 85, 0.65));
  pointer-events: none;
}

.burst-enter-active {
  animation: heart-pop 700ms cubic-bezier(0.16, 1, 0.3, 1);
}

@keyframes heart-pop {
  0% {
    opacity: 0;
    transform: translate(-50%, -50%) scale(0.3) rotate(-12deg);
  }
  35% {
    opacity: 1;
    transform: translate(-50%, -50%) scale(1.15) rotate(4deg);
  }
  70% {
    opacity: 1;
    transform: translate(-50%, -50%) scale(0.96) rotate(0);
  }
  100% {
    opacity: 0;
    transform: translate(-50%, -54%) scale(1.05);
  }
}

@media (max-width: 1180px) {
  .rank-badge {
    left: 28px;
  }
  .slide-meta {
    left: 28px;
  }
}

@media (max-width: 720px) {
  .video-slide__ambient {
    opacity: 0.4;
  }
  .slide-meta {
    left: 16px;
    right: 86px;
    width: auto;
    bottom: 54px;
  }
  .author-link {
    font-size: 15px;
  }
  .slide-title {
    font-size: 18px;
  }
  .slide-desc {
    font-size: 13px;
    -webkit-line-clamp: 2;
  }
  .action-rail {
    right: 8px;
    bottom: 58px;
    gap: 14px;
  }
  .rail-action__disc {
    width: 44px;
    height: 44px;
  }
  .rail-action__label {
    font-size: 10px;
  }
  .rail-avatar :deep(.avatar) {
    width: 42px !important;
    height: 42px !important;
  }
  .mute-btn {
    right: 10px;
    bottom: 12px;
  }
  .rank-badge {
    left: 16px;
    top: 70px;
    padding: 6px 10px;
  }
  .rank-badge__no {
    font-size: 19px;
  }
  .pause-state__disc {
    width: 70px;
    height: 70px;
  }
  .reason-chips {
    display: none;
  }
  .music-line {
    margin-top: 10px;
  }
}
</style>
