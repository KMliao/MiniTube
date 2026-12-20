<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import AppHeader from '@/components/AppHeader.vue'
import CommentsDrawer from '@/components/CommentsDrawer.vue'
import LoginPromptModal from '@/components/LoginPromptModal.vue'
import ToastHost from '@/components/ToastHost.vue'
import { useAuthStore } from '@/stores/auth'
import { useInteractionStore } from '@/stores/interactions'
import { useUiStore } from '@/stores/ui'
import { toast } from '@/composables/useToast'

const auth = useAuthStore()
const interactions = useInteractionStore()
const ui = useUiStore()
const route = useRoute()

const plain = computed(() => route.meta.plain === true)

function onAuthExpired(): void {
  if (!auth.token) return
  if (!auth.bootstrapped && import.meta.env.VITE_DEMO_AUTO_LOGIN === 'true') return
  auth.logout()
  toast('登录状态已失效，请重新登录', 'error')
  ui.requireLogin('登录状态已失效，请重新登录')
}

watch(
  () => auth.user?.id,
  (id) => {
    interactions.loadForUser(id ?? null)
  },
  { immediate: true },
)

onMounted(async () => {
  window.addEventListener('minitube:auth-expired', onAuthExpired)
  // 有本地 token 时刷新用户；演示环境没有 token 时自动登录 demo。
  await auth.bootstrap()
})

onBeforeUnmount(() => {
  window.removeEventListener('minitube:auth-expired', onAuthExpired)
})
</script>

<template>
  <div class="app-shell" :class="{ 'app-shell--plain': plain }">
    <AppHeader v-if="!plain" />

    <main class="app-main">
      <RouterView v-slot="{ Component }">
        <Transition name="page" mode="out-in">
          <component :is="Component" :key="route.fullPath" />
        </Transition>
      </RouterView>
    </main>

    <CommentsDrawer />
    <LoginPromptModal />
    <ToastHost />
  </div>
</template>

<style scoped>
.app-shell {
  min-height: 100dvh;
}

.app-main {
  min-height: 100dvh;
}

.page-enter-active,
.page-leave-active {
  transition: opacity 180ms ease;
}

.page-enter-from,
.page-leave-to {
  opacity: 0;
}
</style>
