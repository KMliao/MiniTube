<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  CloudUpload,
  FileVideo2,
  LoaderCircle,
  RefreshCw,
  RotateCcw,
  Square,
  UploadCloud,
  X,
} from '@lucide/vue'
import {
  completeUpload,
  createUpload,
  getVideo,
  listMyTasks,
  listUploadedParts,
  signPartUrls,
} from '@/api/videos'
import { ApiError } from '@/api/client'
import type { UploadTask, VideoLite } from '@/api/types'
import { coverUrl, proxiedStorageUrl } from '@/lib/media'
import { formatBytes, formatDuration, statusLabel } from '@/lib/format'
import { sleep } from '@/lib/collection'
import { toast } from '@/composables/useToast'

const MB = 1024 * 1024
const MIN_CHUNK = 8 * MB
/** 后端 complete 的 part_numbers 最多 100 个，因此分片数必须控制在 100 以内。 */
const MAX_PARTS = 100
const CONCURRENCY = 3
const TASK_KEY = 'minitube.upload.task.v1'

type Phase =
  | 'idle'
  | 'preparing'
  | 'uploading'
  | 'completing'
  | 'processing'
  | 'ready'
  | 'failed'
  | 'aborted'
  | 'error'

interface VideoMeta {
  duration: number
  width: number
  height: number
  poster: string
}

interface SavedTask {
  videoId: number
  fileName: string
  fileSize: number
  title: string
  chunkSize: number
  createdAt: string
}

const route = useRoute()
const fileInput = ref<HTMLInputElement | null>(null)
const file = ref<File | null>(null)
const previewUrl = ref('')
const meta = ref<VideoMeta | null>(null)
const dragging = ref(false)

const title = ref('')
const description = ref('')
const phase = ref<Phase>('idle')
const error = ref('')
const notice = ref('')
const videoId = ref<number | null>(null)
const finalVideo = ref<VideoLite | null>(null)
const savedTask = ref<SavedTask | null>(null)
// 从任务队列跳转过来时，先记住服务端任务，用户选择原文件后再恢复上传。
const resumeTask = ref<UploadTask | null>(null)

const partTotal = ref(0)
const partDone = ref(0)
const uploadedBytes = ref(0)
const speed = ref(0)
const eta = ref(0)
const logs = ref<Array<{ id: number; time: string; text: string; kind: 'info' | 'ok' | 'warn' }>>([])

let abortController: AbortController | null = null
let cancelled = false
let disposed = false
let logId = 0

const chunkSize = computed(() => {
  if (!file.value) return MIN_CHUNK
  const minForParts = Math.ceil(file.value.size / MAX_PARTS / MB) * MB
  return Math.max(MIN_CHUNK, minForParts)
})
const isBusy = computed(() =>
  ['preparing', 'uploading', 'completing', 'processing'].includes(phase.value),
)
const canStart = computed(() => Boolean(file.value) && !isBusy.value)
const canAbort = computed(() => ['preparing', 'uploading', 'completing'].includes(phase.value))
const progressPercent = computed(() => {
  if (phase.value === 'ready') return 100
  if (phase.value === 'processing') return 93
  if (phase.value === 'completing') return 90
  if (phase.value === 'uploading') {
    return partTotal.value > 0 ? Math.min(88, 4 + (partDone.value / partTotal.value) * 84) : 4
  }
  if (phase.value === 'preparing') return 2
  if (phase.value === 'failed' || phase.value === 'aborted' || phase.value === 'error') {
    return partTotal.value > 0 ? Math.min(88, 4 + (partDone.value / partTotal.value) * 84) : 0
  }
  return 0
})

const phaseText = computed(() => {
  switch (phase.value) {
    case 'preparing':
      return '正在准备上传'
    case 'uploading':
      return '正在上传视频'
    case 'completing':
      return '正在完成上传'
    case 'processing':
      return '正在处理视频'
    case 'ready':
      return '发布成功'
    case 'failed':
      return '视频处理失败'
    case 'aborted':
      return '已取消'
    case 'error':
      return '上传出错'
    default:
      return '等待开始'
  }
})

const phaseHint = computed(() => {
  switch (phase.value) {
    case 'preparing':
      return '正在为你准备上传，请稍候'
    case 'uploading':
      return '上传完成后，视频会自动准备发布'
    case 'completing':
      return '上传完成，正在准备你的视频'
    case 'processing':
      return '通常需要几十秒到几分钟，完成后即可观看'
    case 'ready':
      return '视频已发布，可以前往首页观看'
    case 'failed':
      return '暂时无法处理这个视频，请重新上传后再试'
    case 'aborted':
      return '上传已取消'
    case 'error':
      return error.value || '上传未能完成，请检查网络后重试'
    default:
      return '选择视频并填写标题，即可开始发布'
  }
})

const resumeMatches = computed(() => {
  if (!savedTask.value || !file.value) return false
  return (
    savedTask.value.fileName === file.value.name &&
    savedTask.value.fileSize === file.value.size &&
    savedTask.value.chunkSize === chunkSize.value
  )
})

function stripExtension(name: string): string {
  return name.replace(/\.[^.]+$/, '').slice(0, 128)
}

async function sha256File(target: File): Promise<string> {
  const buffer = await target.arrayBuffer()
  const digest = await crypto.subtle.digest('SHA-256', buffer)
  return Array.from(new Uint8Array(digest))
    .map((byte) => byte.toString(16).padStart(2, '0'))
    .join('')
}

function addLog(text: string, kind: 'info' | 'ok' | 'warn' = 'info'): void {
  logs.value = [
    ...logs.value,
    {
      id: ++logId,
      time: new Date().toLocaleTimeString('zh-CN', { hour12: false }),
      text,
      kind,
    },
  ].slice(-24)
}

function readSavedTask(): SavedTask | null {
  try {
    const raw = localStorage.getItem(TASK_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<SavedTask>
    if (!parsed || typeof parsed.videoId !== 'number') return null
    return {
      videoId: parsed.videoId,
      fileName: String(parsed.fileName ?? ''),
      fileSize: Number(parsed.fileSize ?? 0),
      title: String(parsed.title ?? ''),
      chunkSize: Number(parsed.chunkSize ?? MIN_CHUNK),
      createdAt: String(parsed.createdAt ?? ''),
    }
  } catch {
    return null
  }
}

function saveTask(task: SavedTask): void {
  savedTask.value = task
  localStorage.setItem(TASK_KEY, JSON.stringify(task))
}

function clearSavedTask(): void {
  savedTask.value = null
  localStorage.removeItem(TASK_KEY)
}

function errorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 401) return '登录状态已失效，请重新登录'
    if (err.status === 409) return '上传状态已更新，请重新选择视频后再试'
    if (err.status === 0) return err.message
    if (err.status === 429) return '操作太频繁，请稍后再试'
    return '上传未能完成，请稍后重试'
  }
  if (err instanceof TypeError) {
    return '网络连接不稳定，视频未能上传，请检查网络后重试'
  }
  return '上传未能完成，请稍后重试'
}

function readVideoMeta(input: File): Promise<VideoMeta> {
  return new Promise((resolve) => {
    const objectUrl = URL.createObjectURL(input)
    const el = document.createElement('video')
    let settled = false
    let timer = 0

    const finish = (result: VideoMeta) => {
      if (settled) return
      settled = true
      window.clearTimeout(timer)
      URL.revokeObjectURL(objectUrl)
      el.removeAttribute('src')
      el.load()
      resolve(result)
    }

    const capture = (base: Omit<VideoMeta, 'poster'>) => {
      try {
        const canvas = document.createElement('canvas')
        const width = Math.min(el.videoWidth || 720, 720)
        const height = Math.max(1, Math.round(width * ((el.videoHeight || 1280) / (el.videoWidth || 720))))
        canvas.width = width
        canvas.height = height
        const ctx = canvas.getContext('2d')
        if (!ctx) {
          finish({ ...base, poster: '' })
          return
        }
        ctx.drawImage(el, 0, 0, width, height)
        finish({ ...base, poster: canvas.toDataURL('image/jpeg', 0.82) })
      } catch {
        finish({ ...base, poster: '' })
      }
    }

    timer = window.setTimeout(() => finish({ duration: 0, width: 0, height: 0, poster: '' }), 8000)

    el.preload = 'metadata'
    el.muted = true
    el.playsInline = true
    el.onerror = () => finish({ duration: 0, width: 0, height: 0, poster: '' })
    el.onloadedmetadata = () => {
      const base = {
        duration: Number.isFinite(el.duration) ? el.duration : 0,
        width: el.videoWidth,
        height: el.videoHeight,
      }
      const seekTo = base.duration > 0 ? Math.min(1, base.duration * 0.12) : 0
      el.onseeked = () => capture(base)
      try {
        el.currentTime = seekTo
      } catch {
        capture(base)
      }
      window.setTimeout(() => {
        if (!settled) capture(base)
      }, 1800)
    }
    el.src = objectUrl
  })
}

function revokePreview(): void {
  if (previewUrl.value) {
    URL.revokeObjectURL(previewUrl.value)
    previewUrl.value = ''
  }
}

async function acceptFile(next: File): Promise<void> {
  if (isBusy.value) {
    toast('上传进行中，暂时不能更换文件', 'info')
    return
  }
  if (!next.type.startsWith('video/')) {
    toast('请选择视频文件（mp4 / webm / mov 等）', 'error')
    return
  }
  if (next.size <= 0) {
    toast('视频文件为空', 'error')
    return
  }
  if (resumeTask.value && resumeTask.value.file_size > 0 && next.size !== resumeTask.value.file_size) {
    toast('选择的文件大小与待续传任务不一致，请选择原文件', 'error')
    return
  }

  revokePreview()
  file.value = next
  previewUrl.value = URL.createObjectURL(next)
  title.value = stripExtension(next.name)
  description.value = ''
  meta.value = null
  phase.value = 'idle'
  error.value = ''
  notice.value = ''
  finalVideo.value = null
  videoId.value = null
  partTotal.value = 0
  partDone.value = 0
  uploadedBytes.value = 0
  speed.value = 0
  eta.value = 0
  logs.value = []

  if (resumeTask.value) {
    title.value = resumeTask.value.title
    description.value = resumeTask.value.description
    notice.value = '已选择待续传文件，点击开始上传继续'
  } else {
    const task = savedTask.value
    if (task && task.fileName === next.name && task.fileSize === next.size) {
      title.value = task.title || title.value
      notice.value =
        task.chunkSize === chunkSize.value
          ? '检测到未完成的上传，开始后会从上次中断的位置继续。'
          : '上传设置已更新，开始后会重新上传。'
    }
  }

  const result = await readVideoMeta(next)
  if (file.value === next) meta.value = result
}

function onInputChange(event: Event): void {
  const target = event.target as HTMLInputElement
  const picked = target.files?.[0]
  target.value = ''
  if (picked) void acceptFile(picked)
}

function onDrop(event: DragEvent): void {
  event.preventDefault()
  dragging.value = false
  const picked = event.dataTransfer?.files?.[0]
  if (picked) void acceptFile(picked)
}

function chooseFile(): void {
  if (!isBusy.value) fileInput.value?.click()
}

function removeFile(): void {
  if (isBusy.value) return
  revokePreview()
  file.value = null
  meta.value = null
  title.value = ''
  description.value = ''
  phase.value = 'idle'
  error.value = ''
  notice.value = ''
  resumeTask.value = null
  partTotal.value = 0
  partDone.value = 0
  uploadedBytes.value = 0
  speed.value = 0
  eta.value = 0
  logs.value = []
}

function updateProgress(startedAt: number, startBytes: number, completedBytes: number, totalBytes: number): void {
  const elapsed = Math.max((performance.now() - startedAt) / 1000, 0.1)
  speed.value = Math.max(0, (completedBytes - startBytes) / elapsed)
  eta.value = speed.value > 0 ? Math.max(0, (totalBytes - completedBytes) / speed.value) : 0
}

async function uploadOne(
  target: File,
  targetVideoId: number,
  partNumber: number,
  url: string,
  chunkBytes: number,
  startedAt: number,
  startBytes: number,
  counter: { done: number; bytes: number },
): Promise<void> {
  const start = (partNumber - 1) * chunkBytes
  const blob = target.slice(start, Math.min(start + chunkBytes, target.size))
  let lastError: unknown = null

  for (let attempt = 0; attempt < 3; attempt += 1) {
    if (cancelled) throw new Error('上传已取消')
    try {
      const response = await fetch(url, {
        method: 'PUT',
        body: blob,
        signal: abortController?.signal,
      })
      if (!response.ok) {
        throw new Error(`分片 ${partNumber} 上传失败（HTTP ${response.status}）`)
      }
      counter.done += 1
      counter.bytes += blob.size
      partDone.value = counter.done
      uploadedBytes.value = counter.bytes
      updateProgress(startedAt, startBytes, counter.bytes, target.size)
      return
    } catch (err) {
      if (cancelled || abortController?.signal.aborted) throw err
      lastError = err
      addLog(`分片 ${partNumber} 第 ${attempt + 1} 次失败，准备重试`, 'warn')
      await sleep(450 * (attempt + 1))
    }
  }

  throw lastError ?? new Error(`分片 ${partNumber} 上传失败`)
}

async function uploadMissingParts(
  target: File,
  targetVideoId: number,
  completed: Set<number>,
  chunkBytes: number,
  total: number,
): Promise<void> {
  const missing: number[] = []
  for (let number = 1; number <= total; number += 1) {
    if (!completed.has(number)) missing.push(number)
  }

  partTotal.value = total
  partDone.value = completed.size
  uploadedBytes.value = Math.min(completed.size * chunkBytes, target.size)

  if (missing.length === 0) {
    addLog('所有分片已存在，直接进入合并阶段', 'ok')
    return
  }

  phase.value = 'uploading'
  addLog(`需要上传 ${missing.length} 个分片，分片大小 ${formatBytes(chunkBytes)}`)

  const urlByPart = new Map<number, string>()
  for (let index = 0; index < missing.length; index += 100) {
    const batch = missing.slice(index, index + 100)
    const result = await signPartUrls(targetVideoId, batch)
    for (const part of result.parts) {
      urlByPart.set(part.part_number, proxiedStorageUrl(part.url))
    }
  }
  addLog('已获得分片直传 URL，开始并发 PUT', 'ok')

  const queue = [...missing]
  const startedAt = performance.now()
  const startBytes = uploadedBytes.value
  const counter = { done: completed.size, bytes: uploadedBytes.value }
  const workerCount = Math.min(CONCURRENCY, queue.length)

  async function worker(): Promise<void> {
    for (;;) {
      const partNumber = queue.shift()
      if (partNumber === undefined) return
      if (cancelled) throw new Error('上传已取消')
      const url = urlByPart.get(partNumber)
      if (!url) throw new Error(`分片 ${partNumber} 没有拿到上传 URL`)
      await uploadOne(target, targetVideoId, partNumber, url, chunkBytes, startedAt, startBytes, counter)
    }
  }

  await Promise.all(Array.from({ length: workerCount }, () => worker()))
  addLog('所有分片上传完成', 'ok')
}

// 详情接口只返回 ready 视频；上传中和转码中的任务要从 mine/tasks 读取。
async function getTaskOrVideo(videoId: number): Promise<VideoLite> {
  try {
    const response = await listMyTasks()
    const task = (response.tasks ?? []).find((item) => item.id === videoId)
    if (task) return task
  } catch {
    // 任务列表失败时再尝试公开详情。
  }
  return getVideo(videoId)
}

async function pollUntilSettled(targetVideoId: number): Promise<void> {
  phase.value = 'processing'
  addLog('等待 Worker 转码，最多轮询 10 分钟', 'info')
  const startedAt = Date.now()
  const limit = 10 * 60 * 1000

  while (!disposed && Date.now() - startedAt < limit) {
    await sleep(3000)
    if (disposed) return
    try {
      const latest = await getTaskOrVideo(targetVideoId)
      finalVideo.value = latest
      if (latest.status === 'ready') {
        phase.value = 'ready'
        clearSavedTask()
        addLog('视频已就绪，封面和播放地址可用', 'ok')
        toast('视频发布成功', 'success')
        return
      }
      if (latest.status === 'failed') {
        phase.value = 'failed'
        error.value = '视频处理失败，请重新上传后再试'
        clearSavedTask()
        addLog('转码失败', 'warn')
        return
      }
      if (latest.status === 'aborted') {
        phase.value = 'aborted'
        clearSavedTask()
        return
      }
    } catch {
      addLog('状态轮询失败，3 秒后重试', 'warn')
    }
  }

  if (!disposed) {
    phase.value = 'error'
    error.value = '处理时间较长，请稍后到个人主页查看视频状态'
  }
}

/**
 * 把服务端返回的最新视频状态应用到页面。
 * Complete/Abort 现在都是幂等的：重复请求可能返回 ready/failed 等终态，不能继续按“已取消”处理。
 * 返回 false 表示仍是 uploading，调用方可以按自己的取消逻辑收尾。
 */
async function applyLatestVideo(latest: VideoLite, source: string): Promise<boolean> {
  videoId.value = latest.id
  finalVideo.value = latest

  if (latest.status === 'ready') {
    phase.value = 'ready'
    clearSavedTask()
    addLog(`${source}：视频已就绪，可以直接播放`, 'ok')
    toast('视频发布成功', 'success')
    return true
  }
  if (latest.status === 'processing' || latest.status === 'uploaded') {
    clearSavedTask()
    addLog(`${source}：上传已完成，继续等待转码`, 'ok')
    await pollUntilSettled(latest.id)
    return true
  }
  if (latest.status === 'failed') {
    phase.value = 'failed'
    error.value = '视频处理失败，请重新上传后再试'
    clearSavedTask()
    addLog(`${source}：转码失败`, 'warn')
    return true
  }
  if (latest.status === 'aborted') {
    phase.value = 'aborted'
    error.value = ''
    clearSavedTask()
    addLog(`${source}：上传任务已终止`, 'ok')
    return true
  }
  return latest.status !== 'uploading'
}

async function startUpload(): Promise<void> {
  if (!file.value || !canStart.value) return
  if (!title.value.trim()) {
    toast('请填写视频标题', 'error')
    return
  }
  if (title.value.length > 128) {
    toast('标题最多 128 个字符', 'error')
    return
  }

  const target = file.value
  const chunkBytes = chunkSize.value
  phase.value = 'preparing'
  error.value = ''
  notice.value = ''
  cancelled = false
  abortController = new AbortController()
  addLog(`开始处理：${target.name}（${formatBytes(target.size)}）`)

  try {
    let task = savedTask.value
    if (task && (task.fileName !== target.name || task.fileSize !== target.size)) {
      task = null
    }

    if (!task && resumeTask.value) {
      const serverTask = resumeTask.value
      if (serverTask.file_size > 0 && target.size !== serverTask.file_size) {
        throw new Error('选择的文件大小与待续传任务不一致，请选择原文件')
      }
      if (serverTask.file_sha256) {
        addLog('正在校验待续传文件指纹', 'info')
        const hash = await sha256File(target)
        if (hash !== serverTask.file_sha256) {
          throw new Error('文件内容与待续传任务不一致，请选择原文件')
        }
      }
      task = {
        videoId: serverTask.id,
        fileName: target.name,
        fileSize: target.size,
        title: serverTask.title,
        chunkSize: serverTask.part_size > 0 ? serverTask.part_size : chunkSize.value,
        createdAt: new Date().toISOString(),
      }
      saveTask(task)
      resumeTask.value = null
    }

    if (task) {
      // 任务可能已经处理完或已被取消，先确认还能不能续传。
      const existing = await getTaskOrVideo(task.videoId)
      if (existing.status !== 'uploading') {
        clearSavedTask()
        task = null
        if (existing.status === 'ready' || existing.status === 'processing' || existing.status === 'uploaded') {
          videoId.value = existing.id
          finalVideo.value = existing
          if (existing.status !== 'ready') {
            addLog('该任务已经上传完成，继续等待转码', 'ok')
            await pollUntilSettled(existing.id)
            return
          }
          phase.value = 'ready'
          return
        }
      }
    }

    if (task && task.chunkSize !== chunkBytes) {
      // 后端已移除 abort 接口，这里只清理本地续传任务，未完成对象由存储生命周期处理。
      clearSavedTask()
      task = null
      notice.value = '上传设置已更新，本次将从头开始上传。'
    }

    if (!task) {
      let fileHash = ''
      try {
        addLog('正在计算文件指纹，用于服务端断点续传校验', 'info')
        fileHash = await sha256File(target)
      } catch {
        addLog('文件指纹计算失败，本次按旧模式上传', 'warn')
      }
      const created = await createUpload(
        title.value.trim(),
        description.value.trim(),
        fileHash ? target.size : undefined,
        fileHash || undefined,
      )
      task = {
        videoId: created.id,
        fileName: target.name,
        fileSize: target.size,
        title: title.value.trim(),
        chunkSize: chunkBytes,
        createdAt: new Date().toISOString(),
      }
      saveTask(task)
      addLog(`上传任务 #${created.id} 创建成功`, 'ok')
    } else {
      addLog(`续传已有任务 #${task.videoId}`, 'ok')
    }

    videoId.value = task.videoId
    const total = Math.ceil(target.size / chunkBytes)
    if (total > MAX_PARTS) {
      throw new Error(`分片数 ${total} 超过后端上限 ${MAX_PARTS}`)
    }

    let completed = new Set<number>()
    let uploadSessionUsable = true
    try {
      const uploaded = await listUploadedParts(task.videoId)
      completed = new Set(uploaded.parts.map((part) => part.part_number))
      addLog(`对象存储已确认 ${completed.size} 个分片`, completed.size > 0 ? 'ok' : 'info')
    } catch (err) {
      // Complete/Abort 已幂等：会话不存在时对象可能已经合并成功。
      // 不再卡在 ListParts，直接调用 Complete 让后端按最终对象恢复状态。
      if (err instanceof ApiError && err.status === 409) {
        uploadSessionUsable = false
        partTotal.value = total
        partDone.value = total
        uploadedBytes.value = target.size
        addLog('上传会话已结束，跳过 ListParts，尝试按已完成状态恢复', 'warn')
      } else {
        throw err
      }
    }

    if (cancelled) throw new Error('上传已取消')
    if (uploadSessionUsable) {
      await uploadMissingParts(target, task.videoId, completed, chunkBytes, total)
    }

    if (cancelled) throw new Error('上传已取消')
    phase.value = 'completing'
    addLog('请求后端合并分片并投递转码任务', 'info')
    const allParts = Array.from({ length: total }, (_, index) => index + 1)
    const completedVideo = await completeUpload(task.videoId, allParts)
    finalVideo.value = completedVideo
    addLog(`合并接口返回：${statusLabel(completedVideo.status)}`, 'ok')
    if (await applyLatestVideo(completedVideo, 'Complete 返回')) return
    await pollUntilSettled(task.videoId)
  } catch (err) {
    if (cancelled) {
      phase.value = 'aborted'
      addLog('上传已取消', 'warn')
      return
    }
    phase.value = 'error'
    error.value = errorText(err)
    addLog(error.value, 'warn')
    toast(error.value, 'error', 5000)
  } finally {
    abortController = null
  }
}

async function abortCurrent(): Promise<void> {
  if (!canAbort.value) return
  cancelled = true
  abortController?.abort()
  const targetId = videoId.value ?? savedTask.value?.videoId
  addLog('正在终止上传任务…', 'warn')

  if (targetId) {
    try {
      const latest = await getTaskOrVideo(targetId)
      if (await applyLatestVideo(latest, 'Abort 返回')) return
    } catch (err) {
      // Complete 已先一步成功时 Abort 会返回 409；以服务端当前状态为准，不能误显示成已取消。
      addLog(`终止接口返回：${errorText(err)}`, 'warn')
      try {
        const latest = await getTaskOrVideo(targetId)
        if (await applyLatestVideo(latest, '服务端当前状态')) return
      } catch {
        // 查询也失败时继续走本地取消收尾。
      }
    }
  }

  clearSavedTask()
  phase.value = 'aborted'
  error.value = ''
  partDone.value = 0
  uploadedBytes.value = 0
  speed.value = 0
  eta.value = 0
}

async function discardSavedTask(): Promise<void> {
  const task = savedTask.value
  if (!task) return
  try {
    const latest = await getTaskOrVideo(task.videoId)
    if (await applyLatestVideo(latest, '放弃任务')) return
    toast('已清理未完成任务', 'success')
  } catch {
    // Abort 返回 409 通常说明 Complete 已成功，读一次最新状态再决定是否还能清理。
    try {
      const latest = await getTaskOrVideo(task.videoId)
      if (await applyLatestVideo(latest, '放弃任务时读取状态')) return
    } catch {
      // 状态也读不到时退回本地清理。
    }
    toast('未完成的上传记录已清理', 'info')
  }
  clearSavedTask()
}

function retry(): void {
  error.value = ''
  void startUpload()
}

function resetAll(): void {
  if (isBusy.value) return
  removeFile()
  phase.value = 'idle'
  finalVideo.value = null
  videoId.value = null
  error.value = ''
  logs.value = []
}

onMounted(async () => {
  const queryTaskID = Number(route.query.task)
  if (Number.isFinite(queryTaskID) && queryTaskID > 0) {
    try {
      const response = await listMyTasks()
      const selected = (response.tasks ?? []).find((item) => item.id === queryTaskID)
      if (selected) {
        videoId.value = selected.id
        title.value = selected.title
        description.value = selected.description
        if (selected.status === 'uploading') {
          resumeTask.value = selected
          notice.value = '已选择任务队列中的上传，请选择原文件后点击开始上传'
          return
        }
        notice.value =
          selected.status === 'failed'
            ? '该任务已失败，请重新选择文件上传'
            : '该任务已进入转码流程，不需要手动续传'
        return
      }
    } catch {
      // 查询失败时继续尝试本地上传记录。
    }
  }

  const task = readSavedTask()
  savedTask.value = task
  if (!task) return

  try {
    const existing = await getTaskOrVideo(task.videoId)
    videoId.value = existing.id
    finalVideo.value = existing
    if (existing.status === 'uploading') {
      title.value = task.title
      notice.value = '检测到未完成的上传，重新选择同一个文件即可继续。'
    } else if (existing.status === 'ready') {
      phase.value = 'ready'
      clearSavedTask()
    } else if (existing.status === 'processing' || existing.status === 'uploaded') {
      notice.value = '视频已上传，正在准备发布。'
      void pollUntilSettled(task.videoId)
    } else {
      phase.value = existing.status === 'failed' ? 'failed' : 'aborted'
      error.value = existing.status === 'failed' ? '视频处理失败，请重新上传后再试' : ''
      clearSavedTask()
    }
  } catch {
    clearSavedTask()
  }
})

onBeforeUnmount(() => {
  disposed = true
  cancelled = true
  abortController?.abort()
  revokePreview()
})
</script>

<template>
  <div class="page upload-page">
    <div class="page-inner">
      <div class="page-head">
        <div>
          <span class="page-eyebrow">STUDIO</span>
          <h1 class="page-title">发布视频</h1>
          <p class="page-subtitle">
            选择视频、填写信息，发布后稍等片刻即可与大家见面。上传中断后，也可以继续完成。
          </p>
        </div>
        <div class="upload-head-pills">
          <span class="pill pill--cyan"><CloudUpload :size="13" /> 支持断点续传</span>
          <span class="pill">MP4 · 建议 800 MB 以内</span>
        </div>
      </div>

      <div v-if="savedTask" class="resume-banner">
        <div class="resume-banner__text">
          <RefreshCw :size="15" />
          <span>
            检测到未完成的上传
            <template v-if="savedTask.fileName"> · {{ savedTask.fileName }}</template>
            <template v-if="resumeMatches"> · 已匹配当前文件，开始时会自动续传</template>
          </span>
        </div>
        <button type="button" class="ghost-btn resume-banner__btn" @click="discardSavedTask">
          放弃任务
        </button>
      </div>

      <div class="upload-grid">
        <section class="upload-preview">
          <div
            v-if="!file"
            class="dropzone"
            :class="{ 'is-dragging': dragging }"
            role="button"
            tabindex="0"
            @click="chooseFile"
            @keydown.enter.prevent="chooseFile"
            @dragover.prevent="dragging = true"
            @dragleave.prevent="dragging = false"
            @drop="onDrop"
          >
            <span class="dropzone__icon"><UploadCloud :size="34" :stroke-width="1.6" /></span>
            <strong>拖拽视频到这里</strong>
            <span>或点击选择本地视频</span>
            <small>支持常见视频格式</small>
            <button type="button" class="primary-btn" @click.stop="chooseFile">选择视频</button>
          </div>

          <div v-else class="preview-card">
            <video
              class="preview-video"
              :src="previewUrl"
              :poster="meta?.poster || undefined"
              controls
              playsinline
              preload="metadata"
            />

            <div class="preview-actions">
              <button type="button" class="ghost-btn" :disabled="isBusy" @click="chooseFile">
                <RotateCcw :size="14" />
                更换视频
              </button>
              <button type="button" class="ghost-btn" :disabled="isBusy" @click="removeFile">
                <X :size="14" />
                移除
              </button>
            </div>

            <div class="file-meta">
              <div class="file-meta__name">
                <FileVideo2 :size="16" />
                <span>{{ file.name }}</span>
              </div>
              <div class="file-meta__grid">
                <span><b>{{ formatBytes(file.size) }}</b>文件大小</span>
                <span><b>{{ meta ? formatDuration(meta.duration) : '—' }}</b>时长</span>
                <span><b>{{ meta && meta.width ? `${meta.width}×${meta.height}` : '—' }}</b>分辨率</span>
              </div>
            </div>
          </div>

          <input
            ref="fileInput"
            type="file"
            accept="video/*"
            class="sr-only"
            @change="onInputChange"
          />

        </section>

        <section class="upload-form">
          <div class="form-card">
            <div class="form-card__head">
              <span class="form-card__step">01 / DETAILS</span>
              <h2>视频信息</h2>
            </div>

            <label class="field">
              <span class="field__label">
                标题
                <small>{{ title.length }} / 128</small>
              </span>
              <input
                v-model="title"
                type="text"
                maxlength="128"
                placeholder="给视频起一个吸引人的标题"
                :disabled="isBusy"
              />
            </label>

            <label class="field">
              <span class="field__label">
                描述
                <small>{{ description.length }} / 1024</small>
              </span>
              <textarea
                v-model="description"
                rows="4"
                maxlength="1024"
                placeholder="补充视频内容、拍摄背景或话题标签…"
                :disabled="isBusy"
              />
            </label>

            <div class="form-actions">
              <button
                type="button"
                class="primary-btn form-actions__main"
                :disabled="!canStart"
                @click="startUpload"
              >
                <LoaderCircle v-if="isBusy" class="spin" :size="16" />
                <CloudUpload v-else :size="16" />
                {{ isBusy ? phaseText : resumeMatches ? '开始 / 续传' : '开始上传' }}
              </button>
              <button v-if="canAbort" type="button" class="danger-btn" @click="abortCurrent">
                <Square :size="14" />
                终止
              </button>
              <button
                v-if="phase === 'ready' || phase === 'failed' || phase === 'aborted' || phase === 'error'"
                type="button"
                class="ghost-btn"
                @click="resetAll"
              >
                再发一条
              </button>
            </div>

            <p v-if="notice" class="form-notice">{{ notice }}</p>
          </div>

          <div v-if="phase !== 'idle'" class="progress-card">
            <div class="progress-card__top">
              <div class="progress-ring" :style="{ '--p': `${progressPercent * 3.6}deg` }">
                <span>{{ Math.round(progressPercent) }}<small>%</small></span>
              </div>
              <div class="progress-card__head">
                <span class="progress-card__eyebrow">{{ phase === 'ready' ? '发布成功' : '发布进度' }}</span>
                <h3>{{ phaseText }}</h3>
                <p>{{ phaseHint }}</p>
              </div>
            </div>

            <div class="progress-stats">
              <span>
                <b>{{ formatBytes(file?.size ?? 0) }}</b>
                文件大小
              </span>
              <span>
                <b>{{ formatBytes(uploadedBytes) }}</b>
                已上传
              </span>
              <span>
                <b>{{ speed > 0 ? `${formatBytes(speed)}/s` : '—' }}</b>
                速度
              </span>
              <span>
                <b>{{ eta > 0 ? formatDuration(eta) : '—' }}</b>
                剩余
              </span>
            </div>

            <ol class="step-list">
              <li :class="{ done: Boolean(videoId), active: phase === 'preparing' }">
                <span class="step-list__dot"><Check v-if="videoId" :size="11" :stroke-width="3" /></span>
                准备上传
              </li>
              <li
                :class="{
                  done: ['completing', 'processing', 'ready'].includes(phase),
                  active: phase === 'uploading',
                }"
              >
                <span class="step-list__dot">
                  <Check v-if="['completing', 'processing', 'ready'].includes(phase)" :size="11" :stroke-width="3" />
                </span>
                上传视频
              </li>
              <li
                :class="{
                  done: phase === 'ready',
                  active: ['completing', 'processing'].includes(phase),
                  error: ['failed', 'error'].includes(phase),
                }"
              >
                <span class="step-list__dot">
                  <Check v-if="phase === 'ready'" :size="11" :stroke-width="3" />
                </span>
                完成处理
              </li>
            </ol>

            <div v-if="phase === 'ready' && finalVideo" class="success-card">
              <CheckCircle2 :size="20" />
              <div>
                <strong>发布成功</strong>
                <span>大家现在可以在首页看到它</span>
              </div>
              <RouterLink :to="`/videos/${finalVideo.id}`" class="ghost-btn">查看视频</RouterLink>
            </div>

            <div v-if="phase === 'failed' || phase === 'error'" class="error-card">
              <AlertTriangle :size="17" />
              <div>
                <strong>{{ phase === 'failed' ? '视频处理失败' : '上传失败' }}</strong>
                <span>{{ error || phaseHint }}</span>
              </div>
              <button v-if="file" type="button" class="ghost-btn" @click="retry">重试 / 续传</button>
            </div>

            <div v-if="phase === 'processing' && finalVideo" class="processing-card">
              <img v-if="finalVideo.status === 'ready'" :src="coverUrl(finalVideo.id)" alt="" />
              <div>
                <strong>{{ statusLabel(finalVideo.status) }}</strong>
                <span>处理完成后即可观看视频。</span>
              </div>
            </div>

          </div>
        </section>
      </div>
    </div>
  </div>
</template>

<style scoped>
.upload-page {
  padding-bottom: 80px;
}

.upload-head-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.resume-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 18px;
  padding: 12px 14px;
  border-radius: 13px;
  border: 1px solid rgba(37, 244, 238, 0.2);
  background: rgba(37, 244, 238, 0.055);
}

.resume-banner__text {
  display: flex;
  align-items: center;
  gap: 8px;
  color: rgba(184, 255, 253, 0.8);
  font-size: 12px;
  line-height: 1.6;
}

.resume-banner__text strong {
  color: #fff;
}

.resume-banner__btn {
  flex: 0 0 auto;
  height: 32px;
  font-size: 11.5px;
}

.upload-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.05fr) minmax(340px, 0.95fr);
  gap: 20px;
  align-items: start;
}

.upload-preview,
.upload-form {
  min-width: 0;
}

.dropzone {
  min-height: 420px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 32px;
  border-radius: 20px;
  border: 1px dashed rgba(255, 255, 255, 0.16);
  background:
    radial-gradient(circle at 50% 28%, rgba(254, 44, 85, 0.09), transparent 55%),
    rgba(255, 255, 255, 0.025);
  text-align: center;
  cursor: pointer;
  transition:
    border-color 180ms ease,
    background 180ms ease,
    transform 180ms ease;
}

.dropzone:hover,
.dropzone.is-dragging {
  border-color: rgba(37, 244, 238, 0.45);
  background:
    radial-gradient(circle at 50% 28%, rgba(37, 244, 238, 0.1), transparent 55%),
    rgba(255, 255, 255, 0.04);
  transform: translateY(-2px);
}

.dropzone__icon {
  width: 74px;
  height: 74px;
  display: grid;
  place-items: center;
  margin-bottom: 6px;
  border-radius: 23px;
  background: linear-gradient(135deg, rgba(37, 244, 238, 0.15), rgba(254, 44, 85, 0.16));
  border: 1px solid rgba(255, 255, 255, 0.12);
  color: #fff;
}

.dropzone strong {
  font-size: 17px;
}

.dropzone > span {
  color: rgba(255, 255, 255, 0.5);
  font-size: 13px;
}

.dropzone small {
  color: rgba(255, 255, 255, 0.3);
  font-size: 11px;
}

.dropzone .primary-btn {
  margin-top: 14px;
}

.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}

.preview-card {
  border-radius: 20px;
  overflow: hidden;
  border: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(255, 255, 255, 0.025);
}

.preview-video {
  display: block;
  width: 100%;
  max-height: 460px;
  background: #050507;
  object-fit: contain;
}

.preview-actions {
  display: flex;
  gap: 8px;
  padding: 12px 14px 0;
}

.preview-actions .ghost-btn {
  height: 34px;
  font-size: 11.5px;
}

.file-meta {
  padding: 12px 14px 16px;
}

.file-meta__name {
  display: flex;
  align-items: center;
  gap: 7px;
  color: rgba(255, 255, 255, 0.78);
  font-size: 12.5px;
  overflow: hidden;
}

.file-meta__name span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.file-meta__grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
  margin-top: 12px;
}

.file-meta__grid span {
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 8px 9px;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.035);
  color: rgba(255, 255, 255, 0.34);
  font-size: 9.5px;
}

.file-meta__grid b {
  color: rgba(255, 255, 255, 0.8);
  font-size: 11.5px;
  font-weight: 650;
}

.form-card,
.progress-card {
  padding: 20px;
  border-radius: 20px;
  background: rgba(18, 18, 25, 0.72);
  border: 1px solid rgba(255, 255, 255, 0.08);
  backdrop-filter: blur(16px);
}

.form-card__head {
  margin-bottom: 18px;
}

.form-card__step {
  display: block;
  margin-bottom: 5px;
  color: rgba(37, 244, 238, 0.58);
  font-size: 9px;
  font-weight: 700;
  letter-spacing: 0.22em;
}

.form-card__head h2 {
  margin: 0;
  font-size: 19px;
  letter-spacing: -0.02em;
}

.field {
  display: block;
  margin-top: 14px;
}

.field__label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 7px;
  color: rgba(255, 255, 255, 0.62);
  font-size: 11.5px;
  font-weight: 600;
}

.field__label small {
  color: rgba(255, 255, 255, 0.28);
  font-size: 10px;
  font-weight: 400;
}

.field input,
.field textarea {
  width: 100%;
  padding: 11px 12px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.09);
  outline: 0;
  background: rgba(255, 255, 255, 0.035);
  color: #fff;
  font-size: 13px;
  line-height: 1.6;
  resize: vertical;
  transition:
    border-color 160ms ease,
    box-shadow 160ms ease;
}

.field input:focus,
.field textarea:focus {
  border-color: rgba(37, 244, 238, 0.3);
  box-shadow: 0 0 0 3px rgba(37, 244, 238, 0.06);
}

.field input::placeholder,
.field textarea::placeholder {
  color: rgba(255, 255, 255, 0.28);
}

.field input:disabled,
.field textarea:disabled {
  opacity: 0.55;
}

.form-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 9px;
  margin-top: 18px;
}

.form-actions__main {
  flex: 1;
  min-width: 150px;
}

.form-notice {
  margin: 12px 0 0;
  color: rgba(184, 255, 253, 0.62);
  font-size: 11px;
  line-height: 1.6;
}

.progress-card {
  margin-top: 14px;
}

.progress-card__top {
  display: flex;
  align-items: center;
  gap: 16px;
}

.progress-ring {
  position: relative;
  flex: 0 0 auto;
  width: 82px;
  height: 82px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: conic-gradient(#fe2c55 var(--p), rgba(255, 255, 255, 0.07) 0);
}

.progress-ring::before {
  content: '';
  position: absolute;
  inset: 5px;
  border-radius: 50%;
  background: #12121a;
  border: 1px solid rgba(255, 255, 255, 0.07);
}

.progress-ring span {
  position: relative;
  font-size: 20px;
  font-weight: 750;
  letter-spacing: -0.04em;
}

.progress-ring small {
  font-size: 9px;
  color: rgba(255, 255, 255, 0.42);
}

.progress-card__head {
  min-width: 0;
}

.progress-card__eyebrow {
  display: block;
  color: rgba(37, 244, 238, 0.55);
  font-size: 8.5px;
  font-weight: 700;
  letter-spacing: 0.2em;
}

.progress-card__head h3 {
  margin: 3px 0 0;
  font-size: 17px;
}

.progress-card__head p {
  margin: 3px 0 0;
  color: rgba(255, 255, 255, 0.42);
  font-size: 11px;
  line-height: 1.55;
}

.progress-stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 7px;
  margin-top: 14px;
}

.progress-stats span {
  display: flex;
  flex-direction: column;
  gap: 3px;
  padding: 8px 9px;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.035);
  color: rgba(255, 255, 255, 0.34);
  font-size: 9px;
}

.progress-stats b {
  color: rgba(255, 255, 255, 0.78);
  font-size: 11px;
  font-weight: 650;
}

.step-list {
  list-style: none;
  margin: 16px 0 0;
  padding: 0;
  display: grid;
  gap: 8px;
}

.step-list li {
  position: relative;
  display: flex;
  align-items: center;
  gap: 9px;
  color: rgba(255, 255, 255, 0.32);
  font-size: 11.5px;
}

.step-list li.done {
  color: rgba(184, 255, 253, 0.72);
}

.step-list li.active {
  color: #fff;
}

.step-list li.error {
  color: #ffb3c0;
}

.step-list__dot {
  width: 17px;
  height: 17px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.035);
}

.step-list li.done .step-list__dot {
  border-color: rgba(37, 244, 238, 0.4);
  background: rgba(37, 244, 238, 0.14);
  color: #b8fffd;
}

.step-list li.active .step-list__dot {
  border-color: rgba(254, 44, 85, 0.5);
  background: rgba(254, 44, 85, 0.16);
  box-shadow: 0 0 0 4px rgba(254, 44, 85, 0.06);
}

.step-list li.error .step-list__dot {
  border-color: rgba(254, 44, 85, 0.4);
  background: rgba(254, 44, 85, 0.14);
  color: #ff8a9e;
}

.success-card,
.error-card,
.processing-card {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 16px;
  padding: 11px 12px;
  border-radius: 11px;
  font-size: 11.5px;
}

.success-card {
  border: 1px solid rgba(37, 244, 238, 0.24);
  background: rgba(37, 244, 238, 0.07);
  color: #b8fffd;
}

.error-card {
  border: 1px solid rgba(254, 44, 85, 0.26);
  background: rgba(254, 44, 85, 0.08);
  color: #ffb3c0;
}

.processing-card {
  border: 1px solid rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.04);
  color: rgba(255, 255, 255, 0.6);
}

.success-card div,
.error-card div,
.processing-card div {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.success-card strong,
.error-card strong,
.processing-card strong {
  color: #fff;
  font-size: 12px;
}

.success-card .ghost-btn,
.error-card .ghost-btn {
  flex: 0 0 auto;
  height: 30px;
  padding: 0 10px;
  font-size: 10.5px;
}

.processing-card img {
  width: 42px;
  height: 42px;
  border-radius: 8px;
  object-fit: cover;
  background: #08080c;
}

@media (max-width: 980px) {
  .upload-grid {
    grid-template-columns: 1fr;
  }
  .dropzone {
    min-height: 300px;
  }
}

@media (max-width: 560px) {
  .file-meta__grid,
  .progress-stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .progress-card__top {
    align-items: flex-start;
  }
  .progress-ring {
    width: 70px;
    height: 70px;
  }
  .resume-banner {
    flex-direction: column;
    align-items: flex-start;
  }
}
</style>
