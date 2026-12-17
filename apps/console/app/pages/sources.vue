<script setup lang="ts">
import type { S } from '~/utils/format'

const { data, error, loading, load } = useLoad<{ items: S['SourceHealth'][] }>(() => apiGet('/sources'), {
  on: ev => ev.kind === 'source_changed' || ev.kind === 'metrics_changed',
})
load()

const STATUS: Record<S['SourceHealth']['status'], string> = { fresh: '正常', stale: '過期', failing: '失敗', unknown: '未知' }
const RUN: Record<S['Run']['state'], string> = { running: '執行中', landed: '已落地', built: '已建置', published: '已發佈', quarantined: '已隔離', failed: '失敗' }

// 展開看上一個成功版本
const open = ref<string | null>(null)
const run = shallowRef<S['Run'] | null>(null)
const runError = ref(false)
const selectedRun = computed(() => data.value?.items.find(s => s.source_id === open.value)?.last_good_run_id)
watch([open, selectedRun], async ([source, id], _, onCleanup) => {
  run.value = null
  runError.value = false
  if (!source || !id) return
  let current = true
  onCleanup(() => { current = false })
  try {
    const result = await apiGet<S['Run']>(`/runs/${encodeURIComponent(id)}`, { source_id: source })
    if (current) run.value = result
  }
  catch {
    if (current) runError.value = true
  }
})
</script>

<template>
  <div>
    <header class="block-head page-head"><h1>資料健康</h1></header>
    <EmptyState v-if="error && noAccess(error)" kind="noaccess" />
    <EmptyState v-else-if="error && !data" kind="error" :trace-id="error.trace_id" @action="load" />
    <p v-else-if="loading || !data" class="loading" role="status">載入中</p>
    <div v-else class="table-wrap">
      <table class="table">
        <thead>
          <tr>
            <th scope="col">來源</th><th scope="col">狀態</th><th scope="col">最後心跳</th><th scope="col">成功水位</th>
            <th scope="col">版本</th><th scope="col">隔離列</th><th scope="col">受影響物件</th><th scope="col">上次成功版</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="s in data.items" :key="s.source_id">
            <tr :data-source="s.source_id">
              <th scope="row">{{ sourceLabel(s.source_id) }}</th>
              <td><span class="flag" :class="`flag-src-${s.status}`">{{ STATUS[s.status] }}</span></td>
              <td><AppTime v-if="s.last_heartbeat_at" :at="s.last_heartbeat_at" seconds :reference="new Date().toISOString()" /><span v-else class="unknown">未知</span></td>
              <td><AppTime v-if="s.covered_at" :at="s.covered_at" seconds :reference="new Date().toISOString()" /><span v-else class="unknown">未知</span></td>
              <td>{{ s.active_version ?? '未知' }}</td>
              <td class="num">{{ s.quarantined_rows ?? '未知' }}</td>
              <td class="num">{{ s.affected_objects ?? '未知' }}</td>
              <td>
                <button v-if="s.last_good_run_id" type="button" :aria-expanded="open === s.source_id" @click="open = open === s.source_id ? null : s.source_id">{{ s.last_good_run_id }}</button>
                <span v-else>沒有</span>
              </td>
            </tr>
            <tr v-if="open === s.source_id && selectedRun" class="run">
              <td colspan="8">
                <p v-if="runError" role="alert">無法載入這次建置</p>
                <p v-else-if="!run" role="status">載入中</p>
                <dl v-else class="pairs">
                  <dt>建置</dt><dd>{{ run.run_id }}（{{ run.mode === 'full' ? '全量' : '增量' }}，{{ RUN[run.state] }}）</dd>
                  <dt>版本</dt><dd>{{ run.version ?? '未知' }}<template v-if="run.parent_version">，前版 {{ run.parent_version }}</template></dd>
                  <dt>接收／重複／隔離</dt><dd class="num">{{ run.counts?.received ?? '未知' }}／{{ run.counts?.duplicates ?? '未知' }}／{{ run.counts?.quarantined ?? '未知' }}</dd>
                  <dt>隔離原因</dt><dd>{{ run.quarantine_reasons?.length ? run.quarantine_reasons.join('；') : '無' }}</dd>
                  <dt>完成時間</dt><dd><AppTime v-if="run.finished_at" :at="run.finished_at" seconds :reference="new Date().toISOString()" /><template v-else>未完成</template></dd>
                </dl>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>
  </div>
</template>
