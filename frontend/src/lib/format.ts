export function formatCount(value: number | null | undefined): string {
  if (value === null || value === undefined || Number.isNaN(value)) return ''
  if (value < 1000) return String(value)
  return new Intl.NumberFormat('zh-CN', {
    notation: 'compact',
    maximumFractionDigits: 1,
  }).format(value)
}

export function formatRelativeTime(input: string): string {
  if (!input) return ''
  const date = new Date(input)
  if (Number.isNaN(date.getTime())) return ''
  const seconds = Math.floor((Date.now() - date.getTime()) / 1000)
  if (seconds < 30) return '刚刚'
  if (seconds < 60) return `${seconds} 秒前`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes} 分钟前`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours} 小时前`
  const days = Math.floor(hours / 24)
  if (days < 30) return `${days} 天前`
  return date.toLocaleDateString('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' })
}

export function formatDate(input: string): string {
  const date = new Date(input)
  if (Number.isNaN(date.getTime())) return ''
  return date.toLocaleDateString('zh-CN', { year: 'numeric', month: 'long', day: 'numeric' })
}

export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '00:00'
  const total = Math.floor(seconds)
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1)
  return `${(bytes / 1024 ** index).toFixed(index === 0 ? 0 : 1)} ${units[index]}`
}

export const VIDEO_STATUS_LABEL: Record<string, string> = {
  uploading: '上传中',
  uploaded: '准备发布',
  processing: '处理中',
  ready: '已就绪',
  failed: '处理失败',
  aborted: '已取消',
}

export function statusLabel(status: string): string {
  return VIDEO_STATUS_LABEL[status] ?? status
}

/** 后端推荐 reasons 是英文枚举，前端做可读化映射。 */
export const REASON_LABEL: Record<string, string> = {
  followed_author: '已关注作者',
  liked_author: '赞过作者',
  favorited_author: '收藏过作者',
  commented_author: '评论过作者',
  engagement: '互动较多',
  fresh_content: '新鲜内容',
  similar_interest: '兴趣相似',
  popular: '近期热门',
  same_author: '同作者',
}

export function reasonLabel(reason: string): string {
  return REASON_LABEL[reason] ?? reason
}
