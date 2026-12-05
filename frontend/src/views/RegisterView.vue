<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertCircle,
  CheckCircle2,
  Eye,
  EyeOff,
  LoaderCircle,
  LockKeyhole,
  UserRound,
} from '@lucide/vue'
import AuthShell from '@/components/AuthShell.vue'
import { useAuthStore } from '@/stores/auth'
import { toast } from '@/composables/useToast'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()

const username = ref('')
const password = ref('')
const confirm = ref('')
const showPassword = ref(false)
const error = ref('')
const submitting = ref(false)

const USERNAME_RE = /^[a-zA-Z0-9]{3,32}$/

function safeRedirect(): string {
  const raw = route.query.redirect
  if (typeof raw === 'string' && raw.startsWith('/') && !raw.startsWith('//')) return raw
  return '/'
}

async function submit(): Promise<void> {
  error.value = ''
  const name = username.value.trim()

  if (!USERNAME_RE.test(name)) {
    error.value = '用户名需为 3-32 位字母或数字'
    return
  }
  if (password.value.length < 8 || password.value.length > 72) {
    error.value = '密码长度需为 8-72 位'
    return
  }
  if (password.value !== confirm.value) {
    error.value = '两次输入的密码不一致'
    return
  }

  submitting.value = true
  try {
    await auth.registerAndLogin(name, password.value)
    toast(`注册成功，欢迎 ${auth.user?.username ?? name}`, 'success')
    await router.replace(safeRedirect())
  } catch (err) {
    error.value = err instanceof Error ? err.message : '注册失败，请稍后再试'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AuthShell>
    <div class="auth-card">
      <span class="auth-card__eyebrow">CREATE ACCOUNT</span>
      <h1>加入 MiniTube</h1>
      <p class="auth-card__sub">创建账号后即可发布作品、点赞评论，并体验个性化推荐流。</p>

      <form class="auth-form" @submit.prevent="submit">
        <label class="auth-field">
          <span class="auth-field__label">
            用户名
            <small>3-32 位字母或数字</small>
          </span>
          <span class="auth-input">
            <UserRound :size="16" />
            <input
              v-model="username"
              type="text"
              autocomplete="username"
              maxlength="32"
              placeholder="例如 demo01"
            />
          </span>
        </label>

        <label class="auth-field">
          <span class="auth-field__label">
            密码
            <small>8-72 位</small>
          </span>
          <span class="auth-input">
            <LockKeyhole :size="16" />
            <input
              v-model="password"
              :type="showPassword ? 'text' : 'password'"
              autocomplete="new-password"
              maxlength="72"
              placeholder="至少 8 位"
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

        <label class="auth-field">
          <span class="auth-field__label">确认密码</span>
          <span class="auth-input">
            <CheckCircle2 :size="16" />
            <input
              v-model="confirm"
              :type="showPassword ? 'text' : 'password'"
              autocomplete="new-password"
              maxlength="72"
              placeholder="再输入一次密码"
            />
          </span>
        </label>

        <div v-if="error" class="auth-error">
          <AlertCircle :size="14" />
          <span>{{ error }}</span>
        </div>

        <button type="submit" class="auth-submit" :disabled="submitting">
          <LoaderCircle v-if="submitting" class="spin" :size="16" />
          <span>{{ submitting ? '创建中…' : '注册并登录' }}</span>
        </button>
      </form>

      <p class="auth-switch">
        已经有账号？
        <RouterLink :to="{ name: 'login', query: { redirect: route.query.redirect } }">
          直接登录
        </RouterLink>
      </p>

    </div>
  </AuthShell>
</template>
