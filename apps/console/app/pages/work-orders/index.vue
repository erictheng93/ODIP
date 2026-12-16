<script setup lang="ts">
import type { S, CardKind } from '~/utils/format'

// 明細：沿用總覽帶來的快照與篩選。快照到期時提示，不自動跳走。
const route = useRoute()
const { site, ready } = useSession()
const snapshotId = computed(() => String(route.query.snapshot_id ?? ''))
const filter = computed(() => (CARD_KINDS.includes(route.query.filter as CardKind) ? route.query.filter as CardKind : undefined))
const expired = ref(false)
const count = ref<number | null>(null)
// 快照計算時間隨連結帶入，剩餘時間以它為準，不用瀏覽器時鐘。
const at = computed(() => (typeof route.query.at === 'string' ? route.query.at : null))

watch(snapshotId, () => (expired.value = false))

async function refresh(keepFilter = true) {
  await ready
  const d = await apiGet<S['Dashboard']>('/dashboard', { site: site.value }).catch(() => null)
  if (!d) return
  expired.value = false
  await navigateTo({ path: '/work-orders', query: { snapshot_id: d.snapshot_id, at: d.computed_at, ...(keepFilter && filter.value ? { filter: filter.value } : {}) } }, { replace: true })
}
if (!snapshotId.value) refresh()
</script>

<template>
  <div>
    <header class="block-head page-head">
      <h1>{{ filter ? CARD_LABEL[filter] : '全部工單' }}<span v-if="count !== null" class="count">（{{ count }}）</span></h1>
      <NuxtLink to="/">回總覽</NuxtLink>
    </header>
    <div v-if="expired" class="notice" role="alert" data-expired>
      <p>資料已更新，重新載入</p>
      <button type="button" @click="refresh()">重新載入</button>
    </div>
    <WorkOrderList
      v-if="snapshotId"
      :snapshot-id="snapshotId"
      :filter="filter"
      :computed-at="at"
      @expired="expired = true"
      @count="count = $event"
      @clear="refresh(false)"
    />
  </div>
</template>
