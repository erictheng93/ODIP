<script setup lang="ts">
import type { S } from '~/utils/format'

// 類型定義全部來自 GET /ontology，這一頁不寫死任何類型。
const { data, error, loading, load } = useLoad<S['Ontology']>(() => apiGet('/ontology'))
load()

const TABS = [['object', '物件類型'], ['action', '動作類型'], ['link', '連結類型']] as const
const tab = ref<typeof TABS[number][0]>('object')
const name = (api: string) => data.value?.object_types.find(t => t.api_name === api)?.display_name ?? api
</script>

<template>
  <div>
    <header class="page-head">
      <h1>Ontology Explorer</h1>
      <p class="page-sub">系統認得的物件、物件之間的連結，以及可對物件執行的動作</p>
    </header>
    <EmptyState v-if="error && noAccess(error)" kind="noaccess" />
    <EmptyState v-else-if="error && !data" kind="error" :trace-id="error.trace_id" @action="load" />
    <p v-else-if="loading || !data" class="loading" role="status">載入中</p>
    <div v-else class="two-panel">
      <aside class="panel">
        <span class="btn btn-primary" aria-current="true">維修工單營運</span>
      </aside>
      <section>
        <div class="tabs" role="tablist" aria-label="定義種類">
          <button v-for="[k, label] in TABS" :id="`tab-${k}`" :key="k" type="button" role="tab" :aria-selected="tab === k" @click="tab = k">{{ label }}</button>
        </div>
        <div class="table-wrap" role="tabpanel" :aria-labelledby="`tab-${tab}`">
          <table v-if="tab === 'object'" class="table grid">
            <thead><tr><th>API 名稱</th><th>顯示名稱</th><th>主鍵</th><th>屬性</th><th>物件數</th><th>說明</th></tr></thead>
            <tbody>
              <tr v-for="t in data.object_types" :key="t.api_name" :data-type="t.api_name">
                <th scope="row"><NuxtLink :to="{ path: '/objects', query: { type: t.api_name } }"><code>{{ t.api_name }}</code></NuxtLink></th>
                <td>{{ t.display_name }}</td>
                <td><code>{{ t.primary_key }}</code></td>
                <td class="num">{{ t.properties.length }}</td>
                <td class="num"><span v-if="t.count == null" class="unknown">未知</span><template v-else>{{ t.count }}</template></td>
                <td class="wrap">{{ t.description }}</td>
              </tr>
            </tbody>
          </table>
          <table v-else-if="tab === 'action'" class="table grid">
            <thead><tr><th>API 名稱</th><th>顯示名稱</th><th>對象</th><th>參數</th><th>寫入 ERP</th><th>說明</th></tr></thead>
            <tbody>
              <tr v-for="a in data.action_types" :key="a.api_name">
                <th scope="row"><NuxtLink :to="{ path: '/actions', hash: `#${a.api_name}` }"><code>{{ a.api_name }}</code></NuxtLink></th>
                <td>{{ a.display_name }}</td>
                <td>{{ name(a.object_type) }}</td>
                <td class="num">{{ a.parameters.length }}</td>
                <td>{{ a.writes_erp ? '是' : '否' }}</td>
                <td class="wrap">{{ a.description }}</td>
              </tr>
            </tbody>
          </table>
          <table v-else class="table grid">
            <thead><tr><th>API 名稱</th><th>顯示名稱</th><th>從</th><th>到</th></tr></thead>
            <tbody>
              <tr v-for="l in data.link_types" :key="l.api_name">
                <th scope="row"><code>{{ l.api_name }}</code></th>
                <td>{{ l.display_name }}</td>
                <td>{{ name(l.from) }}</td>
                <td>{{ name(l.to) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>
  </div>
</template>
