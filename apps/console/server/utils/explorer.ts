// 模擬 API 的 Explorer 部分：類型定義，以及由工單推導出的物件圖。只供本機開發與瀏覽器測試。
import type { components } from '../../api.gen'

type S = components['schemas']
type Obj = S['ObjectSummary']
type Edge = [fromType: string, fromId: string, link: string, toType: string, toId: string]
export type Role = 'supervisor' | 'auditor' | 'wallboard'

const prop = (api_name: string, display_name: string, type: S['PropertyType']['type'] = 'string', sensitivity?: 'pii' | 'amount'): S['PropertyType'] =>
  ({ api_name, display_name, type, ...(sensitivity ? { sensitivity } : {}) })
const param = (api_name: string, type: string, required: boolean, description: string): S['ActionParameter'] => ({ api_name, type, required, description })

const ONTOLOGY: S['Ontology'] = {
  object_types: [
    { api_name: 'work_order', display_name: '工單', primary_key: 'display_key', description: '維修工單。狀態與期限以 ERP 為準', properties: [prop('display_key', '工單編號'), prop('status', '狀態'), prop('due_at', '期限', 'timestamp'), prop('site', '據點'), prop('technician', '技師', 'string', 'pii'), prop('tracker', '追蹤人')] },
    { api_name: 'technician', display_name: '技師', primary_key: 'name', description: '工單上占用的技師', properties: [prop('name', '技師', 'string', 'pii'), prop('site', '據點')] },
    { api_name: 'site', display_name: '據點', primary_key: 'code', description: '維修據點與倉庫', properties: [prop('code', '代碼'), prop('name', '名稱')] },
    { api_name: 'stock_bucket', display_name: '倉料批', primary_key: 'bucket', description: '倉庫、料號、批號為一格的帳面庫存', properties: [prop('bucket', '倉料批'), prop('warehouse', '倉庫'), prop('sku', '料號'), prop('lot', '批號'), prop('base_uom', '基本單位'), prop('on_hand', '帳面量', 'decimal'), prop('reserved', '已保留', 'decimal')] },
    { api_name: 'evidence', display_name: '證據', primary_key: 'attachment', description: '完工佐證附件', properties: [prop('attachment', '附件'), prop('version', '版本', 'integer'), prop('scan_status', '掃描狀態'), prop('uploaded_by', '上傳者'), prop('uploaded_at', '上傳時間', 'timestamp')] },
    { api_name: 'invoice_draft', display_name: '發票草稿', primary_key: 'number', description: '完工後產生的發票草稿，不是法定發票', properties: [prop('number', '草稿編號'), prop('amount', '金額', 'decimal', 'amount')] },
  ],
  link_types: [
    { api_name: 'assigned_to', display_name: '派給技師', from: 'work_order', to: 'technician' },
    { api_name: 'at_site', display_name: '所在據點', from: 'work_order', to: 'site' },
    { api_name: 'consumes', display_name: '耗用倉料批', from: 'work_order', to: 'stock_bucket' },
    { api_name: 'has_evidence', display_name: '有證據', from: 'work_order', to: 'evidence' },
    { api_name: 'has_draft', display_name: '有發票草稿', from: 'work_order', to: 'invoice_draft' },
  ],
  action_types: [
    { api_name: 'assign', display_name: '指派追蹤人', description: '指派追蹤人。只改平台欄位，不寫 ERP', object_type: 'work_order', status: 'planned', writes_erp: false, parameters: [param('assignee', 'string', true, '追蹤人'), param('reason', 'string', true, '原因，最多 500 字')] },
    { api_name: 'simulate', display_name: '試算', description: '試算耗料。不占料、不送 ERP，10 分鐘到期', object_type: 'work_order', status: 'planned', writes_erp: false, parameters: [param('work_order_id', 'string', true, '工單'), param('lines', 'ConsumptionLine[]', true, '耗料行'), param('versions', 'VersionSet', true, '試算依據的資料版本')] },
    { api_name: 'complete', display_name: '提出完工', description: '提出完工。覆核後由 worker 過帳到 ERP，再回讀確認', object_type: 'work_order', status: 'planned', writes_erp: true, parameters: [param('scenario_id', 'string', true, '試算編號'), param('erp_version', 'string', true, '提案依據的 ERP 版本'), param('technician', 'string', true, '技師'), param('lines', 'ConsumptionLine[]', true, '耗料行'), param('evidence_ids', 'string[]', true, '佐證附件'), param('reason', 'string', true, '原因，最多 500 字')] },
    { api_name: 'decide', display_name: '覆核', description: '核准或退回提案。核准者不得為提案者', object_type: 'work_order', status: 'planned', writes_erp: false, parameters: [param('decision', 'approve | reject', true, '決定'), param('reason', 'string', true, '原因，最多 500 字'), param('proposal_hash', 'string', true, '所覆核提案的雜湊')] },
    { api_name: 'reconcile', display_name: '查單', description: '建立查單工作。只查詢，不送過帳', object_type: 'work_order', status: 'planned', writes_erp: false, parameters: [param('reason', 'string', true, '原因，最多 500 字')] },
  ],
}

// 非工單物件的可見性繼承自工單：稽核看不到技師物件，大螢幕什麼都看不到。
function graph(orders: S['WorkOrderSummary'][], role: Role) {
  const objs: Obj[] = [], edges: Edge[] = []
  if (role === 'wallboard') return { objs, edges }
  const pii = role === 'supervisor'
  objs.push({ type: 'site', id: 'A', display_key: 'A', properties: { code: 'A', name: '台中 A' } })
  for (const o of orders.filter(o => o.site === 'A')) {
    objs.push({ type: 'work_order', id: o.id, display_key: o.display_key, revision: o.revision, properties: { display_key: o.display_key, status: o.official_status, due_at: o.due_at ?? null, site: o.site, technician: pii ? o.technician ?? null : null, tracker: o.tracker ?? null }, ...(pii ? {} : { masked: ['technician'] }) })
    edges.push(['work_order', o.id, 'at_site', 'site', 'A'])
    if (pii && o.technician) {
      const id = `t-${o.technician}`
      if (!objs.some(x => x.type === 'technician' && x.id === id)) objs.push({ type: 'technician', id, display_key: o.technician, properties: { name: o.technician, site: 'A' } })
      edges.push(['work_order', o.id, 'assigned_to', 'technician', id])
    }
  }
  if (objs.some(x => x.id === 'o-1001')) {
    objs.push({ type: 'stock_bucket', id: 'b-A-P1-B01', display_key: 'A-P1-B01', properties: { bucket: 'A-P1-B01', warehouse: 'A', sku: 'P1', lot: 'B01', base_uom: 'EA', on_hand: '10', reserved: '3' } })
    objs.push({ type: 'evidence', id: 'D8', display_key: 'D8', properties: { attachment: 'D8', version: '1', scan_status: 'clean', uploaded_by: 'T7', uploaded_at: '2026-12-15T01:50:00Z' } })
    edges.push(['work_order', 'o-1001', 'consumes', 'stock_bucket', 'b-A-P1-B01'], ['work_order', 'o-1001', 'has_evidence', 'evidence', 'D8'])
  }
  return { objs, edges }
}

/** 處理 ontology、objects、objects/{type}/{id}；不是這三條路徑時回 undefined。body 為 null 表示 404。 */
export function explorerGet(path: string, q: Record<string, any>, orders: S['WorkOrderSummary'][], role: Role, observedAt: string): { body: unknown } | undefined {
  const { objs, edges } = graph(orders, role)
  if (path === 'ontology')
    return { body: { ...ONTOLOGY, object_types: ONTOLOGY.object_types.map(t => ({ ...t, count: objs.filter(o => o.type === t.api_name).length })) } }
  if (path === 'objects') {
    if (!ONTOLOGY.object_types.some(t => t.api_name === q.type)) return { body: null }
    const all = objs.filter(o => o.type === q.type).sort((a, b) => a.display_key.localeCompare(b.display_key))
    const start = Number(q.cursor ?? 0), limit = Number(q.limit ?? 50)
    return { body: { items: all.slice(start, start + limit), next_cursor: start + limit < all.length ? String(start + limit) : null } }
  }
  if (!path.startsWith('objects/')) return
  const [type = '', id = ''] = path.slice(8).split('/').map(decodeURIComponent)
  const o = objs.find(x => x.type === type && x.id === id)
  if (!o) return { body: null }
  const ref = (t: string, i: string) => ({ type: t, id: i, display_key: objs.find(x => x.type === t && x.id === i)!.display_key })
  const detail: S['ObjectDetail'] = {
    type, id, display_key: o.display_key, revision: o.revision ?? null,
    properties: Object.fromEntries(Object.entries(o.properties).map(([k, v]): [string, S['FieldValue']] => [k, o.masked?.includes(k)
      ? { status: 'masked' }
      : v === null ? { status: 'unknown', rule: '來源未提供' } : { value: v, status: 'trusted', source: 'erp', observed_at: observedAt }])),
    links: [
      ...edges.filter(e => e[0] === type && e[1] === id).map(e => ({ link_type: e[2], direction: 'out' as const, object: ref(e[3], e[4]) })),
      ...edges.filter(e => e[3] === type && e[4] === id).map(e => ({ link_type: e[2], direction: 'in' as const, object: ref(e[0], e[1]) })),
    ],
  }
  return { body: detail }
}
