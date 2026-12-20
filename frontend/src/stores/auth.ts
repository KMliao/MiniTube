import { ApiError } from '@/api/client'
import { ref } from 'vue'
import { defineStore } from 'pinia'
import { register as apiRegister, login as apiLogin, getMe } from '@/api/auth'
import type { User } from '@/api/types'
import { clearAuth, readAuth, writeAuth } from '@/lib/authStorage'

export const useAuthStore = defineStore('auth', () => {
  const stored = readAuth()
  const token = ref(stored?.token ?? '')
  const user = ref<User | null>(stored?.user ?? null)
  const loading = ref(false)
  const bootstrapped = ref(false)
  const autoLoginSuppressed = ref(false)
  let bootstrapPromise: Promise<void> | null = null

  const isAuthenticated = () => Boolean(token.value)

  function setSession(nextToken: string, nextUser: User): void {
    token.value = nextToken
    user.value = nextUser
    writeAuth({ token: nextToken, user: nextUser })
  }

  async function login(username: string, password: string): Promise<void> {
    loading.value = true
    try {
      const result = await apiLogin(username, password)
      setSession(result.token, result.user)
    } finally {
      loading.value = false
    }
  }

  async function registerAndLogin(username: string, password: string): Promise<void> {
    loading.value = true
    try {
      await apiRegister(username, password)
      const result = await apiLogin(username, password)
      setSession(result.token, result.user)
    } finally {
      loading.value = false
    }
  }

  async function fetchMe(): Promise<void> {
    if (!token.value) {
      bootstrapped.value = true
      return
    }
    try {
      const me = await getMe()
      user.value = me
      writeAuth({ token: token.value, user: me })
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) {
        token.value = ''
        user.value = null
        clearAuth()
      }
      // 401 会由全局事件处理；网络错误时保留本地 token，避免误登出。
    } finally {
      bootstrapped.value = true
    }
  }

  // 演示环境自动登录：只有显式配置 VITE_DEMO_AUTO_LOGIN=true 才生效。
  // 路由守卫会等待它完成，避免直接打开 /me 时先被重定向到登录页。
  async function bootstrap(): Promise<void> {
    if (bootstrapped.value) return
    if (bootstrapPromise) return bootstrapPromise

    bootstrapPromise = (async () => {
      try {
        if (token.value) {
          await fetchMe()
        }
        if (!token.value && !autoLoginSuppressed.value && import.meta.env.VITE_DEMO_AUTO_LOGIN === 'true') {
          try {
            await login(
              import.meta.env.VITE_DEMO_USERNAME || 'demo',
              import.meta.env.VITE_DEMO_PASSWORD || 'Demo123456',
            )
          } catch {
            // 演示账号不可用时保持未登录，页面仍可展示登录入口。
          }
        }
      } finally {
        bootstrapped.value = true
        bootstrapPromise = null
      }
    })()
    return bootstrapPromise
  }

  function logout(): void {
    token.value = ''
    user.value = null
    autoLoginSuppressed.value = true
    bootstrapped.value = true
    clearAuth()
  }

  return {
    token,
    user,
    loading,
    bootstrapped,
    isAuthenticated,
    login,
    registerAndLogin,
    fetchMe,
    bootstrap,
    logout,
  }
})
