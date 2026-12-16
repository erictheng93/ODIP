<script setup lang="ts">
import type { S } from '~/utils/format'

// 左欄與表格欄位全部由 GET /ontology 的定義產生；?type= 選類型，?id= 看單一物件。
type Page = { items: S['ObjectSummary'][], next_cursor?: string | null }
type View = { key: string, list?: Page, detail?: S['ObjectDetail'] }

const route = useRoute()
const q = (k: string) => (typeof route.query[k] === 'string' ? route.query[k] as string : '')

const ont = useLoad<S['Ontology']>(() => apiGet('/ontology'))
ont.load()
const type = computed(() => q('type') || ont.data.value?.object_types[0]?.api_name || '')
const id = computed(() => q('id'))
const def = computed(() => ont.data.value?.object_types.find(t => t.api_name === type.value))
const key = computed(() => `${type.value}/${id.value}`)

const enc = encodeURIComponent
const view = useLoad<View>(async () => {
  const k = key.value
  if (!type.value) return { key: k }
  return id.value
    ? { key: k, detail: await apiGet<S['ObjectDetail']>(`/objects/${enc(type.value)}/${enc(id.value)}`) }
    // ponytail: 只取第一頁 100 筆，超過時畫面會說明；需要時再加分頁或搜尋。
    : { key: k, list: await apiGet<Page>('/objects', { type: type.value, limit: 100 }) }
})
watch(key, view.load, { immediate: true })
const shown = computed(() => (view.data.value?.key === key.value ? view.data.value : null))

function cell(p: S['PropertyType'], v: string) {
  if (p.api_name === 'status') return statusLabel(v)
  return p.type === 'timestamp' ? taipei(v, false, '1970-01-01T00:00:00Z') : v
}
const typeName = (api: string) => ont.data.value?.object_types.find(t => t.api_name === api)?.display_name ?? api
const linkName = (api: string) => ont.data.value?.link_types.find(l => l.api_name === api)?.display_name ?? api
const groups = computed(() => {
  const out = new Map<string, S['ObjectLink'][]>()
  for (const l of shown.value?.detail?.links ?? []) out.set(l.link_type, [...(out.get(l.link_type) ?? []), l])
  return [...out]
})
</script>

<template>
  <div>
    <header class="page-head">
      <h1>Object Explorer</h1>
      <p class="page-sub">依類型瀏覽你看得到的物件與它們之間的連結</p>
    </header>
    <EmptyState v-if="ont.error.value && noAccess(ont.error.value)" kind="noaccess" />
    <EmptyState v-else-if="ont.error.value && !ont.data.value" kind="error" :trace-id="ont.error.value.trace_id" @action="ont.load" />
    <p v-else-if="!ont.data.value" class="loading" role="status">載入中</p>
    <div v-else class="two-panel">
      <nav class="panel types" aria-labelledby="types-title">
        <h2 id="types-title">物件類型</h2>
        <NuxtLink v-for="t in ont.data.value.object_types" :key="t.api_name" :to="{ query: { type: t.api_name } }" :aria-current="t.api_name === type ? 'true' : undefined" :data-type="t.api_name">
          {{ t.display_name }}
          <span class="pill num" :class="{ unknown: t.count == null }">{{ t.count ?? '未知' }}</span>
        </NuxtLink>
      </nav>

      <section>
        <EmptyState v-if="view.error.value && noAccess(view.error.value)" kind="noaccess" />
        <EmptyState v-else-if="view.error.value && !shown" kind="error" :trace-id="view.error.value.trace_id" @action="view.load" />
        <p v-else-if="!shown || !def" class="loading" role="status">載入中</p>

        <template v-else-if="shown.detail">
          <p class="back"><NuxtLink :to="{ query: { type } }">← 回到{{ def.display_name }}清單</NuxtLink></p>
          <article class="panel" data-object>
            <header class="block-head">
              <h2>{{ def.display_name }} <span class="flag flag-key">{{ shown.detail.display_key }}</span></h2>
              <span class="block-meta">
                <template v-if="shown.detail.revision != null">revision {{ shown.detail.revision }}</template>
                <NuxtLink v-if="type === 'work_order'" class="btn" :to="`/work-orders/${enc(shown.detail.id)}`">開啟工單頁</NuxtLink>
              </span>
            </header>
            <h3>屬性</h3>
            <FieldRow v-for="p in def.properties.filter(p => p.api_name in shown!.detail!.properties)" :key="p.api_name" :name="p.api_name" :label="p.display_name" :field="shown.detail.properties[p.api_name]!" />
            <p class="hint">點屬性看來源</p>
          </article>
          <article class="panel" aria-labelledby="links-title">
            <h2 id="links-title">相連物件</h2>
            <p v-if="!groups.length" class="hint">沒有你看得到的相連物件</p>
            <div v-for="[lt, links] in groups" :key="lt" class="link-group" :data-link="lt">
              <h3>{{ linkName(lt) }} <span class="pill num">{{ links.length }}</span></h3>
              <ul class="chips">
                <li v-for="l in links" :key="l.object.type + l.object.id">
                  <NuxtLink :to="{ query: { type: l.object.type, id: l.object.id } }">{{ typeName(l.object.type) }} {{ l.object.display_key }}</NuxtLink>
                </li>
              </ul>
            </div>
          </article>
        </template>

        <template v-else-if="shown.list">
          <EmptyState v-if="!shown.list.items.length" kind="none" />
          <div v-else class="table-wrap">
            <table class="table grid">
              <thead><tr><th v-for="p in def.properties" :key="p.api_name">{{ p.display_name }}</th></tr></thead>
              <tbody>
                <tr v-for="o in shown.list.items" :key="o.id" :data-object-row="o.display_key">
                  <component :is="i ? 'td' : 'th'" v-for="(p, i) in def.properties" :key="p.api_name" :class="{ num: p.type === 'decimal' || p.type === 'integer' }">
                    <span v-if="o.masked?.includes(p.api_name)" class="masked">已遮罩</span>
                    <template v-else-if="!(p.api_name in o.properties)">—</template>
                    <span v-else-if="o.properties[p.api_name] == null" class="unknown">未知</span>
                    <NuxtLink v-else-if="!i" :to="{ query: { type, id: o.id } }">{{ cell(p, o.properties[p.api_name]!) }}</NuxtLink>
                    <template v-else>{{ cell(p, o.properties[p.api_name]!) }}</template>
                  </component>
                </tr>
              </tbody>
            </table>
          </div>
          <p class="strip-note">
            {{ shown.list.items.length }} 個物件<template v-if="shown.list.next_cursor">，只顯示前 {{ shown.list.items.length }} 個</template>
          </p>
        </template>
      </section>
    </div>
  </div>
</template>
