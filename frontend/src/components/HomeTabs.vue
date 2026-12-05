<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { CalendarDays, CalendarRange, Flame, Sparkles, Users } from '@lucide/vue'
import { useUiStore, type HomeTab } from '@/stores/ui'
import type { HotBoard } from '@/api/types'

const ui = useUiStore()
const route = useRoute()

interface NavItem {
  key: string
  label: string
  icon: typeof Flame
  tab?: HomeTab
  board?: HotBoard
}

const tabs: NavItem[] = [
  { key: 'recommend', label: '推荐', icon: Sparkles, tab: 'recommend' },
  { key: 'hot-realtime', label: '实时', icon: Flame, board: 'realtime' },
  { key: 'hot-daily', label: '日榜', icon: CalendarDays, board: 'daily' },
  { key: 'hot-weekly', label: '周榜', icon: CalendarRange, board: 'weekly' },
  { key: 'following', label: '关注', icon: Users, tab: 'following' },
]

const isHome = computed(() => route.name === 'home')

function isActive(item: NavItem): boolean {
  if (!isHome.value) return false
  if (item.board) return ui.homeTab === 'hot' && ui.hotBoard === item.board
  return ui.homeTab === item.tab
}

function select(item: NavItem): void {
  if (item.board) {
    ui.setHomeTab('hot')
    ui.setHotBoard(item.board)
    return
  }
  if (item.tab) ui.setHomeTab(item.tab)
}
</script>

<template>
  <nav class="home-tabs" :class="{ 'home-tabs--compact': !isHome }" aria-label="内容分类">
    <button
      v-for="tab in tabs"
      :key="tab.key"
      type="button"
      class="home-tabs__item"
      :class="{ 'is-active': isActive(tab) }"
      @click="select(tab)"
    >
      <component :is="tab.icon" :size="16" :stroke-width="2.2" />
      <span>{{ tab.label }}</span>
      <i class="home-tabs__indicator" />
    </button>
  </nav>
</template>

<style scoped>
.home-tabs {
  display: flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 5px;
  border-radius: 999px;
  background: rgba(14, 14, 20, 0.55);
  border: 1px solid rgba(255, 255, 255, 0.08);
  backdrop-filter: blur(18px);
  -webkit-backdrop-filter: blur(18px);
  box-shadow: 0 12px 40px rgba(0, 0, 0, 0.24);
}

.home-tabs__item {
  position: relative;
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: 6px;
  height: 38px;
  padding: 0 16px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: rgba(255, 255, 255, 0.62);
  font: inherit;
  font-size: 14px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition:
    color 180ms ease,
    background 180ms ease;
}

.home-tabs__item:hover {
  color: #fff;
  background: rgba(255, 255, 255, 0.06);
}

.home-tabs__item.is-active {
  color: #fff;
  background: rgba(255, 255, 255, 0.1);
}

.home-tabs__indicator {
  position: absolute;
  left: 50%;
  bottom: 4px;
  width: 16px;
  height: 3px;
  border-radius: 999px;
  background: linear-gradient(90deg, #25f4ee, #fe2c55);
  transform: translateX(-50%) scaleX(0);
  transform-origin: center;
  transition: transform 220ms cubic-bezier(0.2, 0.8, 0.2, 1);
  box-shadow: 0 0 12px rgba(254, 44, 85, 0.7);
}

.home-tabs__item.is-active .home-tabs__indicator {
  transform: translateX(-50%) scaleX(1);
}

.home-tabs--compact .home-tabs__item {
  height: 34px;
  padding: 0 12px;
  font-size: 13px;
}

@media (max-width: 720px) {
  .home-tabs {
    gap: 2px;
    padding: 4px;
  }
  .home-tabs__item {
    height: 34px;
    padding: 0 8px;
    font-size: 12px;
  }
  .home-tabs__item svg {
    display: none;
  }
}
</style>
