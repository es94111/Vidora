<script setup lang="ts">
/**
 * HomePage — the public homepage: one screen, a lesson paused on a landscape.
 *
 * The headline, the way into the workspace and an illustration (bilingual
 * captions and the chapter bar of a pretend lesson) fit one window; there is
 * no product tour. static/home.html is the legacy shell of the same page: the
 * markup must stay identical (tests/vue/pages/home-page.test.ts compares the
 * two) and both use one stylesheet, static/home.css (home-page.css imports it).
 *
 * Behaviour hooks only:
 * - `#video=<uuid>` legacy deep links keep redirecting to the workspace with
 *   the hash appended verbatim via location.replace (homeRedirect.ts);
 * - usePointerScene lets the stage follow a mouse or pen; touch, reduced
 *   motion and script-less visitors keep the resting frame of the markup;
 * - the version/connection notice runs on useUpdateNotice and never clears
 *   the screen by itself (§1.4.6 斷線不清畫面);
 * - theme switching is ThemeToggle/useTheme; the pre-paint boot stays
 *   theme-boot's job (X17).
 */
import { ref } from "vue";
import ThemeToggle from "../components/ThemeToggle.vue";
import UpdateNoticeBanner from "../components/UpdateNoticeBanner.vue";
import HomeScene from "../features/home/HomeScene.vue";
import { applyLegacyVideoRedirect } from "../features/home/homeRedirect";
import { usePointerScene } from "../features/home/usePointerScene";

if (typeof window !== "undefined") applyLegacyVideoRedirect(window.location);

const stage = ref<HTMLElement | null>(null);
usePointerScene(stage);
</script>

<template>
  <div class="home-page">
    <svg class="icon-sprite" aria-hidden="true" focusable="false">
      <symbol id="home-arrow" viewBox="0 0 24 24"><path d="M5 12h14m-6-6 6 6-6 6"/></symbol>
      <symbol id="home-sparkles" viewBox="0 0 24 24"><path d="m10 3 2.4 6.6L19 12l-6.6 2.4L10 21l-2.4-6.6L1 12l6.6-2.4ZM20 3v4m-2-2h4"/></symbol>
      <symbol id="home-mouse" viewBox="0 0 24 24"><rect x="7" y="3" width="10" height="18" rx="5"/><path d="M12 7v3"/></symbol>
      <symbol id="home-pine" viewBox="-40 -120 80 136"><path d="M0-120-26-70h12L-34-30h16L-40 0h36v14h8V0h36L18-30h16L14-70h12Z"/></symbol>
    </svg>

    <a class="home-skip-link" href="#main">跳至主要內容</a>
    <div class="home-stage" ref="stage" data-home-stage data-chapter="2">
      <HomeScene />

      <header class="home-header home-rail">
        <nav class="home-nav" aria-label="主要導覽">
          <a class="brand" href="/" aria-label="Vidora 首頁"><span class="brand-mark" aria-hidden="true">v</span><span class="brand-word">vidora</span></a>
          <div class="home-nav-end">
            <ThemeToggle />
            <a class="outline-button home-nav-cta" href="/workspace">進入工作區 <svg class="icon" aria-hidden="true"><use href="#home-arrow"/></svg></a>
          </div>
        </nav>
      </header>

      <main id="main" class="home-hero home-rail" data-vidora-page="home" aria-labelledby="hero-title">
        <div class="home-copy">
          <p class="home-eyebrow home-glass"><span class="home-eyebrow-dot" aria-hidden="true"></span>為好奇心，留一個專注的空間</p>
          <h1 id="hero-title">讓每一部影片，<br><span class="home-keep">都成為<span class="home-title-accent">你的知識。</span></span></h1>
          <p class="home-lead"><span class="home-phrase">從看過，到真正理解。</span><span class="home-phrase">用雙語字幕讀懂內容，</span><span class="home-phrase">讓 AI 整理脈絡，</span><span class="home-phrase">隨時回到值得記住的那一刻。</span></p>
          <div class="home-actions">
            <a class="primary-button home-primary" href="/workspace">開始你的學習 <svg class="icon" aria-hidden="true"><use href="#home-arrow"/></svg></a>
            <span class="home-hint" aria-hidden="true"><svg class="icon"><use href="#home-mouse"/></svg>左右移動滑鼠，翻看這堂課的章節</span>
          </div>
        </div>

        <div class="home-ask home-glass" aria-hidden="true">
          <p class="home-ask-head"><svg class="icon"><use href="#home-sparkles"/></svg>Ask AI</p>
          <p class="home-ask-q">這段影片的核心觀念是什麼？</p>
          <p class="home-ask-a">把被動觀看變成主動理解，再透過提問找出理解的缺口。</p>
          <p class="home-ask-source">↗ 09:20 · 回到影片中的脈絡</p>
        </div>

        <div class="home-reel">
          <div class="home-captions" aria-hidden="true">
            <p class="home-caption"><span lang="en">We forget most of what we only watch.</span><span>只是看過的內容，大多會被忘記。</span></p>
            <p class="home-caption"><span lang="en">Try to explain it in your own words.</span><span>試著用自己的話，再說一遍。</span></p>
            <p class="home-caption"><span lang="en">Learning is more than remembering.</span><span>學習，不只是記住而已。</span></p>
            <p class="home-caption"><span lang="en">Come back to the moment worth keeping.</span><span>隨時回到值得記住的那一刻。</span></p>
          </div>
          <figure class="home-bar home-glass" aria-labelledby="home-lesson-name">
            <figcaption id="home-lesson-name" class="home-bar-top"><span class="home-clock" aria-hidden="true"><span data-home-clock>09:20</span><span class="home-clock-total"> / 18:40</span></span><span><span class="home-lesson">學習如何學習 · </span>示意畫面，不會載入或播放影片</span></figcaption>
            <div class="home-track" aria-hidden="true">
              <span class="home-fill"></span>
              <ol class="home-marks">
                <li><span class="home-mark-time">00:00</span><span class="home-mark-title">為什麼看過就忘</span></li>
                <li><span class="home-mark-time">04:40</span><span class="home-mark-title">用自己的話說</span></li>
                <li><span class="home-mark-time">09:20</span><span class="home-mark-title">不只是記住</span></li>
                <li><span class="home-mark-time">14:00</span><span class="home-mark-title">回到那一刻</span></li>
              </ol>
              <span class="home-playhead-clip"><span class="home-playhead"></span></span>
            </div>
          </figure>
        </div>
      </main>

      <footer class="home-footer home-rail"><p>把看過的影片，變成自己的知識。</p></footer>
    </div>

    <UpdateNoticeBanner />
  </div>
</template>

<style src="../components/shell.css"></style>
<style src="../features/home/home-page.css"></style>
