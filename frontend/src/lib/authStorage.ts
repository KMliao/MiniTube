import type { User } from '@/api/types'

const AUTH_KEY = 'minitube.auth.v1'

export interface StoredAuth {
  token: string
  user: User | null
}

export function readAuth(): StoredAuth | null {
  try {
    const raw = localStorage.getItem(AUTH_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as StoredAuth
    if (!parsed || typeof parsed.token !== 'string') return null
    return parsed
  } catch {
    return null
  }
}

export function writeAuth(auth: StoredAuth): void {
  localStorage.setItem(AUTH_KEY, JSON.stringify(auth))
}

export function clearAuth(): void {
  localStorage.removeItem(AUTH_KEY)
}

export function getStoredToken(): string | null {
  return readAuth()?.token ?? null
}
