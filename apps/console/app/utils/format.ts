import type { components } from '~~/api.gen'

export type S = components['schemas']
export type CardKind = S['CardKind']

export const CARD_KINDS: CardKind[] = ['overdue', 'due_soon', 'shortage', 'writeback_pending', 'stale_sources', 'completed_today']

export const CARD_LABEL: Record<CardKind, string> = {
  overdue: '逾期未結',
  due_soon: '即將到期',
  shortage: '缺料',
  writeback_pending: '寫回待查',
  stale_sources: '資料過期',
  completed_today: '今日完成',
}

const STATUS: Record<string, string> = {
  open: '未派工',
  dispatched: '已派工',
  in_progress: '施工中',
  completed: '完成',
  cancelled: '取消',
}
export const statusLabel = (v: unknown) => (typeof v === 'string' ? STATUS[v] ?? v : '未知')

export const SOURCE_LABEL: Record<string, string> = { erp: 'ERP 工單', shift: '班表', platform: '平台' }
export const sourceLabel = (id: string | null | undefined) => (id ? SOURCE_LABEL[id] ?? id : '未知')

const clock = (opts: Intl.DateTimeFormatOptions) =>
  new Intl.DateTimeFormat('zh-TW', { timeZone: 'Asia/Taipei', hourCycle: 'h23', ...opts })
const HM = clock({ hour: '2-digit', minute: '2-digit' })
const HMS = clock({ hour: '2-digit', minute: '2-digit', second: '2-digit' })
const MD = clock({ month: '2-digit', day: '2-digit' })

/** 台北時間。與基準時刻不同日時補上月日。 */
export function taipei(iso: string, seconds = false, ref?: string | null) {
  const d = new Date(iso)
  const t = (seconds ? HMS : HM).format(d)
  return ref && MD.format(d) !== MD.format(new Date(ref)) ? `${MD.format(d)} ${t}` : t
}

/** 以快照時刻為準的剩餘時間，不用瀏覽器時鐘。 */
export function remaining(due: string, at: string) {
  // 不足一分鐘進位：還剩 39 分 48 秒顯示 40 分，逾期 30 秒顯示逾期 1 分。
  const ms = Date.parse(due) - Date.parse(at)
  const a = Math.ceil(Math.abs(ms) / 60_000)
  const text = a < 60 ? `${a} 分` : `${Math.floor(a / 60)} 時 ${a % 60} 分`
  return ms < 0 ? `逾期 ${text}` : text
}

/** 180 → 3 分鐘；93600 → 26 小時 */
export function threshold(seconds: number) {
  return seconds < 3600 ? `${Math.round(seconds / 60)} 分鐘` : `${Math.round(seconds / 3600)} 小時`
}
