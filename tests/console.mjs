// 戰情室前端的瀏覽器測試（S1-10、S1-14、S1-15、S1-17，以及 T13、S1-9 的畫面部分）。
// 對象是 apps/console 內建的模擬 API，驗的是前端行為；後端的授權與串流另由 Go 整合測試驗。
// 用法：node tests/console.mjs。設 CONSOLE_URL 可改測已啟動的伺服器；設 SHOTS=資料夾 會存截圖。
import { spawn } from 'node:child_process'
import assert from 'node:assert/strict'
import { mkdirSync } from 'node:fs'
import { chromium } from 'playwright'

const PORT = 23000
let base = process.env.CONSOLE_URL
let server
if (!base) {
  base = `http://127.0.0.1:${PORT}`
  server = spawn(process.execPath, ['node_modules/nuxt/bin/nuxt.mjs', 'dev', 'apps/console', '--port', String(PORT), '--host', '127.0.0.1'], { stdio: 'ignore' })
  for (let i = 0; ; i++) {
    if (await fetch(base + '/ops/v1/me').then(r => r.ok, () => false)) break
    assert.ok(i < 90, 'Nuxt 未在 180 秒內就緒')
    await new Promise(r => setTimeout(r, 2000))
  }
}

const mock = body => fetch(base + '/__mock', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => r.json())
const browser = await chromium.launch().catch(() => chromium.launch({ channel: 'msedge' }))
const shots = process.env.SHOTS
if (shots) mkdirSync(shots, { recursive: true })
const shot = (page, name) => shots && page.screenshot({ path: `${shots}/${name}.png`, fullPage: true })

async function open(path = '/') {
  const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'zh-TW' })).newPage()
  page.on('pageerror', (e) => { throw e })
  await page.goto(base + path)
  return page
}
const live = page => page.locator('[data-mode="live"]').first().waitFor()
const card = (page, kind) => page.locator(`[data-card="${kind}"] .cell-value`)

const cases = {
  async 'T13 卡片數字與同快照明細筆數相等'() {
    const page = await open()
    await assert.doesNotReject(page.locator('[data-row="W-1001"]').waitFor())
    assert.equal(await card(page, 'due_soon').innerText(), '1')
    assert.equal(await page.locator('[data-row]').count(), 1)
    assert.match(await page.locator('[data-row="W-1001"]').innerText(), /10:30[\s\S]*40 分/)
    await shot(page, 'overview')
    const n = Number(await card(page, 'completed_today').innerText())
    await page.locator('[data-card="completed_today"]').click()
    await page.locator('[data-row="W-0901"]').waitFor()
    assert.equal(await page.locator('[data-row]').count(), n)
    assert.equal(n, 12)
    await shot(page, 'list')
    // 快照到期：提示，不自動跳走
    await mock({ expireSnapshots: true, emit: [{ kind: 'object_changed', object_id: 'o-0901', revision: 99 }] })
    await page.locator('[data-expired]').waitFor()
    assert.match(page.url(), /snapshot_id=snap-/)
    await page.getByRole('button', { name: '重新載入' }).click()
    await page.locator('[data-expired]').waitFor({ state: 'detached' })
    assert.equal(await page.locator('[data-row]').count(), 12)
  },

  async 'S1-14 四種空狀態文案不同、未知不補零、遮罩顯示已遮罩'() {
    const texts = {}
    const page = await open()
    await page.locator('[data-card="overdue"]').click()
    texts.none = await page.locator('[data-empty="none"] p').innerText()

    await mock({ set: { staleErp: true } })
    await page.goto(base + '/')
    texts.stale = await page.locator('[data-empty="stale"] p').innerText()
    assert.equal(texts.stale, 'ERP 資料停在 09:47，超過 3 分鐘未更新。完工功能已暫停')
    await shot(page, 'stale')
    // S1-9 畫面部分：完工停用且原因為來源過期
    await page.locator('[data-row="W-1001"] a').click()
    assert.match(await page.locator('[data-action="complete"]').innerText(), /已停用：來源資料過期/)

    await mock({ reset: true, set: { fail: true } })
    await page.goto(base + '/')
    texts.error = await page.locator('[data-empty="error"] p').innerText()
    assert.equal(texts.error, '無法載入，請稍後再試（追蹤碼 demo-009）')

    await mock({ reset: true })
    await page.goto(base + '/work-orders/does-not-exist')
    texts.noaccess = await page.locator('[data-empty="noaccess"] p').innerText()
    assert.deepEqual(texts, {
      none: '目前沒有符合條件的工單',
      stale: 'ERP 資料停在 09:47，超過 3 分鐘未更新。完工功能已暫停',
      error: '無法載入，請稍後再試（追蹤碼 demo-009）',
      noaccess: '找不到這個項目',
    })
    assert.equal(new Set(Object.values(texts)).size, 4)

    await mock({ set: { unknownCard: true } })
    await page.goto(base + '/')
    assert.equal(await card(page, 'shortage').innerText(), '未知')
    assert.match(await page.locator('[data-card="shortage"]').innerText(), /庫存來源缺少對應明細/)

    await mock({ reset: true, set: { role: 'auditor' } })
    await page.goto(base + '/')
    assert.match(await page.locator('[data-row="W-1001"]').innerText(), /已遮罩/)
    await page.locator('[data-row="W-1001"] a').click()
    assert.match(await page.locator('[data-field="technician"]').innerText(), /已遮罩/)
    assert.match(await page.locator('[data-field="estimated_cost"]').innerText(), /已遮罩/)
    assert.match(await page.locator('[data-field="part_eta"] summary').innerText(), /未知/)
    assert.doesNotMatch(await page.locator('[data-field="part_eta"] summary').innerText(), /0/)
    await shot(page, 'detail-masked')
  },

  async 'S1-10 串流補送、重複與亂序、過期游標、選取列不跳走'() {
    const page = await open()
    await live(page)
    const row = page.locator('[data-row="W-1001"]')
    await row.locator('a').focus()
    assert.equal(await row.getAttribute('aria-selected'), 'true')

    // 斷線期間改三次，重連後以 Last-Event-ID 補送
    await mock({ drop: true })
    for (const tracker of ['U1', 'U2', 'U3']) await mock({ patch: { id: 'o-1001', tracker } })
    await page.locator('[data-row="W-1001"][data-revision="20"]').waitFor()
    assert.equal(await row.locator('[data-col="tracker"]').innerText(), 'U3')

    // 重複與亂序的舊事件不觸發重取，畫面不回到舊 revision
    const before = (await mock({})).requests
    await mock({ emit: [{ kind: 'object_changed', object_id: 'o-1001', revision: 20 }, { kind: 'object_changed', object_id: 'o-1001', revision: 18 }] })
    await page.waitForTimeout(1500)
    assert.equal((await mock({})).requests, before)
    assert.equal(await row.getAttribute('data-revision'), '20')

    // 新列出現時不搶焦點，選取列不變
    await mock({ add: { id: 'o-1002', display_key: 'W-1002', site: 'A', official_status: 'in_progress', due_at: '2026-12-15T02:00:00Z', technician: 'T2', tracker: null, revision: 1 } })
    await page.locator('[data-row="W-1002"]').waitFor()
    assert.equal(await row.getAttribute('aria-selected'), 'true')
    assert.equal(await page.evaluate(() => document.activeElement?.textContent), 'W-1001')

    // 過期游標：伺服器送 reset，前端整頁重取並以新游標重連
    await mock({ drop: true, expireCursor: true })
    const at = (await mock({})).requests
    await page.waitForFunction(async ([url, n]) => (await (await fetch(url, { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}' })).json()).requests > n, [base + '/__mock', at], { timeout: 20_000 })
    await live(page)
    await mock({ patch: { id: 'o-1001', tracker: 'U4' } })
    await page.locator('[data-row="W-1001"][data-revision="21"]').waitFor()
    assert.equal(await row.getAttribute('aria-selected'), 'true')
    assert.equal(await page.evaluate(() => document.activeElement?.textContent), 'W-1001')
  },

  async '更新模式三態：即時、輪詢、離線'() {
    const page = await open()
    await live(page)
    await mock({ set: { sseDown: true }, drop: true })
    await page.locator('[data-mode="polling"]').waitFor({ timeout: 40_000 })
    assert.match(await page.locator('[data-mode]').innerText(), /每 15 秒更新，最後更新/)
    // 輪詢期間資料仍會更新
    await mock({ patch: { id: 'o-1001', tracker: 'U9' } })
    await page.locator('[data-row="W-1001"][data-revision="18"]').waitFor({ timeout: 30_000 })
    await mock({ set: { fail: true } })
    await page.locator('[data-mode="offline"]').waitFor({ timeout: 40_000 })
    assert.match(await page.locator('[data-mode]').innerText(), /已離線，畫面停在/)
    // 離線時保留最後畫面，不清空
    assert.equal(await page.locator('[data-row="W-1001"]').count(), 1)
    await mock({ set: { fail: false, sseDown: false } })
    await page.locator('[data-mode="live"]').waitFor({ timeout: 40_000 })
  },

  async 'S1-15 大螢幕無按鈕、無連結、無鑽取'() {
    await mock({ set: { role: 'wallboard' } })
    const page = await open('/wallboard?site=A')
    await card(page, 'due_soon').waitFor()
    assert.equal(await card(page, 'due_soon').innerText(), '1')
    assert.equal(await page.locator('a, button, input, select, textarea, summary, [role=button], [role=link], [tabindex]').count(), 0)
    const text = await page.locator('body').innerText()
    for (const pii of ['T7', '宏遠機械', 'W-1001']) assert.ok(!text.includes(pii), `大螢幕出現 ${pii}`)
    await shot(page, 'wallboard')
    await mock({ set: { fail: true }, drop: true })
    await page.locator('.wall-offline').waitFor({ timeout: 40_000 })
    assert.match(await page.locator('.wall-offline').innerText(), /畫面停在 09:50:12/)
  },

  async 'S1-17 兩個瀏覽器在來源異動後呈現一致'() {
    const [a, b] = [await open(), await open()]
    await Promise.all([live(a), live(b)])
    await mock({ patch: { id: 'o-1001', due_at: '2026-12-15T02:45:00Z' } })
    for (const p of [a, b]) await p.locator('[data-row="W-1001"][data-revision="18"]').waitFor()
    const read = p => p.locator('[data-row="W-1001"]').innerText()
    assert.equal(await read(a), await read(b))
    assert.match(await read(a), /10:45/)
    // 推進時鐘跨過期限：兩邊同時從即將到期轉為逾期
    await mock({ advance: 71 })
    for (const p of [a, b]) await p.locator('[data-card="overdue"].hot').waitFor()
    assert.equal(await card(a, 'overdue').innerText(), await card(b, 'overdue').innerText())
    assert.equal(await card(a, 'due_soon').innerText(), '0')
  },

  async 'S1-16 輔助：Tab 可到達所有操作且焦點框可見（正式驗收仍為人工走查）'() {
    const page = await open()
    await page.locator('[data-row="W-1001"]').waitFor()
    const seen = []
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press('Tab')
      const at = await page.evaluate(() => {
        const el = document.activeElement
        return { tag: el.tagName, text: el.textContent.trim().slice(0, 12), outline: getComputedStyle(el).outlineStyle, card: el.dataset.card }
      })
      if (at.tag === 'BODY') break // 繞完一圈
      seen.push(at)
    }
    assert.ok(seen.every(s => s.outline !== 'none'), '有焦點框不可見的元素')
    assert.equal(seen.filter(s => s.card).length, 5)
    assert.equal(await page.locator('[data-card="stale_sources"]').getAttribute('href'), null)
    assert.ok(seen.some(s => s.text === 'W-1001'))
    // 用鍵盤從清單進詳情並展開欄位來源
    await page.locator('[data-row="W-1001"] a').focus()
    await page.keyboard.press('Enter')
    await page.locator('[data-field="status"] summary').focus()
    await page.keyboard.press('Enter')
    await page.locator('[data-field="status"][open]').waitFor()
  },

  async '資料健康與物件詳情'() {
    await mock({ set: { role: 'auditor', staleErp: true } })
    const page = await open()
    await live(page)
    await page.locator('[data-card="stale_sources"].hot').click()
    await page.waitForURL('**/sources')
    await page.locator('[data-source="erp"] .flag-src-stale').waitFor()
    // T15：成功發佈只送 metrics_changed，留在原頁也要恢復正常。
    await mock({ set: { staleErp: false } })
    await page.locator('[data-source="erp"] .flag-src-fresh').waitFor({ timeout: 5000 })
    await page.locator('[data-source="shift"]').waitFor()
    assert.match(await page.locator('[data-source="erp"]').innerText(), /ERP 工單[\s\S]*正常[\s\S]*v42/)
    const request = page.waitForRequest(r => r.url().includes('/runs/run-15'))
    await page.locator('[data-source="shift"] button').click()
    assert.equal(new URL((await request).url()).searchParams.get('source_id'), 'shift')
    await page.getByText('同名不同人：2 列').waitFor()
    await shot(page, 'sources')
    await mock({ reset: true })
    await page.goto(base + '/work-orders/o-1001')
    await page.locator('[data-field="status"] summary').click()
    assert.match(await page.locator('[data-field="status"]').innerText(), /ERP 工單，版本 41[\s\S]*正式工單狀態以 ERP 為準/)
    assert.match(await page.locator('[data-revision]').innerText(), /revision 17/)
    await shot(page, 'detail')
    // 值班主管無權看資料健康：導覽不出現，直接進網址也只看到「找不到」
    assert.equal(await page.getByRole('link', { name: '資料健康' }).count(), 0)
    await page.goto(base + '/sources')
    await page.locator('[data-empty="noaccess"]').waitFor()
  },

  async 'Explorer：類型、物件與動作全部由定義產生，遮罩與無權不外洩'() {
    // Ontology：六種類型，物件數與清單一致
    const page = await open('/ontology')
    await page.locator('[data-type="invoice_draft"]').waitFor()
    assert.equal(await page.locator('tbody [data-type]').count(), 6)
    assert.match(await page.locator('[data-type="work_order"]').innerText(), /工單[\s\S]*13/)
    await shot(page, 'ontology')
    await page.getByRole('tab', { name: '動作類型' }).click()
    assert.equal(await page.locator('tbody tr').count(), 5)
    // Object Explorer：左欄筆數 = 表格列數；從工單走連結到倉料批再走回來
    await page.goto(base + '/objects?type=work_order')
    await page.locator('[data-object-row="W-1001"]').waitFor()
    assert.equal(await page.locator('[data-object-row]').count(), Number(await page.locator('nav [data-type="work_order"] .pill').innerText()))
    await shot(page, 'objects')
    await page.locator('[data-object-row="W-1001"] a').click()
    await page.locator('[data-link="consumes"] a').click()
    await page.locator('[data-field="on_hand"]').waitFor()
    assert.match(await page.locator('[data-object]').innerText(), /倉料批[\s\S]*A-P1-B01[\s\S]*帳面量\s*10[\s\S]*已保留\s*3/)
    assert.match(await page.locator('[data-link="consumes"]').innerText(), /工單 W-1001/)
    await shot(page, 'object-detail')
    // 沒有資料的類型顯示空狀態，不是錯誤
    await page.goto(base + '/objects?type=invoice_draft')
    await page.locator('[data-empty="none"]').waitFor()
    // 不存在的物件與未知類型都是同一句「找不到」
    await page.goto(base + '/objects?type=stock_bucket&id=nope')
    await page.locator('[data-empty="noaccess"]').waitFor()
    await page.goto(base + '/objects?type=nope')
    await page.locator('[data-empty="noaccess"]').waitFor()
    // 稽核：技師欄遮罩，技師物件一個都看不到
    await mock({ set: { role: 'auditor' } })
    await page.goto(base + '/objects?type=work_order')
    assert.match(await page.locator('[data-object-row="W-1001"]').innerText(), /已遮罩/)
    assert.doesNotMatch(await page.locator('main').innerText(), /T7|T3/)
    assert.equal(await page.locator('nav [data-type="technician"] .pill').innerText(), '0')
    // Action Explorer：五個動作，全部尚未開放，表單不可操作
    await mock({ reset: true })
    await page.goto(base + '/actions#complete')
    await page.locator('[data-action="complete"][open]').waitFor()
    assert.equal(await page.locator('[data-action]').count(), 5)
    assert.match(await page.locator('[data-action="complete"]').innerText(), /尚未開放[\s\S]*會寫入 ERP[\s\S]*6 個參數/)
    assert.equal(await page.locator('[data-action="complete"] :is(input, button):enabled').count(), 0)
    await shot(page, 'actions')
    // 大螢幕身分：側邊欄沒有 Explorer，直接進網址也只看到「找不到」
    await mock({ set: { role: 'wallboard' } })
    await page.goto(base + '/objects?type=work_order')
    await page.locator('[data-empty="none"], [data-empty="noaccess"]').first().waitFor()
    assert.equal(await page.getByRole('link', { name: 'Object Explorer' }).count(), 0)
    assert.equal(await page.locator('[data-object-row]').count(), 0)
  },
}

let failed = 0
try {
  for (const [name, run] of Object.entries(cases)) {
    await mock({ reset: true })
    try {
      await run()
      console.log('通過', name)
    }
    catch (e) {
      failed++
      console.error('失敗', name, '\n', e)
    }
    for (const c of browser.contexts()) await c.close()
  }
}
finally {
  await browser.close()
  server?.kill()
}
console.log(failed ? `${failed} 案失敗` : `全部 ${Object.keys(cases).length} 案通過`)
process.exit(failed ? 1 : 0)
