<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ArrowRight, CircleAlert, Clock3, LoaderCircle, RefreshCw, UploadCloud } from '@lucide/vue'
import { listMyTasks } from '@/api/videos'
import type { UploadTask } from '@/api/types'
import { formatBytes, formatRelativeTime } from '@/lib/format'

const tasks = ref<UploadTask[]>([])
const loading = ref(false)
const error = ref('')
let timer: number | null = null

const activeCount = computed(
  () => tasks.value.filter((task) => ['uploading', 'uploaded', 'processing'].includes(task.status)).length,
)

async function load(): Promise<void> {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    const response = await listMyTasks()
    tasks.value = response.tasks ?? []
  } catch (err) {
    error.value = err instanceof Error ? err.message : '任务列表加载失败'
  } finally {
    loading.value = false
  }
}

function startPolling(): void {
  stopPolling()
  timer = window.setInterval(() => {
    if (activeCount.value > 0) void load()
  }, 5000)
}

function stopPolling(): void {
  if (timer !== null) {
    window.clearInterval(timer)
    timer = null
  }
}

function statusText(task: UploadTask): string {
  if (task.status === 'uploading') {
    return task.can_resume ? '等待续传' : '上传中'
  }
  if (task.status === 'uploaded') return '等待转码'
  if (task.status === 'processing') return '转码中'
  if (task.status === 'failed') return '处理失败'
  return task.status
}

function canResume(task: UploadTask): boolean {
  return task.status === 'uploading' && task.can_resume
}

onMounted(() => {
  void load()
  startPolling()
})

onBeforeUnmount(stopPolling)
</script>

<template>
  <div class="page tasks-page">
    <div class="page-inner">
      <section class="tasks-hero">
        <div>
          <span class="page-eyebrow">UPLOAD QUEUE</span>
          <h1>进行中的任务</h1>
          <p>这里只展示未完成的上传和转码任务。上传中断的任务可以选择原文件继续。</p>
        </div>
        <button type="button" class="ghost-btn" :disabled="loading" @click="load">
          <RefreshCw :size="15" :class="{ spin: loading }" />
          刷新
        </button>
      </section>

      <div v-if="error" class="tasks-error">
        <CircleAlert :size="18" />
        <span>{{ error }}</span>
        <button type="button" class="ghost-btn" @click="load">重试</button>
      </div>

      <div v-else-if="loading && tasks.length === 0" class="tasks-state">
        <LoaderCircle class="spin" :size="24" />
        <span>正在读取任务队列…</span>
      </div>

      <div v-else-if="tasks.length === 0" class="tasks-state">
        <UploadCloud :size="32" :stroke-width="1.4" />
        <strong>没有进行中的任务</strong>
        <span>新上传的视频会在这里显示进度；完成后会自动移出。</span>
      </div>

      <div v-else class="task-list">
        <article v-for="task in tasks" :key="task.id" class="task-card">
          <div class="task-card__main">
            <div class="task-card__status" :class="`is-${task.status}`">
              <span class="task-card__dot" />
              {{ statusText(task) }}
            </div>
            <h2>{{ task.title }}</h2>
            <p v-if="task.description" class="task-card__desc">{{ task.description }}</p>
            <div class="task-card__meta">
              <Clock3 :size="12" />
              <span>{{ formatRelativeTime(task.created_at) }}</span>
              <span class="task-card__sep">·</span>
              <span>{{ formatBytes(task.file_size) }}</span>
              <span class="task-card__sep">·</span>
              <span>分片 {{ task.part_size > 0 ? formatBytes(task.part_size) : '未知' }}</span>
            </div>
          </div>

          <div class="task-card__actions">
            <RouterLink
              v-if="canResume(task)"
              class="primary-btn"
              :to="{ name: 'upload', query: { task: task.id } }"
            >
              继续上传
              <ArrowRight :size="14" />
            </RouterLink>
            <span v-else-if="task.status === 'uploading'" class="task-card__hint">
              缺少续传信息，请重新上传
            </span>
            <span v-else-if="task.status === 'failed'" class="task-card__hint is-danger">
              请重新选择文件上传
            </span>
            <span v-else class="task-card__hint">服务端处理中，完成后自动移出队列</span>
          </div>
        </article>
      </div>
    </div>
  </div>
</template>

<style scoped>
.tasks-page {
  padding: 92px 24px 48px;
}

.tasks-hero {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 20px;
  margin-bottom: 22px;
}

.tasks-hero h1 {
  margin: 6px 0 8px;
  font-size: clamp(28px, 4vw, 42px);
  letter-spacing: -0.04em;
}

.tasks-hero p {
  margin: 0;
  max-width: 620px;
  color: rgba(255, 255, 255, 0.52);
  font-size: 13px;
  line-height: 1.7;
}

.tasks-error,
.tasks-state {
  min-height: 260px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  color: rgba(255, 255, 255, 0.5);
  font-size: 13px;
  text-align: center;
}

.tasks-error {
  color: #ff9bad;
}

.tasks-state strong {
  color: rgba(255, 255, 255, 0.82);
  font-size: 15px;
}

.task-list {
  display: grid;
  gap: 12px;
}

.task-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  padding: 18px 20px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  border-radius: 16px;
  background: rgba(255, 255, 255, 0.035);
}

.task-card__status {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  color: #9efffd;
  font-size: 11px;
  font-weight: 700;
}

.task-card__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
  box-shadow: 0 0 10px currentColor;
}

.task-card__status.is-uploading {
  color: #ffd166;
}

.task-card__status.is-failed {
  color: #ff8da2;
}

.task-card h2 {
  margin: 7px 0 4px;
  font-size: 17px;
  letter-spacing: -0.02em;
}

.task-card__desc {
  margin: 0;
  color: rgba(255, 255, 255, 0.48);
  font-size: 12px;
  line-height: 1.6;
  max-width: 720px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.task-card__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 10px;
  color: rgba(255, 255, 255, 0.4);
  font-size: 11px;
}

.task-card__sep {
  opacity: 0.4;
}

.task-card__actions {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: flex-end;
}

.task-card__hint {
  max-width: 190px;
  color: rgba(255, 255, 255, 0.42);
  font-size: 11px;
  line-height: 1.5;
  text-align: right;
}

.task-card__hint.is-danger {
  color: #ff9bad;
}

.spin {
  animation: spin 900ms linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 720px) {
  .tasks-page {
    padding: 82px 16px 36px;
  }
  .tasks-hero {
    align-items: flex-start;
    flex-direction: column;
  }
  .task-card {
    align-items: flex-start;
    flex-direction: column;
  }
  .task-card__actions {
    width: 100%;
    justify-content: flex-start;
  }
  .task-card__hint {
    max-width: none;
    text-align: left;
  }
}
</style>
