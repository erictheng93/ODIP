import assert from 'node:assert/strict'
import { ready } from '../infra/ready.mjs'

// 獨立執行，避免測試框架的計時器掩蓋未完成的頂層 await。
let attempts = 0
globalThis.fetch = async (_, { signal }) => {
  attempts++
  if (attempts === 1) {
    // 模擬連線已關閉，請求只能靠逾時訊號結束。
    return new Promise((_, reject) => {
      signal.addEventListener('abort', () => reject(signal.reason), { once: true })
    })
  }
  return new Response(null, { status: attempts === 2 ? 503 : 200 })
}

await ready('http://127.0.0.1:29000/')
assert.equal(attempts, 3)
