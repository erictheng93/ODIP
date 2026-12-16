<script setup lang="ts">
import type { S, CardKind } from '~/utils/format'

// 同一快照的工單明細。重載時以 id 對列，保留選取、焦點與捲動位置。
const props = defineProps<{ snapshotId: string, filter?: CardKind, computedAt?: string | null }>()
const emit = defineEmits<{ expired: [], count: [n: number], clear: [] }>()

type Row = S['WorkOrderSummary']
const PAGE = 100
const pages = ref(1)
const more = ref(false)
const selected = ref<string | null>(null)

const { data, error, loading, load } = useLoad<Row[]>(async () => {
  const rows: Row[] = []
  let cursor: string | undefined
  for (let i = 0; i < pages.value; i++) {
    const r = await apiGet<{ items: Row[], next_cursor?: string | null }>('/work-orders', { snapshot_id: props.snapshotId, filter: props.filter, limit: PAGE, cursor })
    rows.push(...r.items)
    cursor = r.next_cursor ?? undefined
    if (!cursor) break
  }
  more.value = !!cursor
  // 較舊的回應不覆寫已顯示的新 revision。
  const shown = new Map((data.value ?? []).map(r => [r.id, r]))
  return rows.map(r => ((shown.get(r.id)?.revision ?? -1) > r.revision ? shown.get(r.id)! : r))
}, { on: ev => ev.kind === 'object_changed' })

watch(() => [props.snapshotId, props.filter], () => {
  pages.value = 1
  load()
}, { immediate: true })
watch(error, e => e?.status === 410 && emit('expired'))
watch(data, d => d && !more.value && emit('count', d.length))

const cell = (r: Row, f: 'technician' | 'tracker') => r[f] ?? (r.masked?.includes(f) ? '已遮罩' : f === 'tracker' ? '—' : '未知')
</script>

<template>
  <EmptyState v-if="error && noAccess(error)" kind="noaccess" />
  <EmptyState v-else-if="error && error.status !== 410 && !data" kind="error" :trace-id="error.trace_id" @action="load" />
  <p v-else-if="loading && !data" class="loading" role="status">載入中</p>
  <EmptyState v-else-if="data && !data.length" kind="none" @action="$emit('clear')" />
  <div v-else-if="data" class="table-wrap">
    <table class="table">
      <thead>
        <tr>
          <th scope="col">工單</th><th scope="col">狀態</th><th scope="col">期限</th><th scope="col">剩餘</th>
          <th scope="col">技師</th><th scope="col">追蹤人</th><th scope="col">標記</th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="r in data"
          :key="r.id"
          :data-row="r.display_key"
          :data-revision="r.revision"
          :class="{ selected: selected === r.id }"
          :aria-selected="selected === r.id"
          @click="selected = r.id"
          @focusin="selected = r.id"
        >
          <th scope="row"><NuxtLink :to="`/work-orders/${encodeURIComponent(r.id)}`">{{ r.display_key }}</NuxtLink></th>
          <td>
            {{ statusLabel(r.official_status) }}
            <span v-if="r.requested_status" class="pending">待生效：{{ statusLabel(r.requested_status) }}</span>
          </td>
          <td data-col="due">
            <AppTime v-if="r.due_at" :at="r.due_at" :reference="computedAt" />
            <span v-else class="unknown" title="來源未提供期限">{{ r.masked?.includes('due_at') ? '已遮罩' : '未知' }}</span>
          </td>
          <td class="num">{{ r.due_at && computedAt && r.official_status !== 'completed' ? remaining(r.due_at, computedAt) : '—' }}</td>
          <td :class="{ unknown: !r.technician }">{{ cell(r, 'technician') }}</td>
          <td data-col="tracker">{{ cell(r, 'tracker') }}</td>
          <td>
            <span v-for="f in r.flags" :key="f" class="flag" :class="`flag-${f}`">{{ CARD_LABEL[f] }}</span>
          </td>
        </tr>
      </tbody>
    </table>
    <button v-if="more" type="button" class="more" @click="pages++, load()">載入更多</button>
  </div>
</template>
