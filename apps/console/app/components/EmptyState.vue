<script setup lang="ts">
import type { S } from '~/utils/format'

// 四種空狀態，文案必須不同（PRD §04、畫面文件 §01）。無權與不存在共用同一句。
const props = defineProps<{
  kind: 'none' | 'stale' | 'error' | 'noaccess'
  /** stale：過期來源；error：追蹤碼 */
  stale?: S['StaleSource']
  traceId?: string
}>()
defineEmits<{ action: [] }>()

const text = computed(() => {
  if (props.kind === 'none') return '目前沒有符合條件的工單'
  if (props.kind === 'noaccess') return '找不到這個項目'
  if (props.kind === 'error') return `無法載入，請稍後再試${props.traceId ? `（追蹤碼 ${props.traceId}）` : ''}`
  const s = props.stale
  if (!s) return '來源資料已過期'
  const head = `${s.source_id === 'erp' ? 'ERP' : sourceLabel(s.source_id)} 資料停在 ${taipei(s.covered_at)}，超過 ${threshold(s.threshold_seconds)}未更新。`
  return s.source_id === 'erp' ? `${head}完工功能已暫停` : head
})
</script>

<template>
  <div class="empty" :class="`empty-${kind}`" :role="kind === 'error' || kind === 'stale' ? 'alert' : 'status'" :data-empty="kind">
    <p>{{ text }}</p>
    <NuxtLink v-if="kind === 'stale'" to="/sources">查看資料健康</NuxtLink>
    <NuxtLink v-else-if="kind === 'noaccess'" to="/">返回</NuxtLink>
    <button v-else type="button" @click="$emit('action')">{{ kind === 'error' ? '重試' : '清除篩選' }}</button>
  </div>
</template>
