<script setup lang="ts">
import { NuxtLink } from '#components'
import type { S, CardKind } from '~/utils/format'

// 六張指標卡。大螢幕用 plain：不產生任何連結或按鈕。
const props = defineProps<{ dashboard: S['Dashboard'], plain?: boolean, active?: CardKind }>()

const { me } = useSession()
const cards = computed(() => CARD_KINDS.map(kind => {
  const { cards, snapshot_id, computed_at } = props.dashboard
  const card = cards.find(c => c.kind === kind) ?? { kind, value: null, unknown_reason: '伺服器未提供這項指標' }
  const to = kind === 'stale_sources'
    ? (me.value?.can_view_sources ? '/sources' : null)
    : { path: '/work-orders', query: { snapshot_id, filter: kind, at: computed_at } }
  return { ...card, to: props.plain ? null : to }
}))

// 伺服器回的是機器碼，畫面要給人看得懂的原因。
const REASON: Record<string, string> = { incomplete_inputs: '來源尚未有成功覆蓋紀錄' }
const HINT: Partial<Record<CardKind, string>> = { due_soon: '60 分鐘內', stale_sources: '個來源' }
const URGENT: CardKind[] = ['overdue', 'due_soon', 'shortage', 'writeback_pending', 'stale_sources']
</script>

<template>
  <section class="strip" aria-label="指標">
    <component
      :is="c.to ? NuxtLink : 'div'"
      v-for="c in cards"
      :key="c.kind"
      class="cell"
      :class="{ on: active === c.kind, hot: !!c.value && URGENT.includes(c.kind), quiet: c.value === 0 }"
      :data-card="c.kind"
      v-bind="c.to ? { to: c.to } : {}"
    >
      <span class="cell-label">{{ CARD_LABEL[c.kind] }}</span>
      <!-- 未知不補 0 -->
      <span v-if="c.value === null || c.value === undefined" class="cell-value unknown">未知</span>
      <span v-else class="cell-value">{{ c.value }}</span>
      <span class="cell-hint">{{ c.value === null || c.value === undefined ? c.unknown_reason ? REASON[c.unknown_reason] ?? c.unknown_reason : '原因未提供' : HINT[c.kind] ?? ' ' }}</span>
    </component>
  </section>
  <p class="strip-note">
    各卡可能重疊，不可相加。計算時間 <AppTime :at="dashboard.computed_at" seconds />
    <template v-for="(at, id) in dashboard.covered_at" :key="id">
      　{{ sourceLabel(String(id)) }}水位 <AppTime :at="at" seconds :reference="dashboard.computed_at" />
    </template>
  </p>
</template>
