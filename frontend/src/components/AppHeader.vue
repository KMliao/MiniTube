<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ChevronDown, ListTodo, LogOut, Upload, UserRound } from '@lucide/vue'
import Avatar from '@/components/Avatar.vue'
import HomeTabs from '@/components/HomeTabs.vue'
import { useAuthStore } from '@/stores/auth'
import { useUiStore } from '@/stores/ui'
import { toast } from '@/composables/useToast'

const auth = useAuthStore()
const ui = useUiStore()
const route = useRoute()
const router = useRouter()

const menuOpen = ref(false)
const menuRoot = ref<HTMLElement | null>(null)

const isHome = computed(() => route.name === 'home')
const onUploadPage = computed(() => route.name === 'upload')
const onTasksPage = computed(() => route.name === 'tasks')
const commentsOpen = computed(() => ui.commentsTarget !== null)

function closeMenu(): void {
  menuOpen.value = false
}

function onDocumentClick(event: MouseEvent): void {
  if (!menuOpen.value) return
  if (menuRoot.value && !menuRoot.value.contains(event.target as Node)) {
    closeMenu()
  }
}

function goLogin(): void {
  closeMenu()
  void router.push({ name: 'login', query: { redirect: route.fullPath } })
}

function goProfile(): void {
  closeMenu()
  void router.push('/me')
}

function goUpload(): void {
  closeMenu()
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后才能上传视频')
    return
  }
  void router.push('/upload')
}

function goTasks(): void {
  closeMenu()
  if (!auth.isAuthenticated()) {
    ui.requireLogin('登录后查看上传任务')
    return
  }
  void router.push('/tasks')
}

function logout(): void {
  closeMenu()
  auth.logout()
  toast('已退出登录', 'success')
  if (route.meta.requiresAuth) void router.push('/')
}

onMounted(() => {
  document.addEventListener('click', onDocumentClick)
})
onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
})
watch(
  () => route.fullPath,
  () => closeMenu(),
)
</script>

<template>
  <header class="app-header" :class="{ 'app-header--solid': !isHome }">
    <div class="app-header__inner">
      <div class="app-header__left">
        <RouterLink to="/" class="brand" aria-label="MiniTube 首页">
          <span class="brand__mark">
            <span class="brand__play" />
          </span>
          <span class="brand__name">MiniTube</span>
        </RouterLink>
      </div>

      <div class="app-header__center">
        <HomeTabs v-if="isHome && !commentsOpen" />
      </div>

      <div class="app-header__right">
        <button
          v-if="auth.isAuthenticated()"
          type="button"
          class="header-action"
          :class="{ 'is-active': onTasksPage }"
          @click="goTasks"
        >
          <ListTodo :size="18" :stroke-width="2.1" />
          <span>任务</span>
        </button>
        <button
          type="button"
          class="header-action"
          :class="{ 'is-active': onUploadPage }"
          @click="goUpload"
        >
          <Upload :size="18" :stroke-width="2.1" />
          <span>发布</span>
        </button>

        <div v-if="auth.isAuthenticated()" ref="menuRoot" class="user-menu">
          <button
            type="button"
            class="user-menu__trigger"
            :aria-expanded="menuOpen"
            @click.stop="menuOpen = !menuOpen"
          >
            <Avatar :user-id="auth.user?.id ?? 0" :username="auth.user?.username" :size="34" />
            <span class="user-menu__name">{{ auth.user?.username ?? '我' }}</span>
            <ChevronDown :size="14" :class="{ 'is-open': menuOpen }" />
          </button>

          <Transition name="menu">
            <div v-if="menuOpen" class="user-menu__panel">
              <div class="user-menu__head">
                <strong>{{ auth.user?.username }}</strong>
              </div>
              <button type="button" class="user-menu__item" @click="goProfile">
                <UserRound :size="16" />
                我的主页
              </button>
              <button type="button" class="user-menu__item" @click="goTasks">
                <ListTodo :size="16" />
                上传任务
              </button>
              <button type="button" class="user-menu__item" @click="goUpload">
                <Upload :size="16" />
                发布视频
              </button>
              <div class="user-menu__divider" />
              <button type="button" class="user-menu__item is-danger" @click="logout">
                <LogOut :size="16" />
                退出登录
              </button>
            </div>
          </Transition>
        </div>

        <button v-else type="button" class="login-btn" @click="goLogin">登录</button>
      </div>
    </div>
  </header>
</template>

<style scoped>
.app-header {
  position: fixed;
  inset: 0 0 auto 0;
  z-index: 50;
  padding: 0 24px;
  background: linear-gradient(180deg, rgba(4, 4, 8, 0.82), rgba(4, 4, 8, 0));
  transition: background 220ms ease;
}

.app-header--solid {
  background: rgba(8, 8, 12, 0.86);
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
  backdrop-filter: blur(18px);
  -webkit-backdrop-filter: blur(18px);
}

.app-header__inner {
  height: 68px;
  max-width: 1720px;
  margin: 0 auto;
  display: grid;
  grid-template-columns: minmax(180px, 1fr) auto minmax(180px, 1fr);
  align-items: center;
  gap: 16px;
}

.app-header__left {
  display: flex;
  align-items: center;
}

.app-header__center {
  display: flex;
  justify-content: center;
}

.app-header__right {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
}

.brand {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  color: #fff;
  text-decoration: none;
}

.brand__mark {
  width: 34px;
  height: 34px;
  border-radius: 11px;
  display: grid;
  place-items: center;
  background:
    linear-gradient(135deg, rgba(37, 244, 238, 0.22), rgba(254, 44, 85, 0.22)),
    rgba(255, 255, 255, 0.04);
  border: 1px solid rgba(255, 255, 255, 0.12);
  box-shadow: 0 6px 22px rgba(254, 44, 85, 0.18);
}

.brand__play {
  width: 0;
  height: 0;
  margin-left: 3px;
  border-top: 7px solid transparent;
  border-bottom: 7px solid transparent;
  border-left: 11px solid #fff;
  filter: drop-shadow(0 0 8px rgba(37, 244, 238, 0.6));
}

.brand__name {
  font-size: 20px;
  font-weight: 800;
  letter-spacing: -0.03em;
  background: linear-gradient(92deg, #fff 12%, #ffd9e1 48%, #b8fffd 94%);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}

.header-action,
.login-btn {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  height: 38px;
  padding: 0 15px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.07);
  color: rgba(255, 255, 255, 0.88);
  font: inherit;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition:
    transform 160ms ease,
    background 160ms ease,
    border-color 160ms ease;
}

.header-action:hover,
.login-btn:hover {
  background: rgba(255, 255, 255, 0.12);
  border-color: rgba(255, 255, 255, 0.2);
  transform: translateY(-1px);
}

.header-action.is-active {
  border-color: rgba(254, 44, 85, 0.45);
  background: rgba(254, 44, 85, 0.14);
  color: #ffd7df;
}

.login-btn {
  background: linear-gradient(135deg, #fe2c55, #ff5d7d);
  border-color: transparent;
  color: #fff;
  box-shadow: 0 8px 24px rgba(254, 44, 85, 0.28);
}

.login-btn:hover {
  background: linear-gradient(135deg, #ff3d63, #ff6b88);
}

.user-menu {
  position: relative;
}

.user-menu__trigger {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  height: 42px;
  padding: 0 10px 0 4px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(255, 255, 255, 0.06);
  color: rgba(255, 255, 255, 0.86);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}

.user-menu__trigger:hover {
  background: rgba(255, 255, 255, 0.1);
}

.user-menu__name {
  max-width: 110px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.user-menu__trigger svg {
  transition: transform 180ms ease;
  opacity: 0.6;
}

.user-menu__trigger svg.is-open {
  transform: rotate(180deg);
}

.user-menu__panel {
  position: absolute;
  top: calc(100% + 10px);
  right: 0;
  width: 220px;
  padding: 8px;
  border-radius: 16px;
  background: rgba(18, 18, 26, 0.94);
  border: 1px solid rgba(255, 255, 255, 0.1);
  box-shadow: 0 24px 70px rgba(0, 0, 0, 0.48);
  backdrop-filter: blur(22px);
  -webkit-backdrop-filter: blur(22px);
}

.user-menu__head {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 10px 10px 12px;
}

.user-menu__head strong {
  font-size: 14px;
}

.user-menu__head span {
  color: rgba(255, 255, 255, 0.45);
  font-size: 12px;
}

.user-menu__item {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: rgba(255, 255, 255, 0.82);
  font: inherit;
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}

.user-menu__item:hover {
  background: rgba(255, 255, 255, 0.08);
}

.user-menu__item.is-danger {
  color: #ff8a9e;
}

.user-menu__divider {
  height: 1px;
  margin: 6px 8px;
  background: rgba(255, 255, 255, 0.08);
}

.menu-enter-active,
.menu-leave-active {
  transition:
    opacity 160ms ease,
    transform 160ms ease;
}
.menu-enter-from,
.menu-leave-to {
  opacity: 0;
  transform: translateY(-6px) scale(0.98);
}

@media (max-width: 1100px) {
  .app-header__inner {
    grid-template-columns: auto 1fr auto;
  }
  .user-menu__name {
    display: none;
  }
}

@media (max-width: 720px) {
  .app-header {
    padding: 0 12px;
  }
  .app-header__inner {
    height: 58px;
    gap: 8px;
  }
  .brand__name {
    display: none;
  }
  .brand__mark {
    width: 32px;
    height: 32px;
  }
  .header-action span {
    display: none;
  }
  .header-action {
    width: 38px;
    padding: 0;
    justify-content: center;
  }
}
</style>
