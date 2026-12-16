<script setup lang="ts">
// 台北時間顯示，滑鼠停留顯示 UTC。
defineProps<{ at: string, seconds?: boolean, reference?: string | null }>()
</script>

<template>
  <time :datetime="at" :title="`UTC ${at}`">{{ taipei(at, seconds, reference) }}</time>
</template>
