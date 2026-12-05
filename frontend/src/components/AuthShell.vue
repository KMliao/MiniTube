<script setup lang="ts">
import { ArrowLeft, Play, Sparkles } from '@lucide/vue'
</script>

<template>
  <div class="auth-page">
    <section class="auth-visual">
      <div class="auth-visual__grid" />
      <div class="auth-visual__orb auth-visual__orb--a" />
      <div class="auth-visual__orb auth-visual__orb--b" />

      <RouterLink to="/" class="auth-brand">
        <span class="auth-brand__mark"><span class="auth-brand__play" /></span>
        <span class="auth-brand__name">MiniTube</span>
      </RouterLink>

      <div class="auth-visual__content">
        <span class="auth-visual__eyebrow">
          <Sparkles :size="12" />
          VIDEO · COMMUNITY · MOMENTS
        </span>
        <h1>
          记录美好生活，<br />
          <span>发现更多精彩</span>。
        </h1>
        <p>
          浏览喜欢的视频，关注感兴趣的创作者，也把你的日常分享给更多人。
        </p>

      </div>

      <div class="auth-floating">
        <div class="float-card float-card--a">
          <span class="float-card__tag">HOT</span>
          <div class="float-card__thumb"><Play :size="20" fill="currentColor" /></div>
          <div class="float-card__lines"><i /><i /></div>
        </div>
        <div class="float-card float-card--b">
          <span class="float-card__tag float-card__tag--cyan">FOR YOU</span>
          <div class="float-card__thumb float-card__thumb--cyan"><Play :size="20" fill="currentColor" /></div>
          <div class="float-card__lines"><i /><i /></div>
        </div>
      </div>

      <RouterLink to="/" class="auth-back">
        <ArrowLeft :size="15" />
        返回首页
      </RouterLink>
    </section>

    <section class="auth-form-side">
      <div class="auth-form-side__inner">
        <slot />
      </div>
    </section>
  </div>
</template>

<style scoped>
.auth-page {
  min-height: 100dvh;
  display: grid;
  grid-template-columns: minmax(0, 1.1fr) minmax(420px, 0.9fr);
  background: #08080c;
}

.auth-visual {
  position: relative;
  overflow: hidden;
  padding: 40px 48px;
  display: flex;
  flex-direction: column;
  border-right: 1px solid rgba(255, 255, 255, 0.07);
  background:
    radial-gradient(900px 620px at 15% 20%, rgba(254, 44, 85, 0.18), transparent 62%),
    radial-gradient(760px 540px at 90% 80%, rgba(37, 244, 238, 0.14), transparent 60%),
    linear-gradient(160deg, #101017, #08080c 74%);
}

.auth-visual__grid {
  position: absolute;
  inset: 0;
  background-image:
    linear-gradient(rgba(255, 255, 255, 0.035) 1px, transparent 1px),
    linear-gradient(90deg, rgba(255, 255, 255, 0.035) 1px, transparent 1px);
  background-size: 54px 54px;
  mask-image: radial-gradient(circle at 40% 36%, #000, transparent 74%);
  -webkit-mask-image: radial-gradient(circle at 40% 36%, #000, transparent 74%);
  pointer-events: none;
}

.auth-visual__orb {
  position: absolute;
  border-radius: 50%;
  filter: blur(100px);
  pointer-events: none;
}

.auth-visual__orb--a {
  width: 420px;
  height: 420px;
  left: -120px;
  top: 22%;
  background: rgba(254, 44, 85, 0.22);
}

.auth-visual__orb--b {
  width: 380px;
  height: 380px;
  right: -80px;
  bottom: 6%;
  background: rgba(37, 244, 238, 0.16);
}

.auth-brand {
  position: relative;
  z-index: 2;
  display: inline-flex;
  align-items: center;
  gap: 10px;
  width: fit-content;
  color: #fff;
  text-decoration: none;
}

.auth-brand__mark {
  width: 38px;
  height: 38px;
  display: grid;
  place-items: center;
  border-radius: 12px;
  background: linear-gradient(135deg, rgba(37, 244, 238, 0.18), rgba(254, 44, 85, 0.2));
  border: 1px solid rgba(255, 255, 255, 0.12);
}

.auth-brand__play {
  width: 0;
  height: 0;
  margin-left: 3px;
  border-top: 8px solid transparent;
  border-bottom: 8px solid transparent;
  border-left: 12px solid #fff;
}

.auth-brand__name {
  font-size: 22px;
  font-weight: 800;
  letter-spacing: -0.03em;
}

.auth-visual__content {
  position: relative;
  z-index: 2;
  width: min(520px, 100%);
  margin: auto 0;
  padding: 60px 0 140px;
}

.auth-visual__eyebrow {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 11px;
  border-radius: 999px;
  border: 1px solid rgba(37, 244, 238, 0.2);
  background: rgba(37, 244, 238, 0.06);
  color: rgba(184, 255, 253, 0.72);
  font-size: 9px;
  font-weight: 700;
  letter-spacing: 0.18em;
}

.auth-visual__content h1 {
  margin: 18px 0 0;
  font-size: clamp(36px, 4.4vw, 58px);
  line-height: 1.14;
  letter-spacing: -0.055em;
}

.auth-visual__content h1 span {
  background: linear-gradient(92deg, #25f4ee, #fe2c55 58%, #ff8e5c);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}

.auth-visual__content p {
  max-width: 430px;
  margin: 18px 0 0;
  color: rgba(255, 255, 255, 0.48);
  font-size: 13.5px;
  line-height: 1.85;
}

.auth-floating {
  position: absolute;
  right: 34px;
  bottom: 84px;
  z-index: 1;
  width: 230px;
  height: 210px;
  pointer-events: none;
}

.float-card {
  position: absolute;
  width: 118px;
  padding: 9px;
  border-radius: 14px;
  background: rgba(20, 20, 28, 0.72);
  border: 1px solid rgba(255, 255, 255, 0.1);
  backdrop-filter: blur(12px);
  box-shadow: 0 22px 60px rgba(0, 0, 0, 0.4);
}

.float-card--a {
  left: 0;
  top: 10px;
  transform: rotate(-6deg);
}

.float-card--b {
  right: 0;
  bottom: 0;
  transform: rotate(7deg);
}

.float-card__tag {
  display: inline-block;
  margin-bottom: 7px;
  padding: 2px 6px;
  border-radius: 999px;
  background: rgba(254, 44, 85, 0.14);
  color: #ff9aae;
  font-size: 7px;
  font-weight: 800;
  letter-spacing: 0.16em;
}

.float-card__tag--cyan {
  background: rgba(37, 244, 238, 0.12);
  color: #a9fffd;
}

.float-card__thumb {
  height: 84px;
  display: grid;
  place-items: center;
  border-radius: 9px;
  background:
    radial-gradient(circle at 50% 30%, rgba(254, 44, 85, 0.36), transparent 65%),
    #171720;
  color: rgba(255, 255, 255, 0.8);
}

.float-card__thumb--cyan {
  background:
    radial-gradient(circle at 50% 30%, rgba(37, 244, 238, 0.3), transparent 65%),
    #171720;
}

.float-card__lines {
  display: grid;
  gap: 5px;
  margin-top: 8px;
}

.float-card__lines i {
  display: block;
  height: 4px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.12);
}

.float-card__lines i:last-child {
  width: 64%;
  opacity: 0.6;
}

.auth-back {
  position: absolute;
  left: 48px;
  bottom: 36px;
  z-index: 2;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: rgba(255, 255, 255, 0.42);
  font-size: 11.5px;
  text-decoration: none;
}

.auth-back:hover {
  color: #fff;
}

.auth-form-side {
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 40px 28px;
  background:
    radial-gradient(600px 420px at 60% 20%, rgba(255, 255, 255, 0.03), transparent 70%),
    #0a0a0f;
}

.auth-form-side__inner {
  width: min(380px, 100%);
}

@media (max-width: 980px) {
  .auth-page {
    grid-template-columns: 1fr;
  }
  .auth-visual {
    display: none;
  }
  .auth-form-side {
    min-height: 100dvh;
    padding: 32px 18px;
  }
}
</style>
