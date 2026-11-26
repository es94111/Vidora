<script setup lang="ts">
/**
 * HomeScene — the homepage landscape behind the lesson frame.
 *
 * Decorative inline SVG only (hidden from assistive technology): sky, stars,
 * the sun, clouds, four hills with trees and a cabin, mist, the light that
 * follows the pointer ([data-home-halo]) and the scrim that keeps the words
 * readable. Every layer is scaled by the stage height and reaches far past the
 * sides, so wide screens show more landscape instead of a zoomed one. Colours
 * and motion come from static/home.css. static/home.html carries the same
 * markup inline; tests/vue/pages/home-page.test.ts keeps the two identical.
 */
</script>

<template>
  <div class="home-backdrop" aria-hidden="true">
    <div class="home-warm"></div>
    <svg class="home-layer home-stars" viewBox="700 0 40 900" preserveAspectRatio="xMidYMax meet"><g id="home-star-field" fill="#fff"><circle cx="633" cy="47" r="1.5" opacity="0.9"/><circle cx="68" cy="7" r="1.8" opacity="0.35"/><circle cx="718" cy="268" r="0.9" opacity="0.8"/><circle cx="409" cy="-11" r="0.9" opacity="0.65"/><circle cx="826" cy="5" r="1.1" opacity="0.35"/><circle cx="1098" cy="187" r="0.9" opacity="0.8"/><circle cx="223" cy="84" r="2.2" opacity="0.9"/><circle cx="1163" cy="1" r="1.8" opacity="0.8"/><circle cx="782" cy="-5" r="1.1" opacity="0.35"/><circle cx="1110" cy="409" r="1.1" opacity="0.55"/><circle cx="828" cy="43" r="1.8" opacity="0.35"/><circle cx="1139" cy="127" r="1.8" opacity="0.9"/><circle cx="340" cy="22" r="1.8" opacity="0.8"/><circle cx="1278" cy="66" r="1.3" opacity="0.35"/><circle cx="1091" cy="334" r="0.9" opacity="0.8"/><circle cx="92" cy="286" r="1.1" opacity="0.65"/><circle cx="1363" cy="242" r="1.5" opacity="0.55"/><circle cx="923" cy="269" r="1.5" opacity="0.55"/><circle cx="583" cy="97" r="1.1" opacity="0.9"/><circle cx="469" cy="11" r="1.8" opacity="0.55"/><circle cx="1045" cy="223" r="1.3" opacity="0.9"/><circle cx="889" cy="117" r="1.8" opacity="0.35"/><circle cx="211" cy="232" r="1.5" opacity="0.45"/><circle cx="670" cy="47" r="1.5" opacity="0.65"/><circle cx="50" cy="312" r="0.9" opacity="0.8"/><circle cx="1143" cy="374" r="1.3" opacity="0.55"/><circle cx="1393" cy="149" r="1.8" opacity="0.65"/><circle cx="161" cy="108" r="1.5" opacity="0.9"/><circle cx="1330" cy="3" r="0.9" opacity="0.9"/><circle cx="1406" cy="128" r="2.2" opacity="0.8"/><circle cx="1365" cy="390" r="1.5" opacity="0.55"/><circle cx="16" cy="206" r="1.3" opacity="0.45"/><circle cx="1221" cy="29" r="1.5" opacity="0.35"/><circle cx="416" cy="363" r="1.3" opacity="0.45"/><circle cx="477" cy="173" r="1.5" opacity="0.65"/><circle cx="135" cy="55" r="1.5" opacity="0.65"/><circle cx="1095" cy="112" r="1.1" opacity="0.65"/><circle cx="704" cy="319" r="1.5" opacity="0.45"/><circle cx="279" cy="12" r="1.1" opacity="0.45"/><circle cx="445" cy="307" r="1.1" opacity="0.35"/><circle cx="963" cy="395" r="1.8" opacity="0.45"/><circle cx="508" cy="114" r="0.9" opacity="0.45"/><circle cx="828" cy="243" r="1.3" opacity="0.8"/><circle cx="1129" cy="133" r="1.1" opacity="0.9"/><circle cx="1025" cy="286" r="2.2" opacity="0.9"/><circle cx="80" cy="203" r="2.2" opacity="0.8"/><circle cx="773" cy="173" r="1.5" opacity="0.65"/><circle cx="182" cy="216" r="2.2" opacity="0.65"/><circle cx="97" cy="67" r="0.9" opacity="0.45"/><circle cx="872" cy="53" r="0.9" opacity="0.55"/></g><use href="#home-star-field" transform="matrix(-1 0 0 1 0 0)"/><use href="#home-star-field" transform="matrix(-1 0 0 1 2880 0)"/></svg>
    <svg class="home-layer home-sun" viewBox="700 0 40 900" preserveAspectRatio="xMidYMax meet">
      <defs><radialGradient id="home-glow"><stop class="home-glow-stop" offset="0"/><stop class="home-glow-stop" offset=".45" stop-opacity=".5"/><stop class="home-glow-stop" offset="1" stop-opacity="0"/></radialGradient></defs>
      <circle cx="850" cy="452" r="300" fill="url(#home-glow)"/>
      <circle class="home-sun-disc" cx="850" cy="452" r="58"/>
    </svg>
    <svg class="home-layer home-clouds" viewBox="700 0 40 900" preserveAspectRatio="xMidYMax meet" fill="currentColor">
      <rect x="880" y="172" width="300" height="18" rx="9"/>
      <rect x="960" y="150" width="170" height="18" rx="9"/>
      <rect x="850" y="194" width="200" height="14" rx="7" opacity=".7"/>
      <rect x="1040" y="392" width="280" height="16" rx="8"/>
      <rect x="1120" y="372" width="150" height="16" rx="8" opacity=".8"/>
      <rect x="668" y="404" width="170" height="12" rx="6" opacity=".7"/>
      <rect x="-420" y="262" width="260" height="16" rx="8"/>
      <rect x="-350" y="242" width="150" height="16" rx="8" opacity=".8"/>
      <rect x="1690" y="224" width="280" height="18" rx="9"/>
      <rect x="1770" y="202" width="160" height="18" rx="9" opacity=".8"/>
      <rect x="-1120" y="338" width="240" height="14" rx="7" opacity=".7"/>
      <rect x="2300" y="312" width="260" height="16" rx="8" opacity=".8"/>
    </svg>
    <div class="home-halo" data-home-halo></div>
    <svg class="home-layer home-hill-1" viewBox="700 0 40 900" preserveAspectRatio="xMidYMax meet">
      <defs><linearGradient id="home-hill-1" x1="0" y1="0" x2="0" y2="1"><stop class="home-hill-1-top" offset="0"/><stop class="home-hill-1-base" offset=".5"/></linearGradient></defs>
      <path d="M-1400 596C-1180 548-960 556-760 590S-540 625-380 590C-60 520 180 560 400 566S760 500 990 540S1380 500 1820 556C2040 584 2260 604 2460 580S2700 548 2840 572V940H-1400Z" fill="url(#home-hill-1)"/>
    </svg>
    <div class="home-mist"></div>
    <svg class="home-layer home-hill-2" viewBox="700 0 40 900" preserveAspectRatio="xMidYMax meet">
      <defs><linearGradient id="home-hill-2" x1="0" y1="0" x2="0" y2="1"><stop class="home-hill-2-top" offset="0"/><stop class="home-hill-2-base" offset=".45"/></linearGradient></defs>
      <g class="home-trees-far">
        <use href="#home-pine" x="-20" y="-60" width="40" height="68" transform="translate(690 596)"/>
        <use href="#home-pine" x="-26" y="-78" width="52" height="88" transform="translate(842 600)"/>
        <use href="#home-pine" x="-17" y="-51" width="34" height="58" transform="translate(878 606)"/>
        <use href="#home-pine" x="-20" y="-60" width="40" height="68" transform="translate(316 618)"/>
        <use href="#home-pine" x="-15" y="-45" width="30" height="51" transform="translate(350 622)"/>
        <use href="#home-pine" x="-22" y="-66" width="44" height="75" transform="translate(1196 628)"/>
        <use href="#home-pine" x="-22" y="-66" width="44" height="75" transform="translate(-150 624)"/>
        <use href="#home-pine" x="-17" y="-51" width="34" height="58" transform="translate(-196 628)"/>
        <use href="#home-pine" x="-20" y="-60" width="40" height="68" transform="translate(-610 667)"/>
        <use href="#home-pine" x="-26" y="-78" width="52" height="88" transform="translate(-660 660)"/>
        <use href="#home-pine" x="-20" y="-60" width="40" height="68" transform="translate(-1010 625)"/>
        <use href="#home-pine" x="-15" y="-45" width="30" height="51" transform="translate(-1060 627)"/>
        <use href="#home-pine" x="-20" y="-60" width="40" height="68" transform="translate(1570 623)"/>
        <use href="#home-pine" x="-15" y="-45" width="30" height="51" transform="translate(1622 626)"/>
        <use href="#home-pine" x="-26" y="-78" width="52" height="88" transform="translate(2050 659)"/>
        <use href="#home-pine" x="-20" y="-60" width="40" height="68" transform="translate(2100 663)"/>
        <use href="#home-pine" x="-20" y="-60" width="40" height="68" transform="translate(2560 636)"/>
        <use href="#home-pine" x="-17" y="-51" width="34" height="58" transform="translate(2610 631)"/>
      </g>
      <path d="M-1400 668C-1200 640-1000 610-800 640S-530 695-380 660C-80 590 200 640 420 630S560 618 640 606C760 588 860 590 960 612C1100 643 1280 600 1820 640C2000 653 2200 690 2400 660S2680 620 2840 650V940H-1400Z" fill="url(#home-hill-2)"/>
      <g transform="translate(770 598)">
        <rect class="home-roof" x="18" y="-52" width="8" height="18"/>
        <path class="home-roof" d="M-36-30 0-56 36-30Z"/>
        <rect class="home-cabin-wall" x="-28" y="-32" width="56" height="34"/>
        <rect class="home-cabin-window" x="-8" y="-22" width="16" height="14" rx="1.5"/>
      </g>
    </svg>
    <svg class="home-layer home-hill-3" viewBox="700 0 40 900" preserveAspectRatio="xMidYMax meet">
      <defs><linearGradient id="home-hill-3" x1="0" y1="0" x2="0" y2="1"><stop class="home-hill-3-top" offset="0"/><stop class="home-hill-3-base" offset=".4"/></linearGradient></defs>
      <path d="M-1400 720C-1180 690-980 700-780 730S-540 765-380 730C-60 660 200 700 440 716S860 650 1080 690S1500 700 1820 690C1980 685 2180 660 2380 690S2660 740 2840 712V940H-1400Z" fill="url(#home-hill-3)"/>
    </svg>
    <svg class="home-layer home-hill-4" viewBox="700 0 40 900" preserveAspectRatio="xMidYMax meet">
      <g class="home-trees-near">
        <use href="#home-pine" x="-62" y="-186" width="124" height="211" transform="translate(64 792)"/>
        <use href="#home-pine" x="-44" y="-132" width="88" height="150" transform="translate(168 786)"/>
        <use href="#home-pine" x="-68" y="-204" width="136" height="231" transform="translate(1384 780)"/>
        <use href="#home-pine" x="-40" y="-120" width="80" height="136" transform="translate(1290 776)"/>
        <use href="#home-pine" x="-30" y="-90" width="60" height="102" transform="translate(452 786)"/>
        <use href="#home-pine" x="-52" y="-156" width="104" height="177" transform="translate(-290 796)"/>
        <use href="#home-pine" x="-36" y="-108" width="72" height="122" transform="translate(-400 806)"/>
        <use href="#home-pine" x="-58" y="-174" width="116" height="197" transform="translate(-880 796)"/>
        <use href="#home-pine" x="-40" y="-120" width="80" height="136" transform="translate(-990 788)"/>
        <use href="#home-pine" x="-48" y="-144" width="96" height="163" transform="translate(1730 780)"/>
        <use href="#home-pine" x="-34" y="-102" width="68" height="116" transform="translate(1840 776)"/>
        <use href="#home-pine" x="-60" y="-180" width="120" height="204" transform="translate(2290 780)"/>
        <use href="#home-pine" x="-40" y="-120" width="80" height="136" transform="translate(2410 790)"/>
      </g>
      <path class="home-ground" d="M-1400 790C-1180 770-980 780-780 800S-540 820-380 800C-60 760 220 792 480 784S940 756 1180 770S1560 780 1820 772C1950 768 2150 760 2350 780S2650 800 2840 786V960H-1400Z"/>
    </svg>
    <div class="home-scrim"></div>
  </div>
</template>
