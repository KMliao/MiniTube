import { API_BASE } from '@/api/client'

export function playUrl(videoId: number): string {
  return `${API_BASE}/videos/${videoId}/play`
}

export function coverUrl(videoId: number): string {
  return `${API_BASE}/videos/${videoId}/cover`
}

const STORAGE_PROXY = import.meta.env.VITE_STORAGE_PROXY !== 'false'

/**
 * 把后端签发的绝对 S3 URL 改写成同源 /s3/...，交给 Vite dev proxy 转发。
 * 生产环境如果对象存储已配置 CORS，把 VITE_STORAGE_PROXY 设为 false 即可。
 */
export function proxiedStorageUrl(raw: string): string {
  if (!STORAGE_PROXY) return raw
  try {
    const url = new URL(raw, window.location.origin)
    return `/s3${url.pathname}${url.search}`
  } catch {
    return raw
  }
}
