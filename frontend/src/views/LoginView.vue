<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { AlertCircle, Eye, EyeOff, LoaderCircle, LockKeyhole, Sparkles, UserRound } from '@lucide/vue'
import AuthShell from '@/components/AuthShell.vue'
import { useAuthStore } from '@/stores/auth'
import { toast } from '@/composables/useToast'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()

const username = ref('')
const password = ref('')
const showPassword = ref(false)
const error = ref('')
const submitting = ref(false)

const hint = computed(() => (typeof route.query.hint === 'string' ? route.query.hint : ''))

function safeRedirect(): string {
  const raw = route.query.redirect
  if (typeof raw === 'string' && raw.startsWith('/') && !raw.startsWith('//')) return raw
  return '/'
}

async function submit(): Promise<void> {
  error.value = ''
  if (!username.value.trim()) {
    error.value = '请输入用户名'
    return
  }
  if (!password.value) {
    error.value = '请输入密码'
    return
  }

  submitting.value = true
  try {
    await auth.login(username.value.trim(), password.value)
    toast(`欢迎回来，${auth.user?.username ?? username.value}`, 'success')
    await router.replace(safeRedirect())
  } catch (err) {
    error.value = err instanceof Error ? err.message : '登录失败，请稍后再试'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AuthShell>
    <div class="auth-card">
      <span class="auth-card__eyebrow">MEMBER ACCESS</span>
      <h1>欢迎回来</h1>
      <p class="auth-card__sub">登录后解锁推荐流、关注流、点赞、评论和视频发布。</p>

      <div v-if="hint" class="auth-hint" style="margin-top: 16px">
        <Sparkles :size="14" />
        <span>{{ hint }}</span>
      </div>

      <form class="auth-form" @submit.prevent="submit">
        <label class="auth-field">
          <span class="auth-field__label">用户名</span>
          <span class="auth-input">
            <UserRound :size="16" />
            <input
              v-model="username"
              type="text"
              autocomplete="username"
              maxlength="32"
              placeholder="输入用户名"
            />
          </span>
        </label>

        <label class="auth-field">
          <span class="auth-field__label">密码</span>
          <span class="auth-input">
            <LockKeyhole :size="16" />
            <input
              v-model="password"
              :type="showPassword ? 'text' : 'password'"
              autocomplete="current-password"
              maxlength="72"
              placeholder="输入密码"
            />
            <button
              type="button"
              class="auth-eye"
              :aria-label="showPassword ? '隐藏密码' : '显示密码'"
              @click="showPassword = !showPassword"
            >
              <EyeOff v-if="showPassword" :size="16" />
              <Eye v-else :size="16" />
            </button>
          </span>
        </label>

        <div v-if="error" class="auth-error">
          <AlertCircle :size="14" />
          <span>{{ error }}</span>
        </div>

        <button type="submit" class="auth-submit" :disabled="submitting">
          <LoaderCircle v-if="submitting" class="spin" :size="16" />
          <span>{{ submitting ? '登录中…' : '登录' }}</span>
        </button>
      </form>

      <p class="auth-switch">
        还没有账号？
        <RouterLink :to="{ name: 'register', query: { redirect: route.query.redirect } }">
          立即注册
        </RouterLink>
      </p>

    </div>
  </AuthShell>
</template>
