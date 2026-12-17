// 批次 4 的整合測試入口。需要 npm run reset 之後的服務（PostgreSQL、OpenFGA、SeaweedFS）。
// 與 tests/pipeline.mjs 同樣用環境變數開啟整合測試，但這裡再多一道關：
// 以 go test -json 檢查結果，任何被略過的測試、任何失敗、任何必要測試沒有通過都算失敗，
// 這樣服務沒起來或環境變數沒帶到時，不會得到一個綠燈。
import { spawnSync } from 'node:child_process'

const required = {
  'pltr/internal/adapters/httpapi': [
    'TestT24ReadEndpoints', 'TestUnauthenticated', 'TestOtherOperationsAreNotImplemented',
    'TestFailClosedWhenAuthorizationDown', 'TestInterleavedTenantsDoNotLeak', 'TestSnapshotGone',
    'TestDashboardAsOfAndUnknown', 'TestStaleSourceDisablesComplete', 'TestSourcesNeverExposeRawErrors',
    'TestSourceScopedRuns', 'TestSnapshotOrderAcrossPages',
    'TestStreamPayloadHasNoFieldValues', 'TestStreamHeartbeatIsNamedEvent', 'TestStreamResume',
    'TestStreamExpiredCursorGetsReset', 'TestStreamAuthorizationPerEvent', 'TestStreamRevocationStopsNextEvent',
    'TestStreamFailsClosedAndLosesNothing', 'TestStreamOverflowResets', 'TestStreamReleasesResourcesOnDisconnect',
    'TestExplorerM1SeesTheOrderAndEverythingLinkedToIt', 'TestExplorerTechnicianSeesOnlyWhatDerivesFromTheAssignedOrder',
    'TestExplorerAuditorGetsTechnicianMaskedAndHidden', 'TestExplorerWallboardGetsNothingItCouldNotGetBefore',
    'TestExplorerOtherTenantAndOtherSiteCannotSee', 'TestExplorerRejectsUnknownTypesAndBadInput',
    'TestExplorerOntologyCountsEqualListLengths', 'TestExplorerNeverExposesStorageKey',
    'TestExplorerFailsClosedWhenAuthorizationDown',
  ],
  'pltr/internal/app': ['TestResolveHidesUnauthorizedAsNotFound', 'TestApplyFieldPolicy', 'TestAvailability',
    'TestOntologySensitivityMatchesPolicy', 'TestOntologyIsConsistent', 'TestSummaryKeepsUnknownAndMaskedApart', 'TestTechnicianIDIsStablePerTenant'],
  'pltr/cmd/api': ['TestRefusesToStartWithoutAuthenticator'],
}

const run = spawnSync('go', ['test', '-count=1', '-json', './cmd/api', './internal/app', './internal/adapters/...'], {
  env: { ...process.env, PLTR_API_INTEGRATION: '1' },
  encoding: 'utf8',
  maxBuffer: 1 << 28,
})

const status = new Map()
const output = new Map()
for (const line of run.stdout.split('\n')) {
  if (!line.startsWith('{')) continue
  const e = JSON.parse(line)
  if (!e.Test) continue
  const key = `${e.Package} ${e.Test}`
  if (e.Action === 'output') output.set(key, (output.get(key) ?? '') + e.Output)
  if (['pass', 'fail', 'skip'].includes(e.Action)) status.set(key, e.Action)
}

const count = { pass: 0, fail: 0, skip: 0 }
const problems = []
for (const [key, action] of status) {
  count[action]++
  if (action !== 'pass') problems.push(`${action.toUpperCase()} ${key}\n${output.get(key) ?? ''}`)
}
for (const [pkg, names] of Object.entries(required)) {
  for (const name of names) {
    if (status.get(`${pkg} ${name}`) !== 'pass') problems.push(`MISSING or not passed: ${pkg} ${name}`)
  }
}
if (run.status !== 0 && problems.length === 0) problems.push(run.stderr || 'go test failed without a failing test (build error?)')

for (const [key, action] of status) console.log(action.toUpperCase().padEnd(5), key)
console.log(`tests: ${count.pass} passed, ${count.fail} failed, ${count.skip} skipped`)
if (problems.length > 0) {
  console.error(problems.join('\n'))
  console.error('FAILED: a skipped, failed or missing test counts as failure')
  process.exit(1)
}
