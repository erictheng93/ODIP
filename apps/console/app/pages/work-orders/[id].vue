<script setup lang="ts">
import type { S } from '~/utils/format'

const route = useRoute()
const { me } = useSession()
const id = computed(() => String(route.params.id))

const { data, error, loading, load } = useLoad<S['WorkOrderDetail']>(
  () => apiGet(`/work-orders/${encodeURIComponent(id.value)}`, { include: 'links,consumptions,evidence,actions,timeline,provenance' }),
  { on: ev => ev.kind === 'source_changed' || ev.object_id === id.value, newer: (next, prev) => next.id !== prev.id || next.revision >= prev.revision },
)
watch(id, load, { immediate: true })

const ORDER = ['status', 'due_at', 'tracker', 'technician', 'customer']
const fields = computed(() => {
  const f = data.value?.fields ?? {}
  return [...ORDER.filter(k => k in f), ...Object.keys(f).filter(k => !ORDER.includes(k)).sort()]
})

const ACTION: Record<string, string> = { assign: '指派追蹤人', simulate: '試算', complete: '提出完工', decide: '覆核', reconcile: '查單' }
const BLOCKED: Record<string, string> = {
  stale_source: '來源資料過期', permission: '權限不足', version: '版本已變動',
  conflict: '有未決衝突', open_action: '已有待覆核的提案', frozen: '物件已凍結',
}
const LINK: Record<string, string> = { site: '據點', technician: '技師', stock_bucket: '倉料批', evidence: '證據', invoice_draft: '發票草稿', action: '操作' }
const SCAN: Record<string, string> = { pending: '待掃描', clean: '已掃描', rejected: '掃描未通過' }
</script>

<template>
  <EmptyState v-if="error && noAccess(error)" kind="noaccess" />
  <EmptyState v-else-if="error && !data" kind="error" :trace-id="error.trace_id" @action="load" />
  <p v-else-if="loading || !data" class="loading" role="status">載入中</p>
  <article v-else class="detail">
    <header class="block-head page-head">
      <h1>
        {{ data.display_key }}
        <span class="detail-status">{{ statusLabel(data.fields.status?.value) }}</span>
        <span v-if="data.fields.status?.pending" class="pending">→ 待覆核：{{ statusLabel(data.fields.status.pending) }}</span>
      </h1>
      <span class="block-meta" data-revision>revision {{ data.revision }}</span>
    </header>

    <div class="cols">
      <section aria-labelledby="h-fields">
        <h2 id="h-fields">正式值與待生效</h2>
        <FieldRow v-for="k in fields" :key="k" :name="k" :field="data.fields[k]!" />
        <p class="hint">點欄位看來源</p>
      </section>

      <section aria-labelledby="h-links">
        <h2 id="h-links">關聯與耗料</h2>
        <dl class="pairs">
          <template v-for="l in data.links ?? []" :key="l.type + l.id">
            <dt>{{ LINK[l.type] ?? l.type }}</dt><dd>{{ l.type === 'site' ? me?.sites.find(s => s.id === l.id)?.name ?? l.id : l.id }}</dd>
          </template>
        </dl>
        <h3>耗料</h3>
        <p v-if="!data.consumptions" class="hint unknown">未知，伺服器尚未提供</p>
        <p v-else-if="!data.consumptions.length" class="hint">沒有耗料行</p>
        <ul v-else class="plain">
          <li v-for="c in data.consumptions" :key="c.line_id">{{ c.line_id }}　{{ c.bucket }}　<span class="num">{{ c.qty }}</span> {{ c.uom }}</li>
        </ul>
        <h3>證據</h3>
        <p v-if="!data.evidence" class="hint unknown">未知，伺服器尚未提供</p>
        <p v-else-if="!data.evidence.length" class="hint">沒有證據</p>
        <ul v-else class="plain">
          <li v-for="e in data.evidence" :key="e.attachment_id">{{ e.attachment_id }}　{{ SCAN[e.scan_status] }}　版本 {{ e.version }}</li>
        </ul>
      </section>

      <section aria-labelledby="h-actions">
        <h2 id="h-actions">操作</h2>
        <!-- 本批為唯讀：只列出每個動作目前可否使用與原因，按鈕在後續批次加入。 -->
        <ul class="plain actions">
          <li v-for="a in data.available_actions" :key="a.name" :data-action="a.name" :data-enabled="a.enabled">
            <span>{{ ACTION[a.name] ?? a.name }}</span>
            <span v-if="a.enabled" class="ok">可用</span>
            <span v-else class="blocked">已停用：{{ a.blocked_reason ? BLOCKED[a.blocked_reason] ?? a.blocked_reason : '原因未提供' }}</span>
          </li>
        </ul>
        <h3>時間軸</h3>
        <p v-if="!data.timeline" class="hint unknown">未知，伺服器尚未提供</p>
        <p v-else-if="!data.timeline.length" class="hint">沒有紀錄</p>
        <ol v-else class="plain timeline">
          <li v-for="(t, i) in data.timeline" :key="i">
            <AppTime :at="t.at" /> <template v-if="t.actor">{{ t.actor }}　</template>{{ t.summary ?? t.kind }}
          </li>
        </ol>
      </section>
    </div>
  </article>
</template>
