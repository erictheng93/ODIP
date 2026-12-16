import type { S } from '~/utils/format'

const me = shallowRef<S['Me'] | null>(null)
const site = ref('')
let pending: Promise<void> | undefined

/** 登入者與可見據點。無權據點不會出現在清單裡。 */
export function useSession() {
  pending ??= apiGet<S['Me']>('/me').then((m) => {
    me.value = m
    site.value ||= m.sites[0]?.id ?? ''
  }).catch(() => {
    pending = undefined // 下次進頁面再試
  })
  return { me, site, ready: pending }
}
