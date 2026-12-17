// 模擬 API：只供本機開發與瀏覽器測試，nuxt generate 的靜態產出不含這個檔。
// 回應形狀照 contracts/openapi.yaml；/me 是契約缺口，見 apps/console/README.md。
import type { EventStream } from 'h3'
import type { components } from '../../api.gen'
import { explorerGet } from './explorer'

type S = components['schemas']
type Order = S['WorkOrderSummary']
type Kind = S['CardKind']

const T0 = Date.parse('2026-12-15T01:50:12Z') // 台北 09:50:12
const KINDS: Kind[] = ['overdue', 'due_soon', 'shortage', 'writeback_pending', 'stale_sources', 'completed_today']
const iso = (ms: number) => new Date(ms).toISOString()

function fresh() {
  const orders: Order[] = [
    { id: 'o-1001', display_key: 'W-1001', site: 'A', official_status: 'in_progress', requested_status: null, due_at: '2026-12-15T02:30:00Z', tracker: null, technician: 'T7', revision: 17 },
  ]
  for (let i = 1; i <= 12; i++)
    orders.push({ id: `o-09${String(i).padStart(2, '0')}`, display_key: `W-09${String(i).padStart(2, '0')}`, site: 'A', official_status: 'completed', requested_status: null, due_at: '2026-12-15T01:00:00Z', tracker: null, technician: 'T3', revision: 4 })
  return {
    now: T0,
    role: 'supervisor' as 'supervisor' | 'auditor' | 'wallboard',
    fail: false, // 所有 API 回 503
    sseDown: false, // 串流回 503，逼前端改輪詢
    staleErp: false,
    unknownCard: false,
    orders,
    snapshots: new Map<string, { at: number, keys: Record<Kind, string[]> }>(),
    snapshotSeq: 0,
    seq: 0,
    minCursor: 0,
    log: [] as { id: number, data: S['StreamEvent'] }[],
    requests: 0,
  }
}

let st = fresh()
const streams = new Set<EventStream>()

function flags(o: Order): Kind[] {
  if (o.official_status === 'completed') return ['completed_today']
  if (o.official_status === 'cancelled' || !o.due_at) return []
  const left = Date.parse(o.due_at) - st.now
  return left < 0 ? ['overdue'] : left <= 3600_000 ? ['due_soon'] : []
}

function erpCovered() {
  return st.staleErp ? T0 - 192_000 : st.now - 14_000
}

function problem(status: number, code: string, title: string) {
  return { status, body: { type: 'about:blank', title, status, code, trace_id: 'demo-009', retryable: status >= 500 } }
}

const notFound = () => problem(404, 'not_found', '找不到這個項目')

function dashboard() {
  const keys = Object.fromEntries(KINDS.map(k => [k, [] as string[]])) as Record<Kind, string[]>
  for (const o of st.orders) if (o.site === 'A') for (const f of flags(o)) keys[f].push(o.id)
  const id = `snap-${++st.snapshotSeq}`
  st.snapshots.set(id, { at: st.now, keys })
  const stale = st.staleErp ? [{ source_id: 'erp', covered_at: iso(erpCovered()), threshold_seconds: 180 }] : []
  return {
    cards: KINDS.map(kind => kind === 'stale_sources'
      ? { kind, value: stale.length }
      : kind === 'shortage' && st.unknownCard
        ? { kind, value: null, unknown_reason: '庫存來源缺少對應明細' }
        : { kind, value: keys[kind].length }),
    snapshot_id: id,
    computed_at: iso(st.now),
    covered_at: { erp: iso(erpCovered()), shift: '2026-12-14T22:00:00Z' },
    stale_sources: stale,
    stream_cursor: String(st.seq),
  }
}

function detail(o: Order): S['WorkOrderDetail'] {
  const erp = { source: 'erp', source_version: '41', observed_at: iso(erpCovered()) }
  const privileged = st.role === 'supervisor'
  return {
    id: o.id,
    display_key: o.display_key,
    revision: o.revision,
    release_id: '42',
    fields: {
      status: { value: o.official_status, pending: o.requested_status ?? undefined, status: o.requested_status ? 'pending_review' : 'trusted', rule: '正式工單狀態以 ERP 為準', ...erp },
      due_at: { value: o.due_at, status: o.due_at ? 'trusted' : 'unknown', rule: o.due_at ? '期限以 ERP 為準' : '來源未提供期限', ...erp },
      technician: privileged ? { value: o.technician, status: 'trusted', rule: '技師占用以 ERP 為準', ...erp } : { status: 'masked' },
      tracker: { value: o.tracker, status: 'trusted', source: 'platform', rule: '追蹤人由平台指派，來源不清除' },
      customer: privileged ? { value: '宏遠機械', status: 'trusted', ...erp } : { status: 'masked' },
      estimated_cost: { status: 'masked' },
      part_eta: { status: 'unknown', rule: '來源未提供到料時間', ...erp },
    },
    links: [
      { type: 'site', id: 'A', relation: 'located_at' },
      { type: 'technician', id: o.technician ?? 'unknown', relation: 'occupies' },
      { type: 'stock_bucket', id: 'A-P1-B01', relation: 'consumes' },
    ],
    consumptions: [{ line_id: 'L1', bucket: 'A-P1-B01', qty: '2', uom: 'EA' }],
    evidence: [{ attachment_id: 'D8', version: 1, sha256: 'demo', scan_status: 'clean' }],
    open_action: null,
    timeline: [
      { at: '2026-12-15T01:12:00Z', kind: 'source_sync', actor: null, summary: 'ERP 同步 v41' },
    ],
    available_actions: [
      { name: 'assign', enabled: privileged, blocked_reason: privileged ? null : 'permission' },
      { name: 'simulate', enabled: privileged, blocked_reason: privileged ? null : 'permission' },
      { name: 'complete', enabled: false, blocked_reason: st.staleErp ? 'stale_source' : 'permission' },
    ],
  }
}

const sources = (): S['SourceHealth'][] => [
  { source_id: 'erp', status: st.staleErp ? 'stale' : 'fresh', last_heartbeat_at: iso(erpCovered() + 7000), covered_at: iso(erpCovered()), threshold_seconds: 180, active_version: 'v42', last_good_run_id: 'run-42', quarantined_rows: 0, affected_objects: 0 },
  { source_id: 'shift', status: 'fresh', last_heartbeat_at: '2026-12-14T22:00:10Z', covered_at: '2026-12-14T22:00:00Z', threshold_seconds: 93600, active_version: 'v15', last_good_run_id: 'run-15', quarantined_rows: 2, affected_objects: 2 },
]

const runs: Record<string, S['Run']> = {
  'run-42': { run_id: 'run-42', source_id: 'erp', mode: 'delta', state: 'published', counts: { received: 12, duplicates: 2, quarantined: 0 }, quarantine_reasons: [], version: 'v42', parent_version: 'v41', started_at: '2026-12-15T01:49:50Z', finished_at: '2026-12-15T01:49:58Z', covered_at: '2026-12-15T01:49:58Z' },
  'run-15': { run_id: 'run-15', source_id: 'shift', mode: 'full', state: 'published', counts: { received: 48, duplicates: 0, quarantined: 2 }, quarantine_reasons: ['同名不同人：2 列'], version: 'v15', parent_version: 'v14', started_at: '2026-12-14T22:00:00Z', finished_at: '2026-12-14T22:00:10Z', covered_at: '2026-12-14T22:00:00Z' },
}

/** 回傳 { status, body }。串流另由 openStream 處理。 */
export function mockGet(path: string, q: Record<string, any>) {
  st.requests++
  if (st.fail) return problem(503, 'dependency_unavailable', '依賴不可用')
  if (path === 'me') {
    return { status: 200, body: {
      user: { supervisor: 'M1', auditor: 'auditor', wallboard: 'wall' }[st.role],
      sites: [{ id: 'A', name: '台中 A', can_list_work_orders: st.role !== 'wallboard' }],
      can_view_sources: st.role === 'auditor',
    } }
  }
  const ex = explorerGet(path, q, st.orders, st.role, iso(erpCovered()))
  if (ex) return ex.body ? { status: 200, body: ex.body } : notFound()
  if (path === 'dashboard') return q.site && q.site !== 'A' ? notFound() : { status: 200, body: dashboard() }
  if (st.role === 'wallboard') return notFound()
  if (path === 'work-orders') {
    const snap = st.snapshots.get(String(q.snapshot_id))
    if (!snap) return problem(410, 'snapshot_expired', '快照已到期')
    const keys = q.filter ? snap.keys[q.filter as Kind] ?? [] : [...new Set(Object.values(snap.keys).flat())]
    const start = Number(q.cursor ?? 0), limit = Number(q.limit ?? 50)
    const items = keys.slice(start, start + limit).flatMap((id) => {
      const o = st.orders.find(o => o.id === id)
      return o ? [{ ...o, ...(st.role === 'supervisor' ? {} : { technician: null, masked: ['technician'] }), flags: flags(o) }] : []
    })
    return { status: 200, body: { items, next_cursor: start + limit < keys.length ? String(start + limit) : null } }
  }
  if (path.startsWith('work-orders/')) {
    const o = st.orders.find(o => o.id === decodeURIComponent(path.slice(12)) && o.site === 'A')
    return o ? { status: 200, body: detail(o), etag: `"${o.revision}"` } : notFound()
  }
  if (path === 'sources') return st.role === 'supervisor' ? notFound() : { status: 200, body: { items: sources() } }
  if (path.startsWith('runs/')) {
    const run = runs[path.slice(5)]
    return st.role === 'auditor' && run && (q.source_id === undefined || q.source_id === run.source_id)
      ? { status: 200, body: run } : notFound()
  }
  return notFound()
}

function push(data: Omit<S['StreamEvent'], 'event_id'>) {
  const id = ++st.seq
  const ev = { event_id: String(id), ...data }
  st.log.push({ id, data: ev })
  for (const s of streams) s.push({ id: String(id), event: ev.kind, data: JSON.stringify(ev) })
}

export function streamDown() {
  return st.fail || st.sseDown
}

export function openStream(stream: EventStream, cursor: string | undefined) {
  const from = cursor === undefined ? st.seq : Number(cursor)
  if (from < st.minCursor) {
    stream.push({ event: 'reset', data: '{}' })
  }
  else {
    for (const e of st.log) if (e.id > from) stream.push({ id: String(e.id), event: e.data.kind, data: JSON.stringify(e.data) })
  }
  streams.add(stream)
  const beat = setInterval(() => stream.push({ event: 'heartbeat', data: '{}' }), 5000)
  stream.onClosed(() => { clearInterval(beat); streams.delete(stream) })
}

/** 測試控制：POST /__mock */
export async function mockControl(c: any) {
  if (c.reset) { await dropStreams(); st = fresh() }
  if (c.set) Object.assign(st, c.set)
  if (c.advance) st.now += c.advance * 60_000
  if (c.add) st.orders.unshift(c.add)
  if (c.patch) {
    const o = st.orders.find(o => o.id === c.patch.id)!
    Object.assign(o, c.patch, { revision: o.revision + 1 })
    push({ kind: 'object_changed', object_id: o.id, revision: o.revision })
  }
  if (c.set || c.advance || c.add || c.patch) push({ kind: 'metrics_changed', object_id: 'A', revision: st.seq + 1 })
  for (const e of c.emit ?? []) push(e)
  if (c.expireSnapshots) st.snapshots.clear()
  if (c.expireCursor) st.minCursor = st.seq + 1
  if (c.drop) await dropStreams()
  return { seq: st.seq, requests: st.requests, streams: streams.size }
}

async function dropStreams() {
  await Promise.all([...streams].map(s => s.close()))
  streams.clear()
}
