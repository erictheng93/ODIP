<script setup lang="ts">
import type { CardKind } from '~/utils/format'

const { me, site, ready } = useSession()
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
    <header class="block-head page-head">
      <div>
        <h1>總覽</h1>
        <p class="page-sub">本據點的工單、缺料與資料新鮮度</p>
      </div>
      <button type="button" @click="load">重新整理</button>
    </header>
    <EmptyState v-if="error && noAccess(error)" kind="noaccess" />
    <EmptyState v-else-if="error && !data" kind="error" :trace-id="error.trace_id" @action="load" />
    <p v-else-if="loading || !data" class="loading" role="status">載入中</p>
    <template v-else>
      <EmptyState v-for="s in data.stale_sources" :key="s.source_id" kind="stale" :stale="s" />
      <CardStrip :dashboard="data" :active="focus" />
      <div class="dash">
        <section :aria-labelledby="'list-title'">
          <header class="block-head">
            <h2 id="list-title">{{ CARD_LABEL[focus] }}</h2>
            <span class="block-meta">快照 <AppTime :at="data.computed_at" seconds /></span>
          </header>
          <WorkOrderList :snapshot-id="data.snapshot_id" :filter="focus" :computed-at="data.computed_at" @clear="load" />
        </section>
        <nav class="panel quick" aria-labelledby="quick-title">
          <h2 id="quick-title">快捷操作</h2>
          <NuxtLink class="btn btn-primary" :to="{ path: '/objects', query: { type: 'work_order' } }">瀏覽全部工單</NuxtLink>
          <NuxtLink class="btn" to="/ontology">物件與動作定義</NuxtLink>
          <NuxtLink class="btn" to="/actions">Action Explorer</NuxtLink>
          <NuxtLink v-if="me?.can_view_sources" class="btn" to="/sources">資料健康</NuxtLink>
          <NuxtLink v-if="site" class="btn" :to="{ path: '/wallboard', query: { site } }">唯讀大螢幕</NuxtLink>
        </nav>
      </div>
    </template>
  </div>
</template>
