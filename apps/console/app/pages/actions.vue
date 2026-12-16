<script setup lang="ts">
import type { S } from '~/utils/format'

// 動作與參數全部來自 GET /ontology。
const route = useRoute()
const { data, error, loading, load } = useLoad<S['Ontology']>(() => apiGet('/ontology'))
load()

const filter = ref('')
const shown = computed(() => (data.value?.action_types ?? []).filter(a =>
  !filter.value || `${a.api_name} ${a.display_name} ${a.description}`.toLowerCase().includes(filter.value.toLowerCase())))
const typeName = (api: string) => data.value?.object_types.find(t => t.api_name === api)?.display_name ?? api
</script>

<template>
  <div>
    <header class="page-head">
      <h1>Action Explorer</h1>
      <p class="page-sub">可對物件執行的動作、它們的參數與目前是否開放</p>
    </header>
    <EmptyState v-if="error && noAccess(error)" kind="noaccess" />
    <EmptyState v-else-if="error && !data" kind="error" :trace-id="error.trace_id" @action="load" />
    <p v-else-if="loading || !data" class="loading" role="status">載入中</p>
    <template v-else>
      <label class="toolbar">
        <span class="sr">篩選動作</span>
        <input v-model="filter" type="search" placeholder="篩選動作…">
      </label>
      <EmptyState v-if="!shown.length" kind="none" />
      <details v-for="a in shown" :id="a.api_name" :key="a.api_name" class="panel action" :open="route.hash === `#${a.api_name}`" :data-action="a.api_name">
        <summary>
          <span class="action-title">
            <strong>{{ a.display_name }}</strong> <code>{{ a.api_name }}</code>
            <span class="flag" :class="a.status === 'active' ? 'flag-src-fresh' : 'flag-stale'">{{ a.status === 'active' ? '已開放' : '尚未開放' }}</span>
            <span v-if="a.writes_erp" class="flag flag-conflict">會寫入 ERP</span>
          </span>
          <span class="pill">{{ a.parameters.length }} 個參數</span>
          <span class="action-desc">{{ a.description }}（對象：{{ typeName(a.object_type) }}）</span>
        </summary>
        <table class="table grid">
          <thead><tr><th>參數</th><th>型別</th><th>必填</th><th>說明</th></tr></thead>
          <tbody>
            <tr v-for="p in a.parameters" :key="p.api_name">
              <th scope="row"><code>{{ p.api_name }}</code></th>
              <td><span class="flag">{{ p.type }}</span></td>
              <td>{{ p.required ? '是' : '否' }}</td>
              <td class="wrap">{{ p.description }}</td>
            </tr>
          </tbody>
        </table>
        <!-- ponytail: 表單只呈現參數，沒有送出邏輯。寫入端點（批次 5–7）實作後，在這裡接上 Idempotency-Key 與 If-Match 再啟用。 -->
        <fieldset class="form" disabled>
          <legend>執行動作</legend>
          <p class="notice">這個動作的寫入端點尚未實作，目前不能從這裡執行</p>
          <label v-for="p in a.parameters" :key="p.api_name">
            <span><code>{{ p.api_name }}</code> <span v-if="p.required" class="flag flag-key">必填</span><small>{{ p.type }}</small></span>
            <input type="text" :placeholder="p.description">
          </label>
          <button type="button" class="btn btn-primary">執行</button>
        </fieldset>
      </details>
    </template>
  </div>
</template>
