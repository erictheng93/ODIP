export default defineEventHandler(async (event) => {
  const { apiOrigin: origin, apiToken } = useRuntimeConfig(event)
  if (origin) {
    // 只在本機開發伺服器存在。瀏覽器的 EventSource 不能帶 Authorization，由這裡代送；
    // cookie ops_dev_token 可切換測資使用者，否則用 NUXT_API_TOKEN。
    const token = getCookie(event, 'ops_dev_token') || apiToken
    return proxyRequest(event, origin + event.path, { headers: token ? { authorization: `Bearer ${token}` } : {} })
  }

  const path = getRouterParam(event, 'path') ?? ''
  if (path === 'events') {
    if (streamDown()) {
      setResponseStatus(event, 503)
      return ''
    }
    const stream = createEventStream(event)
    openStream(stream, getHeader(event, 'last-event-id') ?? (getQuery(event).cursor as string | undefined))
    return stream.send()
  }
  if (event.method !== 'GET') {
    setResponseStatus(event, 405)
    return ''
  }
  const r = mockGet(path, getQuery(event)) as { status: number, body: unknown, etag?: string }
  setResponseStatus(event, r.status)
  setResponseHeader(event, 'content-type', r.status < 400 ? 'application/json' : 'application/problem+json')
  if (r.etag) setResponseHeader(event, 'etag', r.etag)
  return r.body
})
