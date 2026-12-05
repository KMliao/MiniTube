import { getStoredToken } from '@/lib/authStorage'

export const API_BASE = (import.meta.env.VITE_API_BASE || '/api/v1').replace(/\/$/, '')

export class ApiError extends Error {
  readonly status: number
  readonly code: number | null
  readonly retryAfter: number | null

  constructor(status: number, message: string, code: number | null = null, retryAfter: number | null = null) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.retryAfter = retryAfter
  }
}

interface ApiOptions {
  method?: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'
  body?: unknown
  /** 是否附带 Authorization。登录/注册接口必须传 false。 */
  auth?: boolean
  signal?: AbortSignal
  timeout?: number
  headers?: Record<string, string>
}

interface ErrorBody {
  code?: number
  message?: string
}

function dispatchAuthExpired(): void {
  window.dispatchEvent(new CustomEvent('minitube:auth-expired'))
}

/**
 * 统一请求入口：
 * - 自动带 Bearer token
 * - 统一解析 { code, message } 错误体
 * - 401 时通知全局登录失效
 * - 支持超时
 */
export async function api<T>(path: string, options: ApiOptions = {}): Promise<T> {
  const method = options.method ?? 'GET'
  const controller = new AbortController()
  const timeout = options.timeout ?? 15_000
  const timer = window.setTimeout(() => controller.abort(), timeout)

  const onExternalAbort = () => controller.abort()
  options.signal?.addEventListener('abort', onExternalAbort, { once: true })

  const headers: Record<string, string> = {
    Accept: 'application/json',
    ...options.headers,
  }
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }

  const token = getStoredToken()
  if (options.auth !== false && token) {
    headers.Authorization = `Bearer ${token}`
  }

  let response: Response
  try {
    response = await fetch(`${API_BASE}${path}`, {
      method,
      headers,
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: controller.signal,
    })
  } catch (error) {
    if (controller.signal.aborted) {
      throw new ApiError(0, options.signal?.aborted ? '操作已取消' : '连接超时，请稍后重试')
    }
    throw new ApiError(0, '网络连接失败，请检查网络后重试')
  } finally {
    window.clearTimeout(timer)
    options.signal?.removeEventListener('abort', onExternalAbort)
  }

  if (response.status === 401 && options.auth !== false) {
    dispatchAuthExpired()
  }

  if (!response.ok) {
    let body: ErrorBody | null = null
    try {
      body = (await response.json()) as ErrorBody
    } catch {
      // 非 JSON 错误体（例如 Gin 默认 404 页面）
    }
    const retryAfterRaw = response.headers.get('Retry-After')
    const retryAfter = retryAfterRaw && Number.isFinite(Number(retryAfterRaw)) ? Number(retryAfterRaw) : null
    const message =
      response.status === 429
        ? `操作太频繁，请 ${retryAfter ?? 60} 秒后再试`
        : response.status >= 500
          ? '服务暂时不可用，请稍后重试'
          : body?.message ||
            (response.status === 404
              ? '没有找到相关内容'
              : '暂时无法完成此操作，请重试')
    throw new ApiError(response.status, message, body?.code ?? null, retryAfter)
  }

  if (response.status === 204) {
    return undefined as T
  }

  const text = await response.text()
  if (!text) return undefined as T
  return JSON.parse(text) as T
}
