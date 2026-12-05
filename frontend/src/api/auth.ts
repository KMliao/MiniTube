import { api } from '@/api/client'
import type { AuthResponse, User } from '@/api/types'

export function register(username: string, password: string): Promise<User> {
  return api<User>('/users/register', {
    method: 'POST',
    auth: false,
    body: { username, password },
  })
}

export function login(username: string, password: string): Promise<AuthResponse> {
  return api<AuthResponse>('/users/login', {
    method: 'POST',
    auth: false,
    body: { username, password },
  })
}

export function getMe(signal?: AbortSignal): Promise<User> {
  return api<User>('/users/getme', { signal })
}
