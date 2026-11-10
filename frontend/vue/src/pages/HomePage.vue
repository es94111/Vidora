<script setup lang="ts">
/**
 * HomePage — static/home.html 的結構與文案逐字搬移（P3-1，不重做文案與導覽）。
 *
 * Behaviour hooks only:
 * - `#video=<uuid>` legacy deep links keep redirecting to the workspace with
 *   the hash appended verbatim via location.replace (home.ts, P3-2);
 * - the version/connection notice runs on useUpdateNotice and never clears
 *   the screen by itself (§1.4.6 斷線不清畫面);
 * - theme switching is ThemeToggle/useTheme; the pre-paint boot stays
 *   theme-boot's job (X17).
 * Styles: page-base.css = static/app.css, home-page.css = static/home.css,
 * verbatim (計畫 4.2「既有 CSS 初期…整理後 import」).
 */
import ThemeToggle from "../components/ThemeToggle.vue";
import UpdateNoticeBanner from "../components/UpdateNoticeBanner.vue";
import { applyLegacyVideoRedirect } from "../features/home/homeRedirect";

applyLegacyVideoRedirect(window.location);
</script>

<template>
  <div class="home-page">
    <svg class="icon-sprite" aria-hidden="true" focusable="false">
      <symbol id="home-arrow" viewBox="0 0 24 24"><path d="M5 12h14m-6-6 6 6-6 6"/></symbol>
      <symbol id="home-captions" viewBox="0 0 24 24"><rect x="3" y="5" width="18" height="14" rx="3"/><path d="M7 10h3m4 0h3M7 14h5m3 0h2"/></symbol>
      <symbol id="home-sparkles" viewBox="0 0 24 24"><path d="m10 3 2.4 6.6L19 12l-6.6 2.4L10 21l-2.4-6.6L1 12l6.6-2.4ZM20 3v4m-2-2h4"/></symbol>
      <symbol id="home-book" viewBox="0 0 24 24"><path d="M12 6v15M3 4h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5v15h-5a4 4 0 0 0-4 2 4 4 0 0 0-4-2H3Z"/></symbol>
      <symbol id="home-folder" viewBox="0 0 24 24"><path d="M3 7V5a2 2 0 0 1 2-2h5l2 3h7a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z"/></symbol>
      <symbol id="home-shield" viewBox="0 0 24 24"><path d="m12 3 8 3v5c0 5-4 8-8 10-4-2-8-5-8-10V6Z"/><path d="m8 12 3 3 5-6"/></symbol>
      <symbol id="home-check" viewBox="0 0 24 24"><path d="m5 12 4 4L19 6"/></symbol>
    </svg>

    <a class="home-skip-link" href="#main">跳至主要內容</a>
    <header class="home-header">
      <nav class="home-nav home-container" aria-label="主要導覽">
        <a class="brand" href="/" aria-label="Vidora 首頁"><span class="brand-mark" aria-hidden="true">v</span><span class="brand-word">vidora</span></a>
        <div class="home-nav-links">
          <a href="#features">功能特色</a>
          <a href="#how-it-works">如何開始</a>
          <a href="#privacy">私密與分享</a>
          <ThemeToggle />
        </div>
        <a class="outline-button home-nav-cta" href="/workspace">進入工作區 <svg class="icon" aria-hidden="true"><use href="#home-arrow"/></svg></a>
      </nav>
    </header>

    <main id="main" data-vidora-page="home">
      <section class="home-hero home-container" aria-labelledby="hero-title">
        <div class="home-eyebrow"><span class="home-status-dot" aria-hidden="true"></span> 為好奇心，留一個專注的空間</div>
        <h1 id="hero-title">讓每一部影片，<br>都成為<span>你的知識。</span></h1>
        <p class="home-hero-copy">從看過，到真正理解。<br>用雙語字幕讀懂內容，讓 AI 整理脈絡，隨時回到值得記住的那一刻。</p>
        <div class="home-hero-actions">
          <a class="primary-button home-primary" href="/workspace">開始你的學習 <svg class="icon" aria-hidden="true"><use href="#home-arrow"/></svg></a>
          <a class="home-text-link" href="#features">探索 Vidora <span aria-hidden="true">↓</span></a>
        </div>
        <ul class="home-hero-points" aria-label="產品特色">
          <li><svg class="icon" aria-hidden="true"><use href="#home-check"/></svg>雙語字幕</li>
          <li><svg class="icon" aria-hidden="true"><use href="#home-check"/></svg>有來源的 AI 回答</li>
          <li><svg class="icon" aria-hidden="true"><use href="#home-check"/></svg>你的私人影片庫</li>
        </ul>

        <figure class="home-preview" aria-labelledby="preview-caption">
          <div class="home-preview-top"><span><span class="home-preview-dot" aria-hidden="true"></span> 你的學習工作區</span><span>介面示意</span></div>
          <div class="home-preview-body">
            <div class="home-preview-library">
              <span class="home-preview-brand">vidora<span> / library</span></span>
              <span class="home-preview-label">我的學習收藏</span>
              <span class="home-preview-folder"><svg class="icon" aria-hidden="true"><use href="#home-folder"/></svg>持續學習</span>
              <span class="home-preview-item is-selected"><span class="home-preview-thumb">01</span><span>學習如何學習<small>雙語字幕已就緒</small></span></span>
              <span class="home-preview-item"><span class="home-preview-thumb">02</span><span>把想法連成知識<small>留給下一次的好奇心</small></span></span>
              <span class="home-preview-library-note">一個屬於你的<br>知識收藏空間。</span>
            </div>
            <div class="home-preview-study">
              <div class="home-preview-study-heading"><span>學習如何學習</span><span>閱讀 <span aria-hidden="true">↗</span></span></div>
              <div class="home-preview-lesson">
                <span class="home-lesson-kicker">THE ART OF LEARNING</span>
                <strong>讓知識，<br>真正留下來。</strong>
                <div class="home-learning-path" aria-hidden="true"><span>觀看</span><i></i><span>理解</span><i></i><span>應用</span></div>
                <div class="home-preview-caption"><span>Learning is more than remembering.</span><span>學習，不只是記住而已。</span></div>
              </div>
              <div class="home-preview-caption-bar"><svg class="icon" aria-hidden="true"><use href="#home-captions"/></svg><span>原文</span><span>中文</span><span class="is-active">雙語</span><span class="home-preview-saved">專注理解，不必來回切換</span></div>
            </div>
            <div class="home-preview-ai">
              <span class="home-preview-ai-heading"><svg class="icon" aria-hidden="true"><use href="#home-sparkles"/></svg>Ask AI</span>
              <span class="home-preview-question">這段影片的核心觀念是什麼？</span>
              <div class="home-preview-answer"><span class="home-preview-ai-label">從影片中，找到答案</span><p>把被動觀看變成主動理解：</p><ol><li>用自己的話整理觀念。</li><li>連結已知的知識與經驗。</li><li>透過提問，找出理解的缺口。</li></ol><span class="home-preview-source">↗ 02:18 · 回到影片中的脈絡</span></div>
              <span class="home-preview-ai-note">每一個好問題，都是理解的開始。</span>
            </div>
          </div>
          <figcaption id="preview-caption"><span>影片、字幕與 AI，在同一個思考空間。</span><span>靜態示意，不會載入或播放影片</span></figcaption>
        </figure>
      </section>

      <section class="home-section home-container" id="features" aria-labelledby="features-title">
        <div class="home-section-heading"><p class="home-kicker">LESS FRICTION. MORE UNDERSTANDING.</p><h2 id="features-title">少一點切換，多一點理解。</h2><p>把零散的學習步驟，收進一個流暢的工作區。</p></div>
        <div class="home-feature-grid">
          <article class="home-feature"><span class="home-feature-icon"><svg class="icon" aria-hidden="true"><use href="#home-captions"/></svg></span><span class="home-feature-number">01 / READ</span><h3>跨過語言，看懂每一句</h3><p>原文、繁體中文與雙語字幕自由切換。匯入現有字幕，或設定 AI 服務後轉錄與翻譯，跟上影片的每個觀念。</p><div class="home-feature-detail"><span>Original</span><span aria-hidden="true">⇄</span><span>繁體中文</span></div></article>
          <article class="home-feature"><span class="home-feature-icon"><svg class="icon" aria-hidden="true"><use href="#home-book"/></svg></span><span class="home-feature-number">02 / CONNECT</span><h3>長影片，也有清楚脈絡</h3><p>讓 AI 依字幕整理摘要與主題小節。先掌握全貌，再回到想深讀的段落，把時間留給真正重要的內容。</p><div class="home-feature-detail home-mini-outline"><span><i></i>核心觀念</span><span><i></i>重點整理</span><span><i></i>下一步</span></div></article>
          <article class="home-feature"><span class="home-feature-icon"><svg class="icon" aria-hidden="true"><use href="#home-sparkles"/></svg></span><span class="home-feature-number">03 / ASK</span><h3>有疑問，就向影片提問</h3><p>Ask AI 以逐字稿為基礎回答，附上可回看的時間戳記。不只得到答案，也找得到答案背後的上下文。</p><div class="home-feature-detail"><span class="home-mini-timestamp">↗ 02:18</span><span>讓答案，有跡可循</span></div></article>
        </div>
        <p class="home-ai-note">AI 轉錄、翻譯、摘要與問答需由站台設定對應的 AI 服務；可用功能依帳號權限而定。</p>
      </section>

      <section class="home-workflow" id="how-it-works" aria-labelledby="workflow-title">
        <div class="home-container">
          <div class="home-section-heading"><p class="home-kicker">YOUR NEXT LEARNING MOMENT</p><h2 id="workflow-title">從一部想看的影片開始。</h2><p>不必改變你的好奇心，只需要一個更好的學習方式。</p></div>
          <ol class="home-steps">
            <li><span class="home-step-number">01</span><h3>加入學習素材</h3><p>上傳影片檔案，或貼上支援的影片網址，整理到自己的資料夾。</p></li>
            <li><span class="home-step-number">02</span><h3>建立理解的線索</h3><p>匯入字幕，或使用已設定的 AI 服務，準備雙語字幕與閱讀摘要。</p></li>
            <li><span class="home-step-number">03</span><h3>照自己的步調深入</h3><p>主動選擇影片，再閱讀、提問與回看。何時開始，始終由你決定。</p></li>
          </ol>
        </div>
      </section>

      <section class="home-section home-container home-privacy" id="privacy" aria-labelledby="privacy-title">
        <div class="home-privacy-art" aria-hidden="true"><div class="home-privacy-orbit"><svg class="icon"><use href="#home-shield"/></svg></div><span>YOUR SPACE. YOUR PACE.</span></div>
        <div class="home-privacy-copy"><p class="home-kicker">屬於你的學習空間</p><h2 id="privacy-title">私人的收藏，<br>有選擇的分享。</h2><p>用資料夾整理影片與學習主題，保留自己的觀看進度。需要交流時，再建立獨立的唯讀分享連結。</p><ul><li><svg class="icon" aria-hidden="true"><use href="#home-check"/></svg>私人影片庫，依帳號權限存取</li><li><svg class="icon" aria-hidden="true"><use href="#home-check"/></svg>分享可設密碼、期限，也能隨時撤銷</li><li><svg class="icon" aria-hidden="true"><use href="#home-check"/></svg>進站不自動選片，也不自動播放</li></ul><p class="home-privacy-note">AI 處理會將必要的語音、字幕或提問內容送至站台設定的服務供應商。</p></div>
      </section>

      <section class="home-container home-closing" aria-labelledby="closing-title"><p class="home-kicker">讓好奇心，有所累積。</p><h2 id="closing-title">下一個值得記住的觀念，<br>就在你的下一部影片裡。</h2><a class="primary-button home-primary" href="/workspace">進入我的學習工作區 <svg class="icon" aria-hidden="true"><use href="#home-arrow"/></svg></a><p>登入與使用權限依站台設定提供。</p></section>
    </main>

    <footer class="home-footer home-container"><a class="brand" href="/" aria-label="Vidora 首頁"><span class="brand-mark" aria-hidden="true">v</span><span class="brand-word">vidora</span></a><p>把看過的影片，變成自己的知識。</p><a href="/workspace">開啟工作區 <span aria-hidden="true">↗</span></a></footer>

    <UpdateNoticeBanner />
  </div>
</template>

<style src="../components/page-base.css"></style>
<style src="../features/home/home-page.css"></style>
