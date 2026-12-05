<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { LogIn, X } from '@lucide/vue'
import { useUiStore } from '@/stores/ui'

const ui = useUiStore()
const route = useRoute()
const router = useRouter()

const open = computed(() => ui.loginPrompt !== null)

function close(): void {
  ui.closeLoginPrompt()
}

function goLogin(): void {
  const message = ui.loginPrompt
  close()
  void router.push({
    name: 'login',
    query: { redirect: route.fullPath, hint: message ?? undefined },
  })
}

function goRegister(): void {
  close()
  void router.push({
    name: 'register',
    query: { redirect: route.fullPath },
  })
}
</script>

<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="open" class="modal-layer" @click.self="close">
        <div class="auth-modal" role="dialog" aria-modal="true" aria-label="登录提示">
          <button type="button" class="auth-modal__close" aria-label="关闭" @click="close">
            <X :size="17" />
          </button>

          <div class="auth-modal__icon">
            <LogIn :size="26" />
          </div>
          <h3>登录后继续</h3>
          <p>{{ ui.loginPrompt }}</p>

          <div class="auth-modal__actions">
            <button type="button" class="btn btn--primary" @click="goLogin">去登录</button>
            <button type="button" class="btn btn--ghost" @click="goRegister">注册新账号</button>
          </div>

        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.modal-layer {
  position: fixed;
  inset: 0;
  z-index: 100;
  display: grid;
  place-items: center;
  padding: 20px;
  background: rgba(0, 0, 0, 0.62);
  backdrop-filter: blur(6px);
  -webkit-backdrop-filter: blur(6px);
}

.auth-modal {
  position: relative;
  width: min(380px, 100%);
  padding: 34px 28px 26px;
  border-radius: 22px;
  background:
    radial-gradient(circle at 50% 0%, rgba(254, 44, 85, 0.16), transparent 55%),
    linear-gradient(180deg, rgba(28, 28, 38, 0.98), rgba(14, 14, 20, 0.99));
  border: 1px solid rgba(255, 255, 255, 0.1);
  box-shadow: 0 30px 100px rgba(0, 0, 0, 0.55);
  text-align: center;
}

.auth-modal__close {
  position: absolute;
  top: 14px;
  right: 14px;
  width: 30px;
  height: 30px;
  display: grid;
  place-items: center;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: rgba(255, 255, 255, 0.45);
  cursor: pointer;
}

.auth-modal__close:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #fff;
}

.auth-modal__icon {
  width: 58px;
  height: 58px;
  margin: 0 auto 14px;
  display: grid;
  place-items: center;
  border-radius: 18px;
  background: linear-gradient(135deg, rgba(37, 244, 238, 0.18), rgba(254, 44, 85, 0.2));
  border: 1px solid rgba(255, 255, 255, 0.12);
  color: #fff;
}

.auth-modal h3 {
  margin: 0;
  font-size: 20px;
  letter-spacing: -0.02em;
}

.auth-modal p {
  margin: 9px 0 0;
  color: rgba(255, 255, 255, 0.58);
  font-size: 13px;
  line-height: 1.65;
}

.auth-modal__actions {
  display: grid;
  gap: 9px;
  margin-top: 22px;
}

.btn {
  height: 44px;
  border-radius: 11px;
  border: 1px solid transparent;
  font: inherit;
  font-size: 14px;
  font-weight: 650;
  cursor: pointer;
}

.btn--primary {
  background: linear-gradient(135deg, #fe2c55, #ff5d7d);
  color: #fff;
  box-shadow: 0 10px 30px rgba(254, 44, 85, 0.28);
}

.btn--primary:hover {
  filter: brightness(1.06);
}

.btn--ghost {
  background: rgba(255, 255, 255, 0.055);
  border-color: rgba(255, 255, 255, 0.1);
  color: rgba(255, 255, 255, 0.8);
}

.btn--ghost:hover {
  background: rgba(255, 255, 255, 0.09);
}

.modal-enter-active,
.modal-leave-active {
  transition: opacity 200ms ease;
}
.modal-enter-active .auth-modal,
.modal-leave-active .auth-modal {
  transition: transform 220ms cubic-bezier(0.2, 0.8, 0.2, 1);
}
.modal-enter-from,
.modal-leave-to {
  opacity: 0;
}
.modal-enter-from .auth-modal,
.modal-leave-to .auth-modal {
  transform: translateY(12px) scale(0.97);
}
</style>
