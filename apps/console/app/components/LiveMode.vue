<script setup lang="ts">
// 更新模式三態：文字加圖示，不只靠顏色（畫面文件 §01）。
const { mode, shownAt } = useLive()
</script>

<template>
  <span class="mode" :class="`mode-${mode}`" role="status" :data-mode="mode">
    <template v-if="mode === 'connecting'">◌ 連線中</template>
    <template v-else-if="mode === 'live'">● 即時</template>
    <template v-else-if="mode === 'polling'">◐ 每 15 秒更新<template v-if="shownAt">，最後更新 <AppTime :at="shownAt" seconds /></template></template>
    <template v-else>○ 已離線<template v-if="shownAt">，畫面停在 <AppTime :at="shownAt" seconds /></template></template>
  </span>
</template>
