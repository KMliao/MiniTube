<script setup lang="ts">
import { computed, ref } from 'vue'
import { Play, Clock3 } from '@lucide/vue'
import Avatar from '@/components/Avatar.vue'
import { coverUrl } from '@/lib/media'
import { formatRelativeTime, statusLabel } from '@/lib/format'
import { userViewOf } from '@/lib/userProfile'
import { useAuthStore } from '@/stores/auth'
import type { VideoLite } from '@/api/types'

const props = defineProps<{ video: VideoLite }>()
const auth = useAuthStore()

const failed = ref(false)
const cover = computed(() => coverUrl(props.video.id))
const fallbackText = computed(() =>
  props.video.status === 'ready' ? '封面暂时不可用' : statusLabel(props.video.status),
)
const author = computed(() => {
  const own = auth.user?.id === props.video.user_id ? auth.user.username : undefined
  return userViewOf(props.video.user_id, own)
})
const ready = computed(() => props.video.status === 'ready')
</script>

<template>
  <RouterLink :to="`/videos/${video.id}`" class="video-card">
    <div class="video-card__cover">
      <img v-if="!failed" :src="cover" :alt="video.title" loading="lazy" @error="failed = true" />
      <div v-if="failed" class="video-card__fallback">
        <Play :size="26" :stroke-width="1.6" />
        <span>{{ fallbackText }}</span>
      </div>
      <div class="video-card__shade" />
      <span v-if="!ready" class="video-card__status is-warn">{{ statusLabel(video.status) }}</span>
      <span class="video-card__play"><Play :size="16" fill="currentColor" /></span>
    </div>

    <div class="video-card__body">
      <h3>{{ video.title }}</h3>
      <div class="video-card__meta">
        <Avatar :user-id="video.user_id" :username="author.username" :size="22" />
        <span class="video-card__author">{{ author.username }}</span>
        <span class="video-card__dot">·</span>
        <Clock3 :size="11" />
        <span>{{ formatRelativeTime(video.created_at) }}</span>
      </div>
      <p v-if="video.description" class="video-card__desc">{{ video.description }}</p>
    </div>
  </RouterLink>
</template>

<style scoped>
.video-card {
  display: block;
  border-radius: 14px;
  overflow: hidden;
  background: rgba(255, 255, 255, 0.035);
  border: 1px solid rgba(255, 255, 255, 0.07);
  color: inherit;
  text-decoration: none;
  transition:
    transform 200ms ease,
    border-color 200ms ease,
    background 200ms ease;
}

.video-card:hover {
  transform: translateY(-3px);
  border-color: rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.06);
}

.video-card__cover {
  position: relative;
  aspect-ratio: 3 / 4;
  background: #111118;
  overflow: hidden;
}

.video-card__cover img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  transition: transform 400ms cubic-bezier(0.2, 0.8, 0.2, 1);
}

.video-card:hover .video-card__cover img {
  transform: scale(1.04);
}

.video-card__fallback {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: rgba(255, 255, 255, 0.36);
  font-size: 11px;
  background:
    radial-gradient(circle at 50% 20%, rgba(254, 44, 85, 0.16), transparent 60%),
    linear-gradient(160deg, #191922, #0b0b10);
}

.video-card__shade {
  position: absolute;
  inset: 0;
  background: linear-gradient(180deg, rgba(0, 0, 0, 0.16), transparent 35%, rgba(0, 0, 0, 0.45));
  opacity: 0.7;
  transition: opacity 200ms ease;
}

.video-card:hover .video-card__shade {
  opacity: 1;
}

.video-card__status {
  position: absolute;
  top: 10px;
  left: 10px;
  padding: 3px 8px;
  border-radius: 999px;
  background: rgba(10, 10, 14, 0.55);
  border: 1px solid rgba(37, 244, 238, 0.24);
  color: #b8fffd;
  font-size: 10px;
  font-weight: 650;
  backdrop-filter: blur(8px);
}

.video-card__status.is-warn {
  border-color: rgba(255, 191, 98, 0.3);
  color: #ffd79a;
}

.video-card__play {
  position: absolute;
  right: 10px;
  bottom: 10px;
  width: 30px;
  height: 30px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: rgba(10, 10, 14, 0.55);
  color: #fff;
  backdrop-filter: blur(8px);
  transform: scale(0.86);
  opacity: 0;
  transition:
    opacity 180ms ease,
    transform 180ms ease;
}

.video-card:hover .video-card__play {
  opacity: 1;
  transform: scale(1);
}

.video-card__body {
  padding: 11px 12px 13px;
}

.video-card__body h3 {
  margin: 0;
  font-size: 13.5px;
  font-weight: 650;
  line-height: 1.45;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.video-card__meta {
  display: flex;
  align-items: center;
  gap: 5px;
  margin-top: 9px;
  color: rgba(255, 255, 255, 0.4);
  font-size: 10.5px;
  white-space: nowrap;
  overflow: hidden;
}

.video-card__author {
  max-width: 90px;
  overflow: hidden;
  text-overflow: ellipsis;
}

.video-card__dot {
  opacity: 0.5;
}

.video-card__desc {
  margin: 8px 0 0;
  color: rgba(255, 255, 255, 0.42);
  font-size: 11.5px;
  line-height: 1.55;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  min-height: 0;
}
</style>
