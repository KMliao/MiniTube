<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  Compass,
  Flame,
  Home,
  ListTodo,
  LogIn,
  LogOut,
  Upload,
  UserRound,
  Users,
} from '@lucide/vue'
import Avatar from '@/components/Avatar.vue'
import { useAuthStore } from '@/stores/auth'
import { useUiStore, type HomeTab } from '@/stores/ui'
import { toast } from '@/composables/useToast'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const ui = useUiStore()

const items = [
  { key: 'home', label: '首页', icon: Home, tab: 'recommend' as HomeTab },
  { key: 'hot', label: '热榜', icon: Flame, tab: 'hot' as HomeTab },
  { key: 'following', label: '关注', icon: Users, tab: 'following' as HomeTab },
  { key: 'upload', label: '发布', icon: Upload, path: '/upload' },
  { key: 'tasks', label: '任务', icon: ListTodo, path: '/tasks' },
  { key: 'me', label: '我的', icon: UserRound, path: '/me' },
]

function isActive(key: string): boolean {
  if (key === 'home') return route.name === 'home'
  if (key === 'hot' || key === 'following') return route.name === 'home' && ui.homeTab === key
  if (key === 'upload') return route.name === 'upload'
  if (key === 'tasks') return route.name === 'tasks'
  if (key === 'me') return route.name === 'profile'
  return false
}

function go(item: (typeof items)[number]): void {
  if (item.tab) {
    ui.setHomeTab(item.tab)
    if (route.name !== 'home') void router.push('/')
    return
  }
  if (item.key === 'upload' && !auth.isAuthenticated()) {
    ui.requireLogin('登录后才能上传视频')
    return
  }
  if (item.key === 'me' && !auth.isAuthenticated()) {
    ui.requireLogin('登录后查看个人主页')
    return
  }
  if (item.key === 'tasks' && !auth.isAuthenticated()) {
    ui.requireLogin('登录后查看上传任务')
    return
  }
  if (item.path) void router.push(item.path)
}

function goLogin(): void {
  void router.push({ name: 'login', query: { redirect: route.fullPath } })
}

function logout(): void {
  auth.logout()
  toast('已退出登录', 'success')
  if (route.meta.requiresAuth) void router.push('/')
}

const me = computed(() => auth.user)
</script>

<template>
  <aside class="side-nav" aria-label="主导航">
    <div class="side-nav__stack">
      <button
        v-for="item in items"
        :key="item.key"
        type="button"
        class="side-nav__item"
        :class="{ 'is-active': isActive(item.key) }"
        :title="item.label"
        @click="go(item)"
      >
        <span class="side-nav__icon"><component :is="item.icon" :size="20" :stroke-width="2" /></span>
        <span class="side-nav__label">{{ item.label }}</span>
      </button>
    </div>

    <div class="side-nav__bottom">
      <RouterLink to="/" class="side-nav__discover" title="发现">
        <Compass :size="18" />
      </RouterLink>
      <button
        v-if="auth.isAuthenticated()"
        type="button"
        class="side-nav__avatar"
        title="退出登录"
        @click="logout"
      >
        <Avatar :user-id="me?.id ?? 0" :username="me?.username" :size="34" />
        <span class="side-nav__logout"><LogOut :size="12" /></span>
      </button>
      <button v-else type="button" class="side-nav__login" title="登录" @click="goLogin">
        <LogIn :size="18" />
      </button>
    </div>
  </aside>
</template>

<style scoped>
.side-nav {
  position: fixed;
  left: 18px;
  top: 50%;
  z-index: 40;
  transform: translateY(-50%);
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 18px;
  padding: 14px 9px;
  border-radius: 22px;
  background: rgba(12, 12, 18, 0.58);
  border: 1px solid rgba(255, 255, 255, 0.07);
  backdrop-filter: blur(20px);
  -webkit-backdrop-filter: blur(20px);
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.26);
}

.side-nav__stack {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.side-nav__item {
  position: relative;
  width: 52px;
  height: 52px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  border: 0;
  border-radius: 14px;
  background: transparent;
  color: rgba(255, 255, 255, 0.5);
  font: inherit;
  cursor: pointer;
  transition:
    color 170ms ease,
    background 170ms ease;
}

.side-nav__item:hover {
  color: #fff;
  background: rgba(255, 255, 255, 0.07);
}

.side-nav__item.is-active {
  color: #fff;
  background: linear-gradient(135deg, rgba(254, 44, 85, 0.22), rgba(37, 244, 238, 0.12));
  box-shadow: inset 0 0 0 1px rgba(254, 44, 85, 0.28);
}

.side-nav__item.is-active::before {
  content: '';
  position: absolute;
  left: -9px;
  top: 15px;
  bottom: 15px;
  width: 3px;
  border-radius: 999px;
  background: linear-gradient(180deg, #25f4ee, #fe2c55);
  box-shadow: 0 0 12px rgba(254, 44, 85, 0.7);
}

.side-nav__icon {
  display: grid;
  place-items: center;
}

.side-nav__label {
  font-size: 9px;
  font-weight: 600;
  letter-spacing: 0.04em;
}

.side-nav__bottom {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
  padding-top: 14px;
  border-top: 1px solid rgba(255, 255, 255, 0.07);
}

.side-nav__discover,
.side-nav__login {
  width: 36px;
  height: 36px;
  display: grid;
  place-items: center;
  border-radius: 10px;
  border: 0;
  background: rgba(255, 255, 255, 0.06);
  color: rgba(255, 255, 255, 0.62);
  cursor: pointer;
  text-decoration: none;
}

.side-nav__discover:hover,
.side-nav__login:hover {
  background: rgba(255, 255, 255, 0.12);
  color: #fff;
}

.side-nav__avatar {
  position: relative;
  padding: 0;
  border: 0;
  background: transparent;
  cursor: pointer;
}

.side-nav__logout {
  position: absolute;
  right: -4px;
  bottom: -4px;
  width: 16px;
  height: 16px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: #22222c;
  border: 1px solid rgba(255, 255, 255, 0.18);
  color: #ff8a9e;
  opacity: 0;
  transition: opacity 160ms ease;
}

.side-nav__avatar:hover .side-nav__logout {
  opacity: 1;
}

@media (max-width: 1180px) {
  .side-nav {
    display: none;
  }
}
</style>
