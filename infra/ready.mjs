import { setTimeout as sleep } from 'node:timers/promises'

export async function ready(url) {
  const attempts = 180
  let lastError
  for (let i = 0; i < attempts; i++) {
    const controller = new AbortController()
    // AbortSignal.timeout 不會讓事件迴圈保持運作，連線中斷時可能提前退出。
    const timer = setTimeout(() => controller.abort(), 2000)
    try {
      const response = await fetch(url, { signal: controller.signal })
      await response.body?.cancel()
      if (response.ok) return
      lastError = new Error(`HTTP ${response.status}`)
    } catch (error) {
      lastError = error
    } finally {
      clearTimeout(timer)
    }
    if (i + 1 < attempts) await sleep(500)
  }
  throw new Error(`${url} unavailable after ${attempts} attempts`, { cause: lastError })
}
