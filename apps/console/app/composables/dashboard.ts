import type { S } from '~/utils/format'

/** 總覽與大螢幕共用：讀指標快照、接上串流、把快照時間當作資料時間。 */
export function useDashboard(site: Ref<string> | (() => string)) {
  const live = useLive()
  const state = useLoad<S['Dashboard']>(async () => {
    const d = await apiGet<S['Dashboard']>('/dashboard', { site: toValue(site) })
    live.ensure(d.stream_cursor)
    return d
  }, { on: ev => ev.kind !== 'alert_changed' })
  live.pin(computed(() => state.data.value?.computed_at))
  // 期限跨過門檻（10:30 → 10:31）不會有事件，指標每分鐘重算一次。
  const timer = setInterval(state.load, 60_000)
  onScopeDispose(() => clearInterval(timer))
  return state
}
