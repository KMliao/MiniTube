<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowRight, Flame, LoaderCircle, LockKeyhole, Sparkles } from '@lucide/vue'
import VideoSlide from '@/components/VideoSlide.vue'
import { followingFeed, hotFeed, recommendFeed } from '@/api/feed'
import { ApiError } from '@/api/client'
import type { FeedVideo } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { useUiStore } from '@/stores/ui'

interface FeedEntry {
  video: FeedVideo
  score?: number
  reasons?: string[]
  rank?: number
}

const auth = useAuthStore()
const ui = useUiStore()
const router = useRouter()
const commentsOpen = computed(() => ui.commentsTarget !== null)

const scroller = ref<HTMLElement | null>(null)
const entries = ref<FeedEntry[]>([])
const loading = ref(false)
const initialLoading = ref(false)
const loaded = ref(false)
const error = ref('')
const hasMore = ref(false)
const cursor = ref<number | string | undefined>(undefined)
const activeIndex = ref(0)

let requestId = 0
let abortController: AbortController | null = null
let scrollRaf = 0
let disposed = false

const needsAuth = computed(() => ui.homeTab !== 'hot')
const canLoad = computed(() => !needsAuth.value || auth.isAuthenticated())
const hotBoardLabel = computed(() => {
  if (ui.hotBoard === 'daily') return '日榜'
  if (ui.hotBoard === 'weekly') return '周榜'
  return '实时'
})
const tabLabel = computed(() => {
  if (ui.homeTab === 'hot') return `${hotBoardLabel.value}热榜`
  if (ui.homeTab === 'following') return '关注'
  return '推荐'
})

const hotBoards = [
  { key: 'realtime' as const, label: '实时' },
  { key: 'daily' as const, label: '日榜' },
  { key: 'weekly' as const, label: '周榜' },
]

function dedupe(entryList: FeedEntry[]): FeedEntry[] {
  const seen = new Set<number>()
  return entryList.filter((entry) => {
    if (seen.has(entry.video.id)) return false
    seen.add(entry.video.id)
    return true
  })
}

async function loadPage(reset: boolean): Promise<void> {
  if (!canLoad.value) return
  if (loading.value) return
  if (!reset && (!loaded.value || !hasMore.value)) return

  loading.value = true
  error.value = ''
  const current = ++requestId
  abortController?.abort()
  abortController = new AbortController()
  const signal = abortController.signal

  if (reset) {
    initialLoading.value = true
    entries.value = []
    hasMore.value = false
    cursor.value = undefined
    activeIndex.value = 0
  }

  try {
    if (ui.homeTab === 'hot') {
      const result = await hotFeed(ui.hotBoard, signal)
      if (current !== requestId || disposed) return
      entries.value = result.feed.map((item, index) => ({
        video: item.video,
        score: item.score,
        rank: index + 1,
      }))
      hasMore.value = false
    } else if (ui.homeTab === 'following') {
      const cursorValue = reset ? 0 : Number(cursor.value ?? 0)
      const result = await followingFeed(cursorValue, 10, signal)
      if (current !== requestId || disposed) return
      const incoming = result.feed.map((video) => ({ video }))
      entries.value = reset ? dedupe(incoming) : dedupe([...entries.value, ...incoming])
      cursor.value = result.next_cursor
      hasMore.value = result.has_more
    } else {
      const cursorValue = reset ? '' : String(cursor.value ?? '')
      const result = await recommendFeed(cursorValue, 10, signal)
      if (current !== requestId || disposed) return
      const incoming = result.feed.map((item) => ({
        video: item.video,
        score: item.score,
        reasons: item.reasons,
      }))
      entries.value = reset ? dedupe(incoming) : dedupe([...entries.value, ...incoming])
      cursor.value = result.next_cursor
      hasMore.value = result.has_more
    }
    loaded.value = true
  } catch (err) {
    if (disposed || signal.aborted) return
    if (err instanceof ApiError && err.status === 401) {
      auth.logout()
      // 热榜允许匿名访问：token 失效时退出登录并让 watcher 用匿名身份重新拉取。
      if (ui.homeTab !== 'hot') {
        ui.requireLogin('登录状态已失效，请重新登录')
        error.value = '登录状态已失效'
      }
    } else {
      error.value = err instanceof Error ? err.message : '内容加载失败'
    }
  } finally {
    if (current === requestId) {
      loading.value = false
      initialLoading.value = false
      if (reset) {
        void nextTick(() => {
          if (scroller.value) scroller.value.scrollTop = 0
          activeIndex.value = 0
        })
      }
    }
  }
}

function resetAndLoad(): void {
  abortController?.abort()
  requestId += 1
  loading.value = false
  initialLoading.value = false
  loaded.value = false
  error.value = ''
  entries.value = []
  hasMore.value = false
  cursor.value = undefined
  activeIndex.value = 0
  if (canLoad.value) {
    void loadPage(true)
  } else {
    loaded.value = true
  }
}

function loadMore(): void {
  if (!loading.value && hasMore.value) void loadPage(false)
}

function onScroll(): void {
  if (scrollRaf) return
  scrollRaf = window.requestAnimationFrame(() => {
    scrollRaf = 0
    const el = scroller.value
    if (!el) return
    const height = el.clientHeight || window.innerHeight
    const index = Math.round(el.scrollTop / height)
    activeIndex.value = Math.max(0, Math.min(index, Math.max(entries.value.length - 1, 0)))
    if (el.scrollHeight - el.scrollTop - el.clientHeight < height * 1.3) {
      loadMore()
    }
  })
}

function goHot(): void {
  ui.setHomeTab('hot')
}

function goLogin(): void {
  void router.push({ name: 'login', query: { redirect: '/' } })
}

function goRegister(): void {
  void router.push({ name: 'register', query: { redirect: '/' } })
}

watch(
  () => ui.homeTab,
  () => resetAndLoad(),
)

watch(
  () => ui.hotBoard,
  () => {
    if (ui.homeTab === 'hot') resetAndLoad()
  },
)

watch(
  () => auth.token,
  () => {
    if (canLoad.value) resetAndLoad()
  },
)

onMounted(() => {
  resetAndLoad()
})

onBeforeUnmount(() => {
  disposed = true
  abortController?.abort()
  if (scrollRaf) window.cancelAnimationFrame(scrollRaf)
})
</script>

<template>
  <div class="home-view" :class="{ 'home-view--comments-open': commentsOpen }">
    <div v-if="ui.homeTab === 'hot' && !commentsOpen" class="hot-board-switch" aria-label="热榜周期">
      <button
        v-for="board in hotBoards"
        :key="board.key"
        type="button"
        class="hot-board-switch__item"
        :class="{ 'is-active': ui.hotBoard === board.key }"
        @click="ui.setHotBoard(board.key)"
      >
        {{ board.label }}
      </button>
    </div>

    <div ref="scroller" class="feed-scroller" @scroll.passive="onScroll">
      <template v-if="canLoad">
        <div v-if="initialLoading" class="feed-loading">
          <div class="feed-loading__halo" />
          <LoaderCircle class="spin" :size="26" />
          <strong>正在为你准备{{ tabLabel }}</strong>
          <span>请稍候</span>
        </div>

        <div v-else-if="error && entries.length === 0" class="feed-state">
          <span class="feed-state__icon"><Flame :size="26" /></span>
          <strong>{{ error }}</strong>
          <p v-if="error.includes('频率')">请求过于频繁，等待约一分钟后重试即可。</p>
          <p v-else>内容暂时无法加载，请检查网络后重试。</p>
          <button type="button" class="primary-btn" @click="resetAndLoad">重新加载</button>
        </div>

        <div v-else-if="entries.length === 0" class="feed-state">
          <span class="feed-state__icon"><Sparkles :size="26" /></span>
          <strong>这里还没有视频</strong>
          <p>去发布第一条作品，或者稍后再来看看。</p>
          <RouterLink to="/upload" class="primary-btn">
            发布视频
            <ArrowRight :size="15" />
          </RouterLink>
        </div>

        <template v-else>
          <VideoSlide
            v-for="(entry, index) in entries"
            :key="entry.video.id"
            :video="entry.video"
            :active="index === activeIndex"
            :near="Math.abs(index - activeIndex) <= 1"
            :rank="entry.rank"
            :score="entry.score"
            :reasons="entry.reasons"
          />

          <div class="feed-sentinel">
            <div v-if="loading" class="feed-sentinel__loading">
              <LoaderCircle class="spin" :size="18" />
              <span>加载更多…</span>
            </div>
            <div v-else-if="error" class="feed-sentinel__end">
              <span>{{ error }}</span>
              <button type="button" class="ghost-btn" @click="loadMore">重试</button>
            </div>
            <div v-else-if="hasMore" class="feed-sentinel__hint">
              <span>继续下滑加载更多</span>
            </div>
            <div v-else class="feed-sentinel__end">
              <span>{{ ui.homeTab === 'hot' ? '热榜已经到底了' : '暂时没有更多了' }}</span>
              <RouterLink v-if="ui.homeTab !== 'hot'" to="/upload" class="ghost-btn">去发布</RouterLink>
            </div>
          </div>
        </template>
      </template>

      <div v-else class="feed-gate">
        <div class="feed-gate__orb feed-gate__orb--a" />
        <div class="feed-gate__orb feed-gate__orb--b" />

        <div class="feed-gate__card">
          <span class="feed-gate__icon"><LockKeyhole :size="26" /></span>
          <span class="feed-gate__eyebrow">{{ ui.homeTab === 'following' ? 'FOLLOWING' : 'FOR YOU' }}</span>
          <h2>{{ ui.homeTab === 'following' ? '关注流需要登录' : '推荐流需要登录' }}</h2>
          <p>
            登录后即可浏览关注创作者的动态，并获取为你挑选的内容。
          </p>

          <div class="feed-gate__actions">
            <button type="button" class="primary-btn" @click="goLogin">登录</button>
            <button type="button" class="ghost-btn" @click="goRegister">注册新账号</button>
          </div>

          <button type="button" class="feed-gate__hot" @click="goHot">
            <Flame :size="15" />
            先看无需登录的热榜
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.home-view {
  position: relative;
  height: 100dvh;
  overflow: hidden;
}

.hot-board-switch {
  position: absolute;
  top: 82px;
  left: 50%;
  z-index: 20;
  display: inline-flex;
  gap: 3px;
  padding: 4px;
  border-radius: 999px;
  background: rgba(10, 10, 16, 0.58);
  border: 1px solid rgba(255, 255, 255, 0.1);
  box-shadow: 0 10px 30px rgba(0, 0, 0, 0.32);
  backdrop-filter: blur(16px);
  transform: translateX(-50%);
}

.hot-board-switch__item {
  height: 30px;
  padding: 0 13px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: rgba(255, 255, 255, 0.58);
  font: inherit;
  font-size: 12px;
  font-weight: 650;
  cursor: pointer;
  transition:
    color 160ms ease,
    background 160ms ease;
}

.hot-board-switch__item:hover {
  color: #fff;
}

.hot-board-switch__item.is-active {
  color: #061014;
  background: linear-gradient(135deg, #8ffffb, #25f4ee);
}

@media (max-width: 720px) {
  .hot-board-switch {
    top: 74px;
  }
}

.feed-scroller {
  width: 100vw;
  height: 100dvh;
  overflow-y: auto;
  overflow-x: hidden;
  scroll-snap-type: y mandatory;
  scrollbar-width: none;
  overscroll-behavior-y: contain;
  transition: width 260ms cubic-bezier(0.2, 0.8, 0.2, 1);
}

/* 评论区打开时，Feed 收窄到左侧一半，右侧交给评论抽屉。 */
.home-view--comments-open .feed-scroller {
  width: 50vw;
}

/* 分屏时保留完整视频画面，不再像全屏时那样裁切。 */
.home-view--comments-open :deep(.video-el) {
  object-fit: contain;
}

@media (max-width: 900px) {
  .home-view--comments-open .feed-scroller {
    width: 100vw;
  }
}

.feed-scroller::-webkit-scrollbar {
  display: none;
}

.feed-loading {
  position: relative;
  height: 100dvh;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  overflow: hidden;
  color: rgba(255, 255, 255, 0.48);
  font-size: 12.5px;
}

.feed-loading__halo {
  position: absolute;
  width: 460px;
  height: 460px;
  border-radius: 50%;
  background: radial-gradient(circle, rgba(254, 44, 85, 0.16), rgba(37, 244, 238, 0.06) 45%, transparent 70%);
  filter: blur(10px);
  animation: breathe 3.2s ease-in-out infinite;
}

.feed-loading strong {
  position: relative;
  margin-top: 8px;
  color: rgba(255, 255, 255, 0.82);
  font-size: 15px;
}

.feed-loading span {
  position: relative;
}

@keyframes breathe {
  0%,
  100% {
    transform: scale(0.92);
    opacity: 0.75;
  }
  50% {
    transform: scale(1.08);
    opacity: 1;
  }
}

.feed-state {
  height: 100dvh;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 24px;
  text-align: center;
}

.feed-state__icon {
  width: 62px;
  height: 62px;
  display: grid;
  place-items: center;
  margin-bottom: 6px;
  border-radius: 20px;
  background: linear-gradient(135deg, rgba(254, 44, 85, 0.16), rgba(37, 244, 238, 0.1));
  border: 1px solid rgba(255, 255, 255, 0.1);
  color: #fff;
}

.feed-state strong {
  font-size: 17px;
}

.feed-state p {
  max-width: 380px;
  margin: 0 0 8px;
  color: rgba(255, 255, 255, 0.48);
  font-size: 13px;
  line-height: 1.65;
}

.feed-sentinel {
  min-height: 34vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 40px 20px 70px;
  scroll-snap-align: none;
}

.feed-sentinel__loading,
.feed-sentinel__hint,
.feed-sentinel__end {
  display: flex;
  align-items: center;
  gap: 10px;
  color: rgba(255, 255, 255, 0.34);
  font-size: 12px;
}

.feed-sentinel__end {
  flex-direction: column;
  gap: 12px;
}

.feed-gate {
  position: relative;
  height: 100dvh;
  display: grid;
  place-items: center;
  padding: 100px 24px 50px;
  overflow: hidden;
}

.feed-gate__orb {
  position: absolute;
  border-radius: 50%;
  filter: blur(90px);
  opacity: 0.5;
  pointer-events: none;
}

.feed-gate__orb--a {
  width: 520px;
  height: 520px;
  left: -120px;
  top: 4%;
  background: radial-gradient(circle, rgba(254, 44, 85, 0.32), transparent 68%);
}

.feed-gate__orb--b {
  width: 460px;
  height: 460px;
  right: -100px;
  bottom: 2%;
  background: radial-gradient(circle, rgba(37, 244, 238, 0.24), transparent 68%);
}

.feed-gate__card {
  position: relative;
  width: min(480px, 100%);
  padding: 38px 34px 30px;
  border-radius: 26px;
  background:
    linear-gradient(180deg, rgba(30, 30, 40, 0.9), rgba(14, 14, 20, 0.94));
  border: 1px solid rgba(255, 255, 255, 0.1);
  box-shadow: 0 30px 110px rgba(0, 0, 0, 0.5);
  backdrop-filter: blur(24px);
  text-align: center;
}

.feed-gate__icon {
  width: 62px;
  height: 62px;
  margin: 0 auto 14px;
  display: grid;
  place-items: center;
  border-radius: 19px;
  background: linear-gradient(135deg, rgba(37, 244, 238, 0.16), rgba(254, 44, 85, 0.18));
  border: 1px solid rgba(255, 255, 255, 0.12);
  color: #fff;
}

.feed-gate__eyebrow {
  display: block;
  margin-bottom: 7px;
  color: rgba(37, 244, 238, 0.6);
  font-size: 9px;
  font-weight: 700;
  letter-spacing: 0.26em;
}

.feed-gate__card h2 {
  margin: 0;
  font-size: 24px;
  letter-spacing: -0.03em;
}

.feed-gate__card p {
  margin: 12px 0 0;
  color: rgba(255, 255, 255, 0.54);
  font-size: 13px;
  line-height: 1.75;
}

.feed-gate__actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 9px;
  margin-top: 22px;
}

.feed-gate__hot {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-top: 18px;
  padding: 7px 12px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: rgba(255, 255, 255, 0.45);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.feed-gate__hot:hover {
  color: #ffd79a;
}

@media (max-width: 720px) {
  .feed-gate {
    padding: 78px 16px 28px;
  }
  .feed-gate__card {
    padding: 30px 22px 24px;
  }
  .feed-gate__card h2 {
    font-size: 21px;
  }
}
</style>
