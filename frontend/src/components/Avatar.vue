<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import { UserRound } from '@lucide/vue'
import { ensureUserProfile, userViewOf } from '@/lib/userProfile'

const props = withDefaults(
  defineProps<{
    userId: number
    username?: string
    size?: number
    ring?: boolean
  }>(),
  { username: '', size: 44, ring: false },
)

const knownName = computed(() => {
  const name = props.username.trim()
  // 占位名不应覆盖缓存里的真实用户名。
  return name && !name.startsWith('用户 #') ? name : undefined
})
const profile = computed(() => userViewOf(props.userId, knownName.value))
const sizeStyle = computed(() => ({
  width: `${props.size}px`,
  height: `${props.size}px`,
  fontSize: `${Math.round(props.size * 0.4)}px`,
}))
const hue = computed(() => (props.userId * 47) % 360)
const background = computed(
  () =>
    `linear-gradient(135deg, hsl(${hue.value} 72% 48%), hsl(${(hue.value + 52) % 360} 68% 34%))`,
)
const initial = computed(() => {
  const name = profile.value.username
  if (!name || name.startsWith('用户 #')) return ''
  return name.slice(0, 1).toUpperCase()
})

onMounted(() => {
  void ensureUserProfile(props.userId)
})
watch(
  () => props.userId,
  (id) => {
    void ensureUserProfile(id)
  },
)
</script>

<template>
  <span
    class="avatar"
    :class="{ 'avatar--ring': ring }"
    :style="[sizeStyle, { background }]"
    :title="profile.username"
  >
    <span v-if="initial" class="avatar__initial">{{ initial }}</span>
    <UserRound v-else :size="Math.round(size * 0.52)" :stroke-width="1.8" />
  </span>
</template>

<style scoped>
.avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  border-radius: 50%;
  overflow: hidden;
  color: rgba(255, 255, 255, 0.86);
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.16);
  user-select: none;
}

.avatar--ring {
  box-shadow:
    inset 0 0 0 1px rgba(255, 255, 255, 0.18),
    0 0 0 2px rgba(255, 255, 255, 0.88);
}

.avatar__initial {
  font-weight: 700;
  line-height: 1;
}
</style>
