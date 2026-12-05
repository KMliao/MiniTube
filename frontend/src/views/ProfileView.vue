<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { CalendarDays, LoaderCircle, LogOut, Upload } from '@lucide/vue'
import Avatar from '@/components/Avatar.vue'
import VideoGrid from '@/components/VideoGrid.vue'
import { favoritesFeed } from '@/api/feed'
import { listFollowingUsers } from '@/api/users'
import { listMyReadyVideos } from '@/api/videos'
import type { FeedVideo, PublicUserProfile, VideoLite } from '@/api/types'
import { formatDate } from '@/lib/format'
import { cacheUserProfiles } from '@/lib/userProfile'
import { useAuthStore } from '@/stores/auth'
import { useInteractionStore } from '@/stores/interactions'
import { toast } from '@/composables/useToast'

const auth = useAuthStore()
const interactions = useInteractionStore()
const router = useRouter()

const tab = ref<'works' | 'favorites' | 'following'>('works')
const mine = ref<VideoLite[]>([])
const favorites = ref<FeedVideo[]>([])
const followingUsers = ref<PublicUserProfile[]>([])
const loadingMine = ref(false)
const loadingFavorites = ref(false)
const loadingFollowing = ref(false)
const error = ref('')
const favoritesError = ref('')
const followingError = ref('')
const favoritesCursor = ref(0)
const favoritesHasMore = ref(false)

const me = computed(() => auth.user)

async function loadMine(): Promise<void> {
  if (!me.value) return
  loadingMine.value = true
  error.value = ''
  try {
    const response = await listMyReadyVideos()
    mine.value = response.videos
  } catch (err) {
    error.value = err instanceof Error ? err.message : '作品加载失败'
    mine.value = []
  } finally {
    loadingMine.value = false
  }
}

let favoritesRequest: AbortController | null = null

async function loadFavorites(reset = true): Promise<void> {
  if (!me.value || loadingFavorites.value) return
  favoritesRequest?.abort()
  const controller = new AbortController()
  favoritesRequest = controller
  loadingFavorites.value = true
  favoritesError.value = ''
  try {
    const cursor = reset ? 0 : favoritesCursor.value
    const response = await favoritesFeed(cursor, 12, controller.signal)
    if (controller.signal.aborted) return
    const incoming = response.feed ?? []
    favorites.value = reset ? incoming : dedupeFeedVideos([...favorites.value, ...incoming])
    favoritesCursor.value = response.next_cursor
    favoritesHasMore.value = response.has_more
  } catch (err) {
    if (!controller.signal.aborted) {
      favoritesError.value = err instanceof Error ? err.message : '收藏列表加载失败'
    }
  } finally {
    if (favoritesRequest === controller) {
      favoritesRequest = null
      loadingFavorites.value = false
    }
  }
}

function dedupeFeedVideos(items: FeedVideo[]): FeedVideo[] {
  const seen = new Set<number>()
  return items.filter((video) => {
    if (seen.has(video.id)) return false
    seen.add(video.id)
    return true
  })
}

let followingRequest: AbortController | null = null

async function loadFollowing(): Promise<void> {
  if (!me.value) return

  followingRequest?.abort()
  const controller = new AbortController()
  followingRequest = controller
  loadingFollowing.value = true
  followingError.value = ''
  try {
    const users = await listFollowingUsers(controller.signal)
    if (controller.signal.aborted) return
    followingUsers.value = users
    cacheUserProfiles(users)
    interactions.hydrateFollowing(users.map((user) => user.id))
  } catch {
    if (!controller.signal.aborted) {
      followingError.value = '关注列表暂时无法加载，请重试。'
    }
  } finally {
    if (followingRequest === controller) {
      followingRequest = null
      loadingFollowing.value = false
    }
  }
}

function refreshActiveTab(): void {
  if (tab.value === 'works') void loadMine()
  else if (tab.value === 'favorites') void loadFavorites(true)
  else void loadFollowing()
}

function logout(): void {
  auth.logout()
  toast('已退出登录', 'success')
  void router.push('/')
}

watch(me, (value) => {
  if (value) {
    void loadMine()
    void loadFavorites(true)
    void loadFollowing()
  } else {
    favoritesRequest?.abort()
    followingRequest?.abort()
    favorites.value = []
    followingUsers.value = []
  }
})

onMounted(() => {
  void loadMine()
  void loadFavorites(true)
  void loadFollowing()
})

onBeforeUnmount(() => {
  favoritesRequest?.abort()
  followingRequest?.abort()
})
</script>

<template>
  <div class="page profile-page">
    <div class="page-inner">
      <div v-if="!me" class="profile-loading">
        <LoaderCircle class="spin" :size="24" />
        <span>正在读取当前用户…</span>
      </div>

      <template v-else>
        <section class="profile-hero">
          <div class="profile-hero__bg" />
          <div class="profile-hero__main">
            <Avatar :user-id="me.id" :username="me.username" :size="92" ring />

            <div class="profile-hero__text">
              <span class="page-eyebrow">CREATOR PROFILE</span>
              <h1>{{ me.username }}</h1>
              <div class="profile-hero__meta">
                <CalendarDays :size="13" />
                <span>{{ formatDate(me.created_at) }}加入</span>
              </div>
              <div class="profile-hero__pills">
                <span class="pill pill--brand">已登录</span>
                <span class="pill">当前账号</span>
              </div>
            </div>

            <div class="profile-hero__actions">
              <RouterLink to="/upload" class="primary-btn">
                <Upload :size="15" />
                发布作品
              </RouterLink>
              <button type="button" class="ghost-btn" @click="logout">
                <LogOut :size="15" />
                退出登录
              </button>
            </div>
          </div>
        </section>

        <section class="stats-row">
          <div class="stat-card">
            <strong>{{ mine.length }}</strong>
            <span>作品</span>
          </div>
          <div class="stat-card">
            <strong>{{ favorites.length }}{{ favoritesHasMore ? '+' : '' }}</strong>
            <span>收藏</span>
          </div>
          <div class="stat-card">
            <strong>{{ followingUsers.length }}</strong>
            <span>关注</span>
          </div>
        </section>

        <div class="profile-tabs">
          <button
            type="button"
            class="profile-tabs__item"
            :class="{ 'is-active': tab === 'works' }"
            @click="tab = 'works'"
          >
            作品
            <span>{{ mine.length }}</span>
          </button>
          <button
            type="button"
            class="profile-tabs__item"
            :class="{ 'is-active': tab === 'favorites' }"
            @click="tab = 'favorites'; loadFavorites(true)"
          >
            收藏
            <span>{{ favorites.length }}{{ favoritesHasMore ? '+' : '' }}</span>
          </button>
          <button
            type="button"
            class="profile-tabs__item"
            :class="{ 'is-active': tab === 'following' }"
            @click="tab = 'following'"
          >
            关注
            <span>{{ followingUsers.length }}</span>
          </button>
          <button type="button" class="profile-tabs__refresh" @click="refreshActiveTab">
            <LoaderCircle
              v-if="loadingMine || loadingFavorites || loadingFollowing"
              class="spin"
              :size="14"
            />
            <span v-else>刷新</span>
          </button>
        </div>

        <template v-if="tab === 'works'">
          <div v-if="error" class="profile-error">
            <span>{{ error }}</span>
            <button type="button" class="ghost-btn" @click="loadMine">重试</button>
          </div>
          <VideoGrid
            :videos="mine"
            :loading="loadingMine"
            empty-title="还没有公开作品"
            empty-text="上传第一条视频，准备完成后就会出现在这里。"
          />
        </template>

        <template v-else-if="tab === 'favorites'">
          <div v-if="favoritesError" class="profile-error">
            <span>{{ favoritesError }}</span>
            <button type="button" class="ghost-btn" @click="loadFavorites(true)">重试</button>
          </div>
          <VideoGrid
            :videos="favorites"
            :loading="loadingFavorites && favorites.length === 0"
            empty-title="还没有收藏视频"
            empty-text="在视频右侧点击收藏按钮，之后可以从这里快速找到。"
          />
          <div v-if="favoritesHasMore" class="profile-load-more">
            <button
              type="button"
              class="ghost-btn"
              :disabled="loadingFavorites"
              @click="loadFavorites(false)"
            >
              {{ loadingFavorites ? '加载中…' : '加载更多收藏' }}
            </button>
          </div>
        </template>

        <template v-else>
          <div v-if="followingError" class="profile-error">
            <span>{{ followingError }}</span>
            <button type="button" class="ghost-btn" @click="loadFollowing">重试</button>
          </div>
          <div v-if="loadingFollowing && followingUsers.length === 0" class="following-empty">
            <LoaderCircle class="spin" :size="22" />
            <span>正在加载关注列表…</span>
          </div>
          <div v-else-if="followingUsers.length" class="following-grid">
            <RouterLink
              v-for="person in followingUsers"
              :key="person.id"
              :to="`/u/${person.id}`"
              class="following-card"
            >
              <Avatar :user-id="person.id" :username="person.username" :size="46" />
              <span class="following-card__name">{{ person.username }}</span>
              <span class="following-card__hint">查看主页</span>
            </RouterLink>
          </div>
          <div v-else-if="!followingError" class="following-empty">
            <strong>还没有关注的人</strong>
            <span>去发现感兴趣的创作者，他们会出现在这里。</span>
          </div>
        </template>
      </template>
    </div>
  </div>
</template>

<style scoped>
.profile-page {
  padding-bottom: 80px;
}

.profile-loading {
  min-height: 55vh;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  color: rgba(255, 255, 255, 0.45);
  font-size: 12.5px;
}

.profile-hero {
  position: relative;
  overflow: hidden;
  padding: 30px;
  border-radius: 24px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(18, 18, 25, 0.62);
  backdrop-filter: blur(18px);
}

.profile-hero__bg {
  position: absolute;
  inset: 0;
  background:
    radial-gradient(600px 300px at 8% 0%, rgba(254, 44, 85, 0.18), transparent 65%),
    radial-gradient(500px 280px at 90% 100%, rgba(37, 244, 238, 0.12), transparent 60%);
  pointer-events: none;
}

.profile-hero__main {
  position: relative;
  display: flex;
  align-items: center;
  gap: 22px;
}

.profile-hero__text {
  min-width: 0;
  flex: 1;
}

.profile-hero__text h1 {
  margin: 4px 0 0;
  font-size: clamp(27px, 3.4vw, 40px);
  letter-spacing: -0.045em;
  line-height: 1.1;
}

.profile-hero__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 9px;
  color: rgba(255, 255, 255, 0.42);
  font-size: 11.5px;
}

.profile-hero__meta .dot {
  opacity: 0.5;
}

.profile-hero__pills {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 12px;
}

.profile-hero__actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
  max-width: 330px;
}

.profile-hero__actions .primary-btn,
.profile-hero__actions .ghost-btn {
  height: 36px;
  padding: 0 12px;
  font-size: 11.5px;
}

.stats-row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
  gap: 10px;
  margin-top: 14px;
}

.stat-card {
  padding: 15px 16px;
  border-radius: 14px;
  border: 1px solid rgba(255, 255, 255, 0.07);
  background: rgba(255, 255, 255, 0.03);
}

.stat-card strong {
  display: block;
  font-size: 22px;
  font-weight: 750;
  letter-spacing: -0.04em;
}

.stat-card span {
  display: block;
  margin-top: 3px;
  color: rgba(255, 255, 255, 0.4);
  font-size: 10.5px;
}

.stat-card i {
  font-style: normal;
  color: rgba(255, 255, 255, 0.22);
  font-size: 9px;
}

.profile-gap {
  margin-top: 14px;
}

.profile-gap code {
  padding: 1px 4px;
  border-radius: 4px;
  background: rgba(255, 255, 255, 0.08);
  color: #b8fffd;
  font-size: 11px;
}

.profile-tabs {
  display: flex;
  align-items: center;
  gap: 4px;
  margin: 26px 0 16px;
  padding-bottom: 10px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
}

.profile-tabs__item {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 7px;
  height: 36px;
  padding: 0 14px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: rgba(255, 255, 255, 0.46);
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.profile-tabs__item span {
  padding: 1px 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.06);
  color: rgba(255, 255, 255, 0.4);
  font-size: 10px;
}

.profile-tabs__item:hover {
  color: #fff;
  background: rgba(255, 255, 255, 0.05);
}

.profile-tabs__item.is-active {
  color: #fff;
  background: rgba(255, 255, 255, 0.07);
}

.profile-tabs__item.is-active::after {
  content: '';
  position: absolute;
  left: 14px;
  right: 14px;
  bottom: -11px;
  height: 2px;
  border-radius: 999px;
  background: linear-gradient(90deg, #25f4ee, #fe2c55);
}

.profile-tabs__refresh {
  margin-left: auto;
  height: 30px;
  padding: 0 10px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  border-radius: 8px;
  background: transparent;
  color: rgba(255, 255, 255, 0.45);
  font: inherit;
  font-size: 10.5px;
  cursor: pointer;
}

.profile-tabs__refresh:hover {
  color: #fff;
  background: rgba(255, 255, 255, 0.06);
}

.profile-load-more {
  display: flex;
  justify-content: center;
  padding: 18px 0 4px;
}

.profile-error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid rgba(254, 44, 85, 0.24);
  background: rgba(254, 44, 85, 0.08);
  color: #ffb3c0;
  font-size: 11.5px;
}

.profile-error .ghost-btn {
  height: 28px;
  padding: 0 10px;
  font-size: 10.5px;
}

.following-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
  gap: 12px;
}

.following-card {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
  padding: 14px;
  border: 1px solid rgba(255, 255, 255, 0.07);
  border-radius: 14px;
  background: rgba(255, 255, 255, 0.03);
  color: inherit;
  text-decoration: none;
  transition: border-color 180ms ease, background 180ms ease, transform 180ms ease;
}

.following-card:hover {
  transform: translateY(-2px);
  border-color: rgba(37, 244, 238, 0.24);
  background: rgba(255, 255, 255, 0.055);
}

.following-card__name {
  overflow: hidden;
  flex: 1;
  color: rgba(255, 255, 255, 0.86);
  font-size: 12.5px;
  font-weight: 650;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.following-card__hint {
  flex: 0 0 auto;
  color: rgba(255, 255, 255, 0.34);
  font-size: 10px;
}

.following-empty {
  min-height: 240px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: rgba(255, 255, 255, 0.4);
  text-align: center;
}

.following-empty strong {
  color: rgba(255, 255, 255, 0.78);
  font-size: 14px;
}

.following-empty span {
  font-size: 12px;
}

@media (max-width: 980px) {
  .profile-hero__main {
    flex-wrap: wrap;
  }
  .profile-hero__actions {
    width: 100%;
    max-width: none;
    justify-content: flex-start;
  }
}

@media (max-width: 720px) {
  .profile-hero {
    padding: 22px 18px;
  }
  .stats-row {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
  .profile-hero__actions .ghost-btn,
  .profile-hero__actions .primary-btn {
    flex: 1;
  }
}
</style>
