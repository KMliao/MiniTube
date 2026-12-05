<script setup lang="ts">
import { computed, onBeforeUnmount, watch } from 'vue'
import { ArrowUpRight, X } from '@lucide/vue'
import CommentPanel from '@/components/CommentPanel.vue'
import { useUiStore } from '@/stores/ui'

const ui = useUiStore()
const open = computed(() => ui.commentsTarget !== null)

watch(
  open,
  (value) => {
    document.body.style.overflow = value ? 'hidden' : ''
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  document.body.style.overflow = ''
})
</script>

<template>
  <Teleport to="body">
    <Transition name="drawer">
      <div v-if="open && ui.commentsTarget" class="comments-layer">
        <div class="comments-layer__scrim" @click="ui.closeComments()" />
        <aside class="comments-drawer" role="dialog" aria-label="评论">
          <header class="comments-drawer__head">
            <div class="comments-drawer__title">
              <span class="comments-drawer__eyebrow">COMMENTS</span>
              <strong>{{ ui.commentsTarget.title }}</strong>
            </div>
            <div class="comments-drawer__actions">
              <RouterLink
                class="icon-btn"
                :to="`/videos/${ui.commentsTarget.id}`"
                title="打开视频详情"
                @click="ui.closeComments()"
              >
                <ArrowUpRight :size="17" />
              </RouterLink>
              <button type="button" class="icon-btn" title="关闭" @click="ui.closeComments()">
                <X :size="18" />
              </button>
            </div>
          </header>

          <CommentPanel :video-id="ui.commentsTarget.id" />
        </aside>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.comments-layer {
  position: fixed;
  inset: 0;
  z-index: 80;
  display: flex;
  justify-content: flex-end;
}

.comments-layer__scrim {
  position: absolute;
  inset: 0;
  background: rgba(0, 0, 0, 0.42);
  backdrop-filter: blur(3px);
  -webkit-backdrop-filter: blur(3px);
}

.comments-drawer {
  position: relative;
  width: min(420px, 100vw);
  height: 100dvh;
  display: flex;
  flex-direction: column;
  background:
    linear-gradient(180deg, rgba(22, 22, 30, 0.98), rgba(10, 10, 15, 0.99)),
    #0d0d13;
  border-left: 1px solid rgba(255, 255, 255, 0.08);
  box-shadow: -30px 0 80px rgba(0, 0, 0, 0.45);
}

.comments-drawer__head {
  flex: 0 0 auto;
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  padding: 20px 18px 14px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
}

.comments-drawer__title {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.comments-drawer__eyebrow {
  color: rgba(37, 244, 238, 0.62);
  font-size: 9px;
  font-weight: 700;
  letter-spacing: 0.22em;
}

.comments-drawer__title strong {
  color: #fff;
  font-size: 15px;
  font-weight: 700;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.comments-drawer__actions {
  display: flex;
  gap: 6px;
}

.icon-btn {
  width: 32px;
  height: 32px;
  display: grid;
  place-items: center;
  border: 1px solid rgba(255, 255, 255, 0.08);
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.04);
  color: rgba(255, 255, 255, 0.64);
  text-decoration: none;
  cursor: pointer;
}

.icon-btn:hover {
  color: #fff;
  background: rgba(255, 255, 255, 0.1);
}

.drawer-enter-active,
.drawer-leave-active {
  transition: opacity 220ms ease;
}

.drawer-enter-active .comments-drawer,
.drawer-leave-active .comments-drawer {
  transition: transform 280ms cubic-bezier(0.2, 0.8, 0.2, 1);
}

.drawer-enter-from,
.drawer-leave-to {
  opacity: 0;
}

.drawer-enter-from .comments-drawer,
.drawer-leave-to .comments-drawer {
  transform: translateX(100%);
}

@media (max-width: 560px) {
  .comments-drawer {
    width: 100vw;
  }
}
</style>
