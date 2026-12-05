<script setup lang="ts">
import { LoaderCircle, Sparkles } from '@lucide/vue'
import VideoGridCard from '@/components/VideoGridCard.vue'
import type { VideoLite } from '@/api/types'

withDefaults(
  defineProps<{
    videos: VideoLite[]
    loading?: boolean
    emptyTitle?: string
    emptyText?: string
  }>(),
  {
    loading: false,
    emptyTitle: '这里还没有作品',
    emptyText: '发布第一条视频，让别人认识你。',
  },
)
</script>

<template>
  <div class="video-grid-wrap">
    <div v-if="loading" class="grid-loading">
      <LoaderCircle class="spin" :size="22" />
      <span>正在加载作品…</span>
    </div>

    <div v-else-if="videos.length === 0" class="grid-empty">
      <Sparkles :size="30" :stroke-width="1.5" />
      <strong>{{ emptyTitle }}</strong>
      <span>{{ emptyText }}</span>
    </div>

    <div v-else class="video-grid">
      <VideoGridCard v-for="video in videos" :key="video.id" :video="video" />
    </div>
  </div>
</template>

<style scoped>
.video-grid-wrap {
  min-height: 240px;
}

.video-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
  gap: 16px;
}

.grid-loading,
.grid-empty {
  min-height: 260px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  color: rgba(255, 255, 255, 0.4);
  font-size: 12.5px;
  text-align: center;
}

.grid-empty strong {
  color: rgba(255, 255, 255, 0.78);
  font-size: 14px;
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
  .video-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px;
  }
}
</style>
