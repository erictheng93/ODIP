// 戰情室前端接真實 Go API 的瀏覽器測試：PostgreSQL RLS、OpenFGA、遮罩與 SSE 全部走真的。
// 必須緊接在 npm run reset 之後執行（會改 W-1001 的期限）。用法：node tests/console-api.mjs
import { spawn, execFileSync } from 'node:child_process'
import assert from 'node:assert/strict'
import { mkdirSync } from 'node:fs'
import { chromium } from 'playwright'

const API = 'http://127.0.0.1:28100'
const base = 'http://127.0.0.1:23001'
const W1001 = '1b46a410-4286-2512-62c7-88e8f19e8e52' // demo 據點 A 的 W-1001
const exe = process.platform === 'win32' ? '.exe' : ''
const shots = process.env.SHOTS
if (shots) mkdirSync(shots, { recursive: true })

execFileSync('go', ['build', '-o', '.tools/api' + exe, './cmd/api'], { stdio: 'inherit' })
const children = [
  spawn('.tools/api' + exe, [], { stdio: 'ignore', env: { ...process.env,
    OPS_DB_URL: 'postgres://ops_api:localonly@127.0.0.1:25432/ops?sslmode=disable',
    OPS_DEV_TOKENS: 'tests/fixtures/dev-tokens.json', OPS_NOW: '2026-12-15T09:50:00+08:00', OPS_SSE_HEARTBEAT: '5s' } }),
  spawn(process.execPath, ['node_modules/nuxt/bin/nuxt.mjs', 'dev', 'apps/console', '--port', '23001', '--host', '127.0.0.1'],
    { stdio: 'ignore', env: { ...process.env, NUXT_API_ORIGIN: API } }),
]
const sql = text => execFileSync('docker', ['compose', 'exec', '-T', 'db', 'psql', '-U', 'postgres', '-d', 'ops', '-Atq', '-v', 'ON_ERROR_STOP=1'], { input: text, encoding: 'utf8' })

let failed = 0
let browser
try {
  for (let i = 0; ; i++) {
    const ok = await fetch(base + '/ops/v1/me', { headers: { cookie: 'ops_dev_token=dev-token-M1' } }).then(r => r.ok, () => false)
    if (ok) break
    assert.ok(i < 90, 'API 或 Nuxt 未在 180 秒內就緒（先跑 npm run reset 了嗎？）')
    await new Promise(r => setTimeout(r, 2000))
  }
  browser = await chromium.launch().catch(() => chromium.launch({ channel: 'msedge' }))

  async function as(user, path = '/') {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'zh-TW' })
    await ctx.addCookies([{ name: 'ops_dev_token', value: 'dev-token-' + user, url: base }])
    const page = await ctx.newPage()
    await page.goto(base + path)
    return page
  }
  const row = page => page.locator('[data-row="W-1001"]')
  const shot = (page, name) => shots && page.screenshot({ path: `${shots}/${name}.png`, fullPage: true })

  const cases = {
    async '主管 M1：總覽、明細筆數、詳情與來源過期停用'() {
      const page = await as('M1')
      await row(page).waitFor()
      assert.match(await row(page).innerText(), /W-1001[\s\S]*施工中[\s\S]*10:30[\s\S]*40 分[\s\S]*T7[\s\S]*U1/)
      assert.equal(await page.locator('[data-card="due_soon"] .cell-value').innerText(), '1')
      assert.equal(await page.locator('[data-row]').count(), 1)
      // 重設後還沒有任何成功的來源建置：資料過期卡是「未知」，不是 0
      assert.equal(await page.locator('[data-card="stale_sources"] .cell-value').innerText(), '未知')
      await page.locator('[data-mode="live"]').waitFor()
      await shot(page, 'api-overview')
      await row(page).locator('a').click()
      assert.match(await page.locator('[data-action="complete"]').innerText(), /已停用：來源資料過期/)
      assert.match(await page.locator('[data-field="technician"]').innerText(), /T7/)
      assert.match(await page.locator('[data-revision]').innerText(), /revision 17/)
      await shot(page, 'api-detail')
      assert.equal(await page.getByRole('link', { name: '資料健康' }).count(), 0)
    },
    async '稽核：個資遮罩、可看資料健康'() {
      const page = await as('auditor')
      await row(page).waitFor()
      assert.match(await row(page).innerText(), /已遮罩/)
      assert.ok(!(await row(page).innerText()).includes('T7'))
      await row(page).locator('a').click()
      assert.match(await page.locator('[data-field="technician"]').innerText(), /已遮罩/)
      await page.getByRole('link', { name: '資料健康' }).click()
      await page.locator('[data-source="erp"]').waitFor()
      assert.match(await page.locator('[data-source="erp"]').innerText(), /未知/)
    },
    async '大螢幕 wall：只有指標，沒有可操作元素，讀不到清單'() {
      const page = await as('wall', '/wallboard?site=a58313c7-4218-421b-f932-f8e6f2b3462e')
      await page.locator('[data-card="due_soon"] .cell-value').waitFor()
      assert.equal(await page.locator('a, button, input, select, textarea, summary, [role=button], [role=link], [tabindex]').count(), 0)
      const text = await page.locator('body').innerText()
      for (const pii of ['T7', 'U1', 'W-1001']) assert.ok(!text.includes(pii), `大螢幕出現 ${pii}`)
      await shot(page, 'api-wallboard')
      await page.goto(base + '/work-orders/' + W1001)
      await page.locator('[data-empty="noaccess"]').waitFor()
    },
    async 'B 據點主管與另一租戶：看不到 A 據點的工單'() {
      for (const user of ['MB', 'other-M1']) {
        const page = await as(user, '/work-orders/' + W1001)
        await page.locator('[data-empty="noaccess"]').waitFor()
        assert.equal(await page.locator('[data-empty="noaccess"] p').innerText(), '找不到這個項目')
        const me = await page.evaluate(() => fetch('/ops/v1/me').then(r => r.json()))
        assert.ok(!me.sites.some(s => s.id === 'a58313c7-4218-421b-f932-f8e6f2b3462e'), `${user} 的據點清單出現 demo A`)
      }
    },
    async 'Explorer 接真實 API：物件、連結、遮罩與無權'() {
      const page = await as('M1', '/objects?type=work_order')
      await page.locator('[data-object-row="W-1001"] a').click()
      await page.locator('[data-link="consumes"] a').click()
      await page.locator('[data-field="on_hand"]').waitFor()
      assert.match(await page.locator('[data-object]').innerText(), /A-P1-B01[\s\S]*帳面量\s*10\s[\s\S]*已預留量\s*3/)
      await shot(page, 'api-object-detail')
      await page.goto(base + '/ontology')
      await page.locator('[data-type="invoice_draft"]').waitFor()
      assert.equal(await page.locator('tbody [data-type]').count(), 6)
      await shot(page, 'api-ontology')
      // 稽核：技師欄遮罩，技師物件一個都看不到
      const auditor = await as('auditor', '/objects?type=work_order')
      assert.match(await auditor.locator('[data-object-row="W-1001"]').first().innerText(), /已遮罩/)
      assert.equal(await auditor.locator('nav [data-type="technician"] .pill').innerText(), '0')
      // B 據點主管直接開 A 據點的倉料批、大螢幕開清單：都只看到「找不到」
      const other = await as('MB', '/objects?type=stock_bucket&id=26246a69-bc2c-383f-03f4-6bda319b201a')
      await other.locator('[data-empty="noaccess"]').waitFor()
      const wall = await as('wall', '/objects?type=work_order')
      await wall.locator('[data-empty="noaccess"]').waitFor()
      assert.equal(await wall.locator('[data-object-row]').count(), 0)
    },
    async 'S1-17 來源異動後兩個瀏覽器經真實串流同步，無權者收不到'() {
      const [a, b, other] = [await as('M1'), await as('M2'), await as('MB')]
      for (const p of [a, b, other]) await p.locator('[data-mode="live"]').waitFor()
      await row(a).locator('a').focus()
      sql(`with u as (update object_current set due_at='2026-12-15 10:45+08', revision=revision+1 where object_id='${W1001}' returning tenant_id, revision)
        insert into outbox(tenant_id,seq,kind,object_id,revision)
        select u.tenant_id,(select coalesce(max(seq),0)+1 from outbox o where o.tenant_id=u.tenant_id),'object_changed','${W1001}',u.revision from u;`)
      for (const p of [a, b]) await p.locator('[data-row="W-1001"][data-revision="18"]').waitFor({ timeout: 15_000 })
      assert.equal(await row(a).innerText(), await row(b).innerText())
      assert.match(await row(a).innerText(), /10:45[\s\S]*55 分/)
      assert.equal(await row(a).getAttribute('aria-selected'), 'true')
      assert.equal(await other.locator('[data-row="W-1001"][data-revision="18"]').count(), 0)
    },
  }
  for (const [name, run] of Object.entries(cases)) {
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
  console.log(failed ? `${failed} 案失敗` : `全部 ${Object.keys(cases).length} 案通過`)
}
finally {
  await browser?.close()
  for (const c of children) c.kill()
}
process.exit(failed ? 1 : 0)
