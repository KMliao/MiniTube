<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { LoaderCircle, MessageCircle, Send, LogIn } from '@lucide/vue'
import Avatar from '@/components/Avatar.vue'
import { addComment, listComments } from '@/api/interactions'
import { ApiError } from '@/api/client'
import type { Comment } from '@/api/types'
import { formatRelativeTime } from '@/lib/format'
import { userViewOf } from '@/lib/userProfile'
import { useAuthStore } from '@/stores/auth'
import { useInteractionStore } from '@/stores/interactions'
import { useUiStore } from '@/stores/ui'
import { toast } from '@/composables/useToast'

const props = defineProps<{ videoId: number }>()

const auth = useAuthStore()
const interactions = useInteractionStore()
const ui = useUiStore()

const comments = ref<Comment[]>([])
const cursor = ref(0)
const hasMore = ref(false)
const loading = ref(false)
const loadingMore = ref(false)
const error = ref('')
const content = ref('')
const sending = ref(false)

const remaining = computed(() => 200 - content.value.length)
const canSend = computed(() => content.value.trim().length > 0 && !sending.value)

function authorName(comment: Comment): string | undefined {
  return auth.user?.id === comment.user_id ? auth.user.username : undefined
}

function authorOf(comment: Comment) {
  return userViewOf(comment.user_id, authorName(comment))
}

async function load(reset = false): Promise<void> {
  if (reset) {
    if (loading.value) return
    loading.value = true
    error.value = ''
    cursor.value = 0
    hasMore.value = false
  } else {
    if (loadingMore.value || !hasMore.value) return
    loadingMore.value = true
  }

  try {
    const page = await listComments(props.videoId, reset ? 0 : cursor.value, 20)
    const next = reset ? page.comments : [...comments.value, ...page.comments]
    const seen = new Set<number>()
    comments.value = next.filter((item) => {
      if (seen.has(item.id)) return false
      seen.add(item.id)
      return true
    })
    cursor.value = page.next_cursor
    hasMore.value = page.has_more
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      error.value = '视频不存在或已下架'
    } else {
      error.value = err instanceof Error ? err.message : '评论加载失败'
    }
    if (reset) comments.value = []
  } finally {
    loading.value = false
    loadingMore.value = false
  }
}

async function submit(): Promise<void> {
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后就可以发表评论了')
    return
  }
  const text = content.value.trim()
  if (!text) {
    toast('评论内容不能为空', 'info')
    return
  }
  if (text.length > 200) {
    toast('评论最多 200 个字符', 'info')
    return
  }
  sending.value = true
  try {
    const comment = await addComment(props.videoId, text)
    comments.value = [comment, ...comments.value]
    interactions.noteCommentAdded(props.videoId)
    content.value = ''
    toast('评论已发布', 'success')
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      ui.requireLogin('登录状态已失效，请重新登录')
    } else {
      toast(err instanceof Error ? err.message : '评论失败，请稍后再试', 'error')
    }
  } finally {
    sending.value = false
  }
}

function askLogin(): void {
  ui.requireLogin('登录后就可以发表评论了')
  ui.closeComments()
}

watch(
  () => props.videoId,
  () => {
    comments.value = []
    hasMore.value = false
    cursor.value = 0
    error.value = ''
    void load(true)
  },
  { immediate: true },
)
</script>

<template>
  <div class="comment-panel">
    <div class="comment-panel__body">
      <div v-if="loading" class="comment-state">
        <LoaderCircle class="spin" :size="22" />
        <span>正在加载评论…</span>
      </div>

      <div v-else-if="error" class="comment-state">
        <span>{{ error }}</span>
        <button type="button" class="ghost-btn" @click="load(true)">重试</button>
      </div>

      <div v-else-if="comments.length === 0" class="comment-state">
        <MessageCircle :size="30" :stroke-width="1.5" />
        <strong>还没有评论</strong>
        <span>来抢第一个沙发吧</span>
      </div>

      <ul v-else class="comment-list">
        <li v-for="comment in comments" :key="comment.id" class="comment-item">
          <RouterLink :to="`/u/${comment.user_id}`" class="comment-item__avatar">
            <Avatar :user-id="comment.user_id" :username="authorName(comment)" :size="34" />
          </RouterLink>
          <div class="comment-item__main">
            <div class="comment-item__head">
              <RouterLink :to="`/u/${comment.user_id}`" class="comment-item__name">
                {{ authorOf(comment).username }}
              </RouterLink>
              <time>{{ formatRelativeTime(comment.created_at) }}</time>
            </div>
            <p class="comment-item__content">{{ comment.content }}</p>
          </div>
        </li>
      </ul>

      <button
        v-if="hasMore && !loading"
        type="button"
        class="load-more"
        :disabled="loadingMore"
        @click="load(false)"
      >
        <LoaderCircle v-if="loadingMore" class="spin" :size="15" />
        <span>{{ loadingMore ? '加载中…' : '查看更多评论' }}</span>
      </button>

      <p v-if="!loading && comments.length > 0 && !hasMore" class="comment-end">— 已经到底了 —</p>
    </div>

    <div class="comment-composer">
      <template v-if="auth.isAuthenticated()">
        <div class="composer-box">
          <textarea
            v-model="content"
            rows="1"
            maxlength="200"
            placeholder="说点什么…"
            aria-label="评论内容"
            @keydown.enter.exact.prevent="submit"
          />
          <button type="button" class="send-btn" :disabled="!canSend" aria-label="发送评论" @click="submit">
            <LoaderCircle v-if="sending" class="spin" :size="17" />
            <Send v-else :size="17" />
          </button>
        </div>
        <div class="composer-meta">
          <span>Enter 发送</span>
          <span :class="{ 'is-low': remaining < 20 }">{{ remaining }}</span>
        </div>
      </template>

      <button v-else type="button" class="login-cta" @click="askLogin">
        <LogIn :size="16" />
        登录后参与评论
      </button>
    </div>
  </div>
</template>

<style scoped>
.comment-panel {
  display: flex;
  flex-direction: column;
  min-height: 0;
  height: 100%;
}

.comment-panel__body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 6px 18px 22px;
  scrollbar-width: thin;
  scrollbar-color: rgba(255, 255, 255, 0.16) transparent;
}

.comment-panel__body::-webkit-scrollbar {
  width: 5px;
}
.comment-panel__body::-webkit-scrollbar-thumb {
  background: rgba(255, 255, 255, 0.14);
  border-radius: 999px;
}

.comment-state {
  min-height: 240px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 9px;
  color: rgba(255, 255, 255, 0.48);
  font-size: 13px;
  text-align: center;
}

.comment-state strong {
  color: rgba(255, 255, 255, 0.82);
  font-size: 14px;
}

.comment-list {
  list-style: none;
  margin: 0;
  padding: 4px 0 0;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.comment-item {
  display: flex;
  gap: 11px;
}

.comment-item__avatar {
  flex: 0 0 auto;
  text-decoration: none;
}

.comment-item__main {
  min-width: 0;
  flex: 1;
}

.comment-item__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.comment-item__name {
  color: rgba(255, 255, 255, 0.72);
  font-size: 12.5px;
  font-weight: 650;
  text-decoration: none;
}

.comment-item__name:hover {
  color: #b8fffd;
}

.comment-item__head time {
  color: rgba(255, 255, 255, 0.34);
  font-size: 11px;
  flex: 0 0 auto;
}

.comment-item__content {
  margin: 5px 0 0;
  color: rgba(255, 255, 255, 0.88);
  font-size: 13.5px;
  line-height: 1.65;
  word-break: break-word;
  white-space: pre-wrap;
}

.load-more {
  width: 100%;
  margin-top: 18px;
  padding: 10px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.04);
  color: rgba(255, 255, 255, 0.66);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.load-more:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #fff;
}

.comment-end {
  margin: 20px 0 0;
  text-align: center;
  color: rgba(255, 255, 255, 0.26);
  font-size: 11px;
  letter-spacing: 0.12em;
}

.ghost-btn {
  margin-top: 6px;
  padding: 7px 14px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  border-radius: 8px;
  background: transparent;
  color: #fff;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}

.comment-composer {
  flex: 0 0 auto;
  padding: 12px 16px 16px;
  border-top: 1px solid rgba(255, 255, 255, 0.07);
  background: rgba(10, 10, 15, 0.6);
}

.composer-box {
  display: flex;
  align-items: flex-end;
  gap: 8px;
  padding: 8px 8px 8px 12px;
  border-radius: 13px;
  background: rgba(255, 255, 255, 0.055);
  border: 1px solid rgba(255, 255, 255, 0.09);
}

.composer-box:focus-within {
  border-color: rgba(37, 244, 238, 0.32);
  box-shadow: 0 0 0 3px rgba(37, 244, 238, 0.06);
}

.composer-box textarea {
  flex: 1;
  min-height: 20px;
  max-height: 96px;
  resize: none;
  border: 0;
  outline: 0;
  background: transparent;
  color: #fff;
  font: inherit;
  font-size: 13px;
  line-height: 1.55;
}

.composer-box textarea::placeholder {
  color: rgba(255, 255, 255, 0.34);
}

.send-btn {
  flex: 0 0 auto;
  width: 32px;
  height: 32px;
  display: grid;
  place-items: center;
  border: 0;
  border-radius: 9px;
  background: linear-gradient(135deg, #fe2c55, #ff5d7d);
  color: #fff;
  cursor: pointer;
  transition: opacity 160ms ease;
}

.send-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.composer-meta {
  display: flex;
  justify-content: space-between;
  padding: 6px 4px 0;
  color: rgba(255, 255, 255, 0.3);
  font-size: 10px;
}

.composer-meta .is-low {
  color: #ff8a9e;
}

.login-cta {
  width: 100%;
  height: 42px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  border: 1px solid rgba(254, 44, 85, 0.28);
  border-radius: 12px;
  background: rgba(254, 44, 85, 0.1);
  color: #ffb3c0;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}

.login-cta:hover {
  background: rgba(254, 44, 85, 0.16);
}

.spin {
  animation: spin 900ms linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
