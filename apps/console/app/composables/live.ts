import type { S } from '~/utils/format'

type Ev = S['StreamEvent']
type Listener = (ev: Ev | null) => void // null：全部重取（reset、輪詢、重連）

// 契約每 15 秒一次心跳。門檻放寬到 20 秒，否則心跳稍慢就會在「即時」與「輪詢」之間跳動。
const HEARTBEAT_GRACE_MS = 20_000
const POLL_MS = 15_000
const KINDS: Ev['kind'][] = ['object_changed', 'alert_changed', 'action_changed', 'source_changed', 'metrics_changed']

const mode = ref<'connecting' | 'live' | 'polling' | 'offline'>('connecting')
/** 畫面資料的時刻：總覽用快照計算時間，其餘用最後一次成功載入的時間。 */
const shownAt = ref<string | null>(null)
const listeners = new Set<Listener>()
const seen = new Map<string, number>() // 已處理的最高 revision，用來擋重複與亂序事件

let es: EventSource | null = null
let lastBeat = 0
let lastLoadOk = true
let timer: ReturnType<typeof setInterval> | undefined
let lastPoll = 0
let opened = false
let firstTry = 0
let pinned = false // 總覽或大螢幕在場時，資料時間以快照計算時間為準

const emit = (ev: Ev | null) => listeners.forEach(fn => fn(ev))

function close() {
  es?.close()
  es = null
}

function onEvent(e: MessageEvent) {
  lastBeat = Date.now()
  let ev: Ev
  try {
    ev = JSON.parse(e.data)
  }
  catch {
    return
  }
  if (!ev?.kind) return
  // 有物件與 revision 的事件才去重；指標事件沒有 revision，一律重取。
  if (ev.object_id && ev.revision != null) {
    const key = `${ev.kind}:${ev.object_id}`
    if ((seen.get(key) ?? -1) >= ev.revision) return
    seen.set(key, ev.revision)
  }
  emit(ev)
}

/** 沒有連線時才開。cursor 來自 dashboard 的 stream_cursor；沒有就從當下開始收。 */
function ensure(cursor?: string) {
  if (es && es.readyState !== EventSource.CLOSED) return
  firstTry ||= Date.now()
  es = new EventSource(`/ops/v1/events${cursor ? `?cursor=${encodeURIComponent(cursor)}` : ''}`)
  lastBeat = Date.now()
  es.onopen = () => {
    lastBeat = Date.now()
    // 斷線後重連：補送可能不完整（例如先前改走輪詢），整頁重取一次。
    if (opened) emit(null)
    opened = true
    tick()
  }
  es.addEventListener('heartbeat', () => (lastBeat = Date.now()))
  es.addEventListener('reset', () => {
    // 游標過期：關掉舊連線，各頁重取後會帶新游標再呼叫 ensure。
    close()
    emit(null)
  })
  es.addEventListener('message', onEvent)
  for (const k of KINDS) es.addEventListener(k, onEvent as EventListener)
}

function tick() {
  const now = Date.now()
  if (es?.readyState === EventSource.CLOSED || (es?.readyState === EventSource.OPEN && now - lastBeat > HEARTBEAT_GRACE_MS)) close()
  if (es?.readyState === EventSource.OPEN) {
    mode.value = 'live'
    return
  }
  // 第一次連線還在建立時不急著說成輪詢。
  if (!opened && lastLoadOk && es?.readyState === EventSource.CONNECTING && now - firstTry < 5000) return
  mode.value = lastLoadOk ? 'polling' : 'offline'
  if (now - lastPoll >= POLL_MS) {
    lastPoll = now
    emit(null)
  }
}

export function useLive() {
  if (!timer) timer = setInterval(tick, 5000)
  return {
    mode: readonly(mode),
    shownAt: readonly(shownAt),
    ensure,
    /** 頁面每次載入完成時回報。 */
    loaded(ok: boolean) {
      lastLoadOk = ok
      if (ok) {
        if (!pinned) shownAt.value = new Date().toISOString()
        ensure()
      }
      tick()
    },
    /** 總覽與大螢幕：資料時間固定為快照計算時間，離開頁面時解除。 */
    pin(at: Ref<string | undefined>) {
      pinned = true
      watch(at, v => v && (shownAt.value = v), { immediate: true })
      onScopeDispose(() => (pinned = false))
    },
    subscribe(fn: Listener) {
      listeners.add(fn)
      onScopeDispose(() => listeners.delete(fn))
    },
  }
}
