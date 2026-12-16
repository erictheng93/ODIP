import type { S } from '~/utils/format'

export type Problem = Pick<S['Problem'], 'status' | 'code' | 'trace_id'>

/** 物件無權回 404、集合無權回 403，畫面上都是同一句「找不到這個項目」。 */
export const noAccess = (p: Problem) => p.status === 404 || p.status === 403

export class ApiError extends Error {
  constructor(public problem: Problem) {
    super(problem.code)
  }
}

/** 同源 GET /ops/v1。失敗一律丟 ApiError；連不上時 status 為 0。 */
export async function apiGet<T>(path: string, query: Record<string, string | number | undefined> = {}): Promise<T> {
  const qs = new URLSearchParams()
  for (const [k, v] of Object.entries(query)) if (v !== undefined && v !== '') qs.set(k, String(v))
  let res: Response
  try {
    res = await fetch(`/ops/v1${path}${qs.size ? `?${qs}` : ''}`, { headers: { accept: 'application/json' } })
  }
  catch {
    throw new ApiError({ status: 0, code: 'network', trace_id: '' })
  }
  if (res.ok) return res.json()
  const p = await res.json().catch(() => ({}))
  throw new ApiError({ status: res.status, code: p.code ?? 'unknown', trace_id: p.trace_id ?? '' })
}

/**
 * 載入一份資料並在串流失效或輪詢時重載。
 * 重載失敗時保留畫面上的舊資料；newer 回傳 false 時丟棄較舊的回應，舊 revision 不覆寫新值。
 */
export function useLoad<T>(fn: () => Promise<T>, opts: { on?: (ev: S['StreamEvent']) => boolean, newer?: (next: T, prev: T) => boolean } = {}) {
  const live = useLive()
  const data = shallowRef<T | null>(null)
  const error = shallowRef<Problem | null>(null)
  const loading = ref(true)
  let run = 0

  async function load() {
    const mine = ++run
    try {
      const next = await fn()
      if (mine !== run) return
      if (!(data.value && opts.newer && !opts.newer(next, data.value))) data.value = next
      error.value = null
      live.loaded(true)
    }
    catch (e) {
      if (mine !== run) return
      error.value = e instanceof ApiError ? e.problem : { status: 0, code: 'client', trace_id: '' }
      // 4xx 是這一頁的問題（無權、快照到期），不代表連線中斷。
      if (error.value.status === 0 || error.value.status >= 500) live.loaded(false)
    }
    finally {
      if (mine === run) loading.value = false
    }
  }

  live.subscribe(ev => (!ev || !opts.on || opts.on(ev)) && load())
  return { data, error, loading, load }
}
