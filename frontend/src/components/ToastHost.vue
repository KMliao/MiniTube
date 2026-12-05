<script setup lang="ts">
import { AlertCircle, CheckCircle2, Info, X } from '@lucide/vue'
import { useToast } from '@/composables/useToast'

const { items, remove } = useToast()
</script>

<template>
  <Teleport to="body">
    <div class="toast-host" aria-live="polite">
      <TransitionGroup name="toast">
        <div v-for="item in items" :key="item.id" class="toast" :class="`toast--${item.type}`">
          <CheckCircle2 v-if="item.type === 'success'" :size="16" />
          <AlertCircle v-else-if="item.type === 'error'" :size="16" />
          <Info v-else :size="16" />
          <span>{{ item.message }}</span>
          <button type="button" aria-label="关闭提示" @click="remove(item.id)">
            <X :size="13" />
          </button>
        </div>
      </TransitionGroup>
    </div>
  </Teleport>
</template>

<style scoped>
.toast-host {
  position: fixed;
  top: 84px;
  left: 50%;
  z-index: 120;
  transform: translateX(-50%);
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  pointer-events: none;
}

.toast {
  display: flex;
  align-items: center;
  gap: 9px;
  max-width: min(460px, 88vw);
  padding: 10px 12px 10px 14px;
  border-radius: 12px;
  background: rgba(22, 22, 30, 0.94);
  border: 1px solid rgba(255, 255, 255, 0.1);
  color: rgba(255, 255, 255, 0.86);
  font-size: 13px;
  box-shadow: 0 16px 50px rgba(0, 0, 0, 0.4);
  backdrop-filter: blur(18px);
  pointer-events: auto;
}

.toast--success {
  border-color: rgba(37, 244, 238, 0.24);
  color: #b8fffd;
}

.toast--error {
  border-color: rgba(254, 44, 85, 0.3);
  color: #ffb3c0;
}

.toast button {
  display: grid;
  place-items: center;
  padding: 2px;
  border: 0;
  background: transparent;
  color: inherit;
  opacity: 0.55;
  cursor: pointer;
}

.toast button:hover {
  opacity: 1;
}

.toast-enter-active,
.toast-leave-active {
  transition:
    opacity 200ms ease,
    transform 200ms ease;
}

.toast-enter-from,
.toast-leave-to {
  opacity: 0;
  transform: translateY(-8px) scale(0.97);
}
</style>
