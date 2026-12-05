<script setup lang="ts">
import { ArrowLeft, Compass } from '@lucide/vue'
</script>

<template>
  <div class="not-found page">
    <div class="not-found__orb not-found__orb--a" />
    <div class="not-found__orb not-found__orb--b" />

    <div class="not-found__content">
      <span class="not-found__code">404</span>
      <span class="page-eyebrow">LOST IN THE FEED</span>
      <h1>这一页滑出去了</h1>
      <p>链接可能已经失效，或者你访问的页面还没被实现。</p>

      <div class="not-found__actions">
        <RouterLink to="/" class="primary-btn">
          <ArrowLeft :size="15" />
          回到首页
        </RouterLink>
        <button type="button" class="ghost-btn" @click="$router.back()">
          <Compass :size="15" />
          返回上一页
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.not-found {
  position: relative;
  display: grid;
  place-items: center;
  overflow: hidden;
}

.not-found__orb {
  position: absolute;
  border-radius: 50%;
  filter: blur(100px);
  pointer-events: none;
}

.not-found__orb--a {
  width: 520px;
  height: 520px;
  left: -140px;
  top: 12%;
  background: rgba(254, 44, 85, 0.2);
}

.not-found__orb--b {
  width: 460px;
  height: 460px;
  right: -120px;
  bottom: 6%;
  background: rgba(37, 244, 238, 0.14);
}

.not-found__content {
  position: relative;
  width: min(460px, 100%);
  padding: 40px 30px;
  border-radius: 26px;
  border: 1px solid rgba(255, 255, 255, 0.09);
  background: rgba(18, 18, 25, 0.66);
  backdrop-filter: blur(20px);
  text-align: center;
}

.not-found__code {
  display: block;
  margin-bottom: 6px;
  font-size: clamp(74px, 12vw, 120px);
  font-weight: 850;
  line-height: 0.9;
  letter-spacing: -0.08em;
  background: linear-gradient(135deg, #25f4ee, #fe2c55 58%, #ff8e5c);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}

.not-found__content h1 {
  margin: 8px 0 0;
  font-size: 24px;
  letter-spacing: -0.03em;
}

.not-found__content p {
  margin: 10px 0 0;
  color: rgba(255, 255, 255, 0.46);
  font-size: 12.5px;
  line-height: 1.7;
}

.not-found__actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 9px;
  margin-top: 22px;
}
</style>
