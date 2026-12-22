<script setup lang="ts">
/** 工作區共用的線條圖示，由 `<use href="#i-…">` 引用。24 格、同一種筆畫粗細。 */
</script>

<template>
  <svg class="icon-sprite" aria-hidden="true" focusable="false">
    <symbol id="i-menu" viewBox="0 0 24 24"><path d="M4 6h16M4 12h16M4 18h16"/></symbol>
    <symbol id="i-panel-left" viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="16" rx="3"/><path d="M9 4v16"/></symbol>
    <symbol id="i-plus" viewBox="0 0 24 24"><path d="M12 5v14M5 12h14"/></symbol>
    <symbol id="i-search" viewBox="0 0 24 24"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.6-3.6"/></symbol>
    <symbol id="i-refresh" viewBox="0 0 24 24"><path d="M20 11a8 8 0 0 0-14.3-4.6L4 8.5"/><path d="M4 4v4.5h4.5"/><path d="M4 13a8 8 0 0 0 14.3 4.6l1.7-2.1"/><path d="M20 20v-4.5h-4.5"/></symbol>
    <symbol id="i-x" viewBox="0 0 24 24"><path d="M6 6l12 12M18 6 6 18"/></symbol>
    <symbol id="i-play" viewBox="0 0 24 24"><path d="M7 5.500v13a.8.8 0 0 0 1.200.7l10.500-6.500a.8.8 0 0 0 0-1.400L8.200 4.800A.8.8 0 0 0 7 5.500z"/></symbol>
    <symbol id="i-upload" viewBox="0 0 24 24"><path d="M12 16V4M7.500 8.500 12 4l4.500 4.500"/><path d="M5 15v3.500A1.500 1.500 0 0 0 6.500 20h11a1.500 1.500 0 0 0 1.500-1.500V15"/></symbol>
    <symbol id="i-share" viewBox="0 0 24 24"><path d="M12 15V3"/><path d="m7.5 7.5 4.5-4.5 4.5 4.5"/><path d="M5 12v6.5A1.5 1.5 0 0 0 6.5 20h11a1.5 1.5 0 0 0 1.5-1.5V12"/></symbol>
    <symbol id="i-activity" viewBox="0 0 24 24"><path d="M3 12h4l2.5-6.5 4 13L16 12h5"/></symbol>
    <symbol id="i-shield" viewBox="0 0 24 24"><path d="M12 3 5 6v5.500c0 4.200 2.800 7.600 7 9 4.200-1.400 7-4.800 7-9V6z"/><path d="m9 12 2 2 4-4"/></symbol>
    <symbol id="i-clock" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></symbol>
    <symbol id="i-log-out" viewBox="0 0 24 24"><path d="M10 4H6.500A1.500 1.500 0 0 0 5 5.500v13A1.500 1.500 0 0 0 6.500 20H10"/><path d="M15 8l4 4-4 4M19 12H9"/></symbol>
    <symbol id="i-arrow-right" viewBox="0 0 24 24"><path d="M5 12h14M13 6l6 6-6 6"/></symbol>
    <symbol id="i-book-open" viewBox="0 0 24 24"><path d="M12 7v13"/><path d="M3 5.5A1.5 1.5 0 0 1 4.5 4H9a3 3 0 0 1 3 3v13a3 3 0 0 0-3-3H4.5A1.5 1.5 0 0 1 3 15.5z"/><path d="M21 5.5A1.5 1.5 0 0 0 19.5 4H15a3 3 0 0 0-3 3v13a3 3 0 0 1 3-3h4.5a1.5 1.5 0 0 0 1.5-1.5z"/></symbol>
    <symbol id="i-languages" viewBox="0 0 24 24"><path d="M4 6h9M8.5 4v2"/><path d="M6 6c.4 3.2 2.600 5.700 6 7.500"/><path d="M11.500 6c-.6 3.400-3 6.200-7 8"/><path d="m13 20 4-9 4 9M14.500 17h5"/></symbol>
    <symbol id="i-sliders" viewBox="0 0 24 24"><path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/></symbol>
    <symbol id="i-sparkles" viewBox="0 0 24 24"><path d="M10 4.5 11.8 9.2 16.5 11l-4.7 1.8L10 17.5l-1.8-4.7L3.5 11l4.7-1.8z"/><path d="M18 3.5v4M16 5.5h4"/><path d="M18 16.5v4M16 18.5h4"/></symbol>
    <symbol id="i-camera" viewBox="0 0 24 24"><path d="M4.500 8H7l1.500-2h7L17 8h2.500A1.500 1.500 0 0 1 21 9.500v8A1.500 1.500 0 0 1 19.500 19h-15A1.500 1.500 0 0 1 3 17.500v-8A1.500 1.500 0 0 1 4.500 8z"/><circle cx="12" cy="13" r="3.200"/></symbol>
    <symbol id="i-globe" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M3 12h18"/><path d="M12 3c2.500 2.600 3.800 5.600 3.800 9s-1.300 6.400-3.800 9c-2.500-2.600-3.800-5.600-3.800-9S9.500 5.600 12 3z"/></symbol>
    <symbol id="i-arrow-up" viewBox="0 0 24 24"><path d="M12 19V5M6 11l6-6 6 6"/></symbol>
    <symbol id="i-chevron-down" viewBox="0 0 24 24"><path d="m6 9 6 6 6-6"/></symbol>
    <symbol id="i-more" viewBox="0 0 24 24"><circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/></symbol>
    <symbol id="i-panel-right" viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="16" rx="3"/><path d="M15 4v16"/></symbol>
    <symbol id="i-arrow-down" viewBox="0 0 24 24"><path d="M12 5v14M6 13l6 6 6-6"/></symbol>
    <symbol id="i-arrow-left" viewBox="0 0 24 24"><path d="M19 12H5M11 6l-6 6 6 6"/></symbol>
    <symbol id="i-chevron-right" viewBox="0 0 24 24"><path d="m9 6 6 6-6 6"/></symbol>
    <symbol id="i-check" viewBox="0 0 24 24"><path d="m5 12.500 4.500 4.500L19 7.500"/></symbol>
    <symbol id="i-alert" viewBox="0 0 24 24"><path d="M12 4 3 19.500h18z"/><path d="M12 10v4.500M12 17v.01"/></symbol>
    <symbol id="i-undo" viewBox="0 0 24 24"><path d="M8 5 4 9l4 4"/><path d="M4 9h10a5.500 5.500 0 0 1 0 11h-4"/></symbol>
    <symbol id="i-pencil" viewBox="0 0 24 24"><path d="m4 20 1-4L16.500 4.500a2.120 2.120 0 0 1 3 3L8 19z"/><path d="m14.500 6.500 3 3"/></symbol>
    <symbol id="i-volume" viewBox="0 0 24 24"><path d="M4 10v4h3.500L12 18V6L7.500 10z"/><path d="M15.500 9a4.200 4.200 0 0 1 0 6M18 6.500a7.800 7.800 0 0 1 0 11"/></symbol>
    <symbol id="i-maximize" viewBox="0 0 24 24"><path d="M9 4H4v5M15 4h5v5M9 20H4v-5M15 20h5v-5"/></symbol>
    <symbol id="i-copy" viewBox="0 0 24 24"><rect x="8.500" y="8.500" width="11.500" height="11.500" rx="2"/><path d="M15.500 8.500V5.500A1.500 1.500 0 0 0 14 4H5.500A1.500 1.500 0 0 0 4 5.500V14a1.500 1.500 0 0 0 1.500 1.500h3"/></symbol>
    <symbol id="i-list" viewBox="0 0 24 24"><path d="M9 6h11M9 12h11M9 18h11M4.500 6v.01M4.500 12v.01M4.500 18v.01"/></symbol>
    <symbol id="i-note" viewBox="0 0 24 24"><path d="M5 4.500h14v10l-5 5H5z"/><path d="M14 19.500v-5h5M8.500 9h7M8.500 12.500h4"/></symbol>
    <symbol id="i-file-text" viewBox="0 0 24 24"><path d="M6 3.500h8l4.500 4.500v12.500H6z"/><path d="M14 3.500V8h4.500M9 12.500h6.500M9 16h6.500"/></symbol>
    <symbol id="i-tag" viewBox="0 0 24 24"><path d="M4 5a1 1 0 0 1 1-1h6.600a1.500 1.500 0 0 1 1.060.440l6.900 6.900a1.500 1.500 0 0 1 0 2.120l-6.100 6.100a1.500 1.500 0 0 1-2.120 0l-6.900-6.900A1.500 1.500 0 0 1 4 11.600z"/><circle cx="8.500" cy="8.500" r="1.200"/></symbol>
    <symbol id="i-link" viewBox="0 0 24 24"><path d="M10 14a4 4 0 0 0 5.700.3l3-3a4 4 0 0 0-5.700-5.700l-1.300 1.300"/><path d="M14 10a4 4 0 0 0-5.700-.3l-3 3a4 4 0 0 0 5.700 5.700l1.300-1.300"/></symbol>
    <symbol id="i-download" viewBox="0 0 24 24"><path d="M12 4v12M7.500 11.500 12 16l4.500-4.500"/><path d="M5 17v1.500A1.500 1.500 0 0 0 6.500 20h11a1.500 1.500 0 0 0 1.500-1.500V17"/></symbol>
    <symbol id="i-folder" viewBox="0 0 24 24"><path d="M3 7a1.500 1.500 0 0 1 1.500-1.500h4.200l2 2.500h8.800A1.500 1.500 0 0 1 21 9.500v8A1.500 1.500 0 0 1 19.500 19h-15A1.500 1.500 0 0 1 3 17.500z"/></symbol>
    <symbol id="i-music" viewBox="0 0 24 24"><path d="M9 17.500V6l10-2v11.500"/><circle cx="6.500" cy="17.500" r="2.500"/><circle cx="16.500" cy="15.500" r="2.500"/></symbol>
    <symbol id="i-package" viewBox="0 0 24 24"><path d="m4 8 8-4 8 4v8l-8 4-8-4z"/><path d="m4 8 8 4 8-4M12 12v8"/></symbol>
    <symbol id="i-film" viewBox="0 0 24 24"><rect x="3" y="5" width="18" height="14" rx="2"/><path d="M8 5v14M16 5v14M3 12h18"/></symbol>
    <symbol id="i-star" viewBox="0 0 24 24"><path d="m12 4 2.500 5.200 5.700.8-4.100 4 1 5.700-5.100-2.700-5.100 2.700 1-5.700-4.100-4 5.700-.8z"/></symbol>
    <symbol id="i-trash" viewBox="0 0 24 24"><path d="M4 7h16M9 7V4.500h6V7"/><path d="m6.500 7 .8 12a1 1 0 0 0 1 1h7.400a1 1 0 0 0 1-1l.8-12M10 11v5M14 11v5"/></symbol>
    <symbol id="i-sun" viewBox="0 0 24 24"><circle cx="12" cy="12" r="4"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.600 5.600 7 7M17 17l1.400 1.400M18.400 5.600 17 7M7 17l-1.400 1.400"/></symbol>
    <symbol id="i-keyboard" viewBox="0 0 24 24"><rect x="3" y="6" width="18" height="12" rx="2"/><path d="M7 10v.01M10.300 10v.01M13.700 10v.01M17 10v.01M7 14v.01M17 14v.01M10 14h4"/></symbol>
    <symbol id="i-flag" viewBox="0 0 24 24"><path d="M5 21V4.500"/><path d="M5 5c3-1.500 5-1.500 7 0s4 1.500 7 0v9c-3 1.500-5 1.500-7 0s-4-1.500-7 0"/></symbol>
    <symbol id="i-home" viewBox="0 0 24 24"><path d="M4 11.500 12 4l8 7.500V20h-5.500v-5.500h-5V20H4z"/></symbol>
    <symbol id="i-user" viewBox="0 0 24 24"><circle cx="12" cy="8.500" r="3.700"/><path d="M4.500 20c.8-4 3.800-6 7.500-6s6.700 2 7.500 6"/></symbol>
  </svg>
</template>
