<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, CalendarDays, Check, LoaderCircle, Plus, Share2 } from '@lucide/vue'
import Avatar from '@/components/Avatar.vue'
import VideoGrid from '@/components/VideoGrid.vue'
import { listVideosByUser } from '@/api/videos'
import { ApiError } from '@/api/client'
import type { VideoLite } from '@/api/types'
import { formatDate } from '@/lib/format'
import { fetchUserProfile, profileCacheOf, userViewOf } from '@/lib/userProfile'
import { useAuthStore } from '@/stores/auth'
import { useInteractionStore } from '@/stores/interactions'
import { useUiStore } from '@/stores/ui'
import { toast } from '@/composables/useToast'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const interactions = useInteractionStore()
const ui = useUiStore()

const videos = ref<VideoLite[]>([])
const loading = ref(false)
const error = ref('')
const profileLoading = ref(false)
const profileError = ref('')

const userId = computed(() => Number(route.params.id))
const isSelf = computed(() => auth.user?.id === userId.value)
const profile = computed(() => {
  const own = isSelf.value ? auth.user?.username : undefined
  return userViewOf(userId.value, own)
})
const profileUser = computed(() => profileCacheOf(userId.value))
const following = computed(() => interactions.isFollowing(userId.value))
const followPending = computed(() => interactions.isFollowPending(userId.value))

function validUserId(): boolean {
  return Number.isFinite(userId.value) && userId.value > 0
}

async function loadProfile(): Promise<void> {
  if (!validUserId()) {
    profileError.value = '无法找到该用户'
    return
  }
  if (profileCacheOf(userId.value)) {
    profileError.value = ''
    return
  }

  profileLoading.value = true
  profileError.value = ''
  try {
    await fetchUserProfile(userId.value)
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      profileError.value = '未找到该用户'
    } else {
      profileError.value = err instanceof Error ? err.message : '用户资料加载失败'
    }
  } finally {
    profileLoading.value = false
  }
}

async function loadVideos(): Promise<void> {
  if (!validUserId()) {
    error.value = '无法找到该用户'
    return
  }
  loading.value = true
  error.value = ''
  videos.value = []
  try {
    videos.value = await listVideosByUser(userId.value, 5)
  } catch (err) {
    error.value = err instanceof Error ? err.message : '作品加载失败'
  } finally {
    loading.value = false
  }
}

async function toggleFollow(): Promise<void> {
  if (isSelf.value) return
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后就可以关注 TA 了')
    return
  }
  try {
    const next = await interactions.toggleFollow(userId.value)
    toast(next ? `已关注 ${profile.value.username}` : '已取消关注', 'success')
  } catch (err) {
    if (interactions.isAuthError(err)) {
      ui.requireLogin('登录状态已失效，请重新登录')
      return
    }
    toast(err instanceof Error ? err.message : '操作失败', 'error')
  }
}

async function share(): Promise<void> {
  const url = `${window.location.origin}/u/${userId.value}`
  try {
    await navigator.clipboard.writeText(url)
    toast('主页链接已复制', 'success')
  } catch {
    toast(url, 'info', 6000)
  }
}

function back(): void {
  if (window.history.length > 1) router.back()
  else void router.push('/')
}

watch(
  userId,
  () => {
    if (isSelf.value && auth.user) {
      void router.replace('/me')
      return
    }
    void loadProfile()
    void loadVideos()
  },
  { immediate: true },
)

onMounted(() => {
  if (isSelf.value && auth.user) {
    void router.replace('/me')
  }
})
</script>

<template>
  <div class="page user-page">
    <div class="page-inner">
      <button type="button" class="user-back" @click="back">
        <ArrowLeft :size="15" />
        返回
      </button>

      <section class="user-hero">
        <div class="user-hero__bg" />
        <Avatar :user-id="userId" :username="profile.username" :size="92" ring />

        <div class="user-hero__text">
          <span class="page-eyebrow">PUBLIC PROFILE</span>
          <h1>{{ profile.username }}</h1>
          <div class="user-hero__meta">
            <template v-if="profileUser">
              <CalendarDays :size="13" />
              <span>{{ formatDate(profileUser.created_at) }}加入</span>
            </template>
            <span v-else-if="profileLoading" class="user-hero__loading">
              <LoaderCircle class="spin" :size="12" />
              资料加载中
            </span>
          </div>
        </div>

        <div class="user-hero__actions">
          <button
            v-if="!isSelf"
            type="button"
            class="follow-btn"
            :class="{ 'is-following': following }"
            :disabled="followPending"
            @click="toggleFollow"
          >
            <Check v-if="following" :size="15" :stroke-width="2.8" />
            <Plus v-else :size="16" :stroke-width="2.8" />
            {{ following ? '已关注' : '关注' }}
          </button>
          <button type="button" class="ghost-btn" @click="share">
            <Share2 :size="15" />
            分享主页
          </button>
        </div>
      </section>

      <div v-if="profileError" class="user-error user-gap">
        <span>{{ profileError }}</span>
        <button type="button" class="ghost-btn" @click="loadProfile">重试</button>
      </div>

      <div class="user-section-head">
        <h2>TA 的作品</h2>
        <span>公开作品</span>
      </div>

      <div v-if="error" class="user-error">
        <span>{{ error }}</span>
        <button type="button" class="ghost-btn" @click="loadVideos">重试</button>
      </div>

      <VideoGrid
        :videos="videos"
        :loading="loading"
        empty-title="还没有公开作品"
        empty-text="TA 还没有公开作品。"
      />
    </div>
  </div>
</template>

<style scoped>
.user-page {
  padding-bottom: 80px;
}

.user-back {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 32px;
  margin-bottom: 14px;
  padding: 0 11px;
  border: 1px solid rgba(255, 255, 255, 0.09);
  border-radius: 8px;
  background: rgba(255, 255, 255, 0.035);
  color: rgba(255, 255, 255, 0.55);
  font: inherit;
  font-size: 11.5px;
  cursor: pointer;
}

.user-back:hover {
  color: #fff;
  background: rgba(255, 255, 255, 0.07);
}

.user-hero {
  position: relative;
  overflow: hidden;
  display: flex;
  align-items: center;
  gap: 22px;
  padding: 30px;
  border-radius: 24px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(18, 18, 25, 0.62);
  backdrop-filter: blur(18px);
}

.user-hero__bg {
  position: absolute;
  inset: 0;
  background:
    radial-gradient(620px 300px at 10% 0%, rgba(254, 44, 85, 0.18), transparent 65%),
    radial-gradient(500px 280px at 92% 100%, rgba(37, 244, 238, 0.12), transparent 60%);
  pointer-events: none;
}

.user-hero > * {
  position: relative;
}

.user-hero__text {
  flex: 1;
  min-width: 0;
}

.user-hero__text h1 {
  margin: 4px 0 0;
  font-size: clamp(27px, 3.4vw, 40px);
  letter-spacing: -0.045em;
  line-height: 1.1;
}

.user-hero__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 9px;
  color: rgba(255, 255, 255, 0.42);
  font-size: 11.5px;
}

.user-hero__meta .dot {
  opacity: 0.5;
}

.user-hero__loading {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.user-hero__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.follow-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 36px;
  padding: 0 14px;
  border: 1px solid transparent;
  border-radius: 9px;
  background: linear-gradient(135deg, #fe2c55, #ff5d7d);
  color: #fff;
  font: inherit;
  font-size: 12px;
  font-weight: 650;
  cursor: pointer;
  box-shadow: 0 8px 24px rgba(254, 44, 85, 0.24);
}

.follow-btn.is-following {
  border-color: rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.06);
  color: rgba(255, 255, 255, 0.62);
  box-shadow: none;
}

.user-hero__actions .ghost-btn {
  height: 36px;
  font-size: 11.5px;
}

.user-gap {
  margin-top: 14px;
}

.user-gap code {
  padding: 1px 4px;
  border-radius: 4px;
  background: rgba(255, 255, 255, 0.08);
  color: #b8fffd;
  font-size: 11px;
}

.user-section-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin: 28px 0 14px;
  padding-bottom: 10px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
}

.user-section-head h2 {
  margin: 0;
  font-size: 17px;
  letter-spacing: -0.02em;
}

.user-section-head span {
  color: rgba(255, 255, 255, 0.28);
  font-size: 10px;
}

.user-error {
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

.user-error .ghost-btn {
  height: 28px;
  padding: 0 10px;
  font-size: 10.5px;
}

.spin {
  animation: spin 900ms linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 860px) {
  .user-hero {
    flex-wrap: wrap;
  }
  .user-hero__actions {
    width: 100%;
  }
}

@media (max-width: 560px) {
  .user-hero {
    padding: 22px 18px;
  }
}
</style>
