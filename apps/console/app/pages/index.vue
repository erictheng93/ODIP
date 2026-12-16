<script setup lang="ts">
import type { CardKind } from '~/utils/format'

const { site, ready } = useSession()
const { data, error, loading, load } = useDashboard(site)
ready?.then(load)
watch(site, (now, was) => was && load())

// 下方清單預設顯示最急的一張非零卡；全為零時顯示即將到期。
const focus = computed<CardKind>(() =>
  (['overdue', 'due_soon', 'shortage', 'writeback_pending'] as CardKind[])
    .find(k => data.value?.cards.find(c => c.kind === k)?.value) ?? 'due_soon')
</script>

<template>
  <div>
    <h1 class="sr">總覽</h1>
    <EmptyState v-if="error && noAccess(error)" kind="noaccess" />
    <EmptyState v-else-if="error && !data" kind="error" :trace-id="error.trace_id" @action="load" />
    <p v-else-if="loading || !data" class="loading" role="status">載入中</p>
    <template v-else>
      <EmptyState v-for="s in data.stale_sources" :key="s.source_id" kind="stale" :stale="s" />
      <CardStrip :dashboard="data" :active="focus" />
      <section class="block" :aria-labelledby="'list-title'">
        <header class="block-head">
          <h2 id="list-title">{{ CARD_LABEL[focus] }}</h2>
          <span class="block-meta">快照 <AppTime :at="data.computed_at" seconds /></span>
        </header>
        <WorkOrderList :snapshot-id="data.snapshot_id" :filter="focus" :computed-at="data.computed_at" @clear="load" />
      </section>
    </template>
  </div>
</template>
