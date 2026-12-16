<script setup lang="ts">
import type { S } from '~/utils/format'

// 一個欄位：正式值與待生效值分開顯示；展開可見來源、版本、規則與衝突。
const props = defineProps<{ name: string, field: S['FieldValue'], label?: string }>()

const LABEL: Record<string, string> = {
  status: '狀態', due_at: '期限', tracker: '追蹤人', technician: '技師', customer: '客戶',
  site: '據點', estimated_cost: '預估成本', amount: '金額', completed_at: '完工時間', part_eta: '到料時間', demand_ea: '需求量（EA）',
}
const BADGE: Partial<Record<S['FieldValue']['status'], string>> = { pending_review: '待覆核', conflict: '衝突', stale: '過期' }

function show(v: unknown) {
  if (v === null || v === undefined || v === '') return '—'
  if (props.name === 'status') return statusLabel(v)
  if (typeof v === 'string' && props.name.endsWith('_at')) return taipei(v)
  return typeof v === 'object' ? JSON.stringify(v) : String(v)
}
const hasPending = computed(() => props.field.pending !== undefined && props.field.pending !== null)
</script>

<template>
  <details class="field" :data-field="name" :data-status="field.status">
    <summary>
      <span class="field-name">{{ label ?? LABEL[name] ?? name }}</span>
      <span class="field-value">
        <span v-if="field.status === 'masked'" class="masked">已遮罩</span>
        <span v-else-if="field.status === 'unknown'" class="unknown" :title="field.rule ?? '原因未提供'">未知</span>
        <template v-else>{{ show(field.value) }}</template>
        <span v-if="BADGE[field.status]" class="flag" :class="`flag-${field.status}`">{{ BADGE[field.status] }}</span>
        <span v-if="hasPending" class="pending">待生效：{{ show(field.pending) }}</span>
      </span>
    </summary>
    <dl class="prov">
      <dt>來源</dt><dd>{{ sourceLabel(field.source) }}<template v-if="field.source_version">，版本 {{ field.source_version }}</template></dd>
      <dt>取得時間</dt><dd><AppTime v-if="field.observed_at" :at="field.observed_at" seconds /><template v-else>未知</template></dd>
      <dt>規則</dt><dd>{{ field.rule ?? '未知' }}</dd>
      <dt>待生效</dt><dd>{{ hasPending ? show(field.pending) : '無' }}</dd>
      <dt>衝突</dt><dd>{{ field.conflict_id ?? '無' }}</dd>
    </dl>
  </details>
</template>
