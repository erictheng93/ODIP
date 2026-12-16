# 即時營運戰情室

批次 1 涵蓋 [S0 A 組](docs/Operations-Phases.md)。批次 2 加入領域規則，批次 3 加入合成來源管線與 PostgreSQL 投影，批次 4 加入唯讀 API、事件串流與 Nuxt 戰情室畫面。寫入端點、worker 與真實 ERP 串接留待後續批次。

## 批次 4 唯讀 API 與事件串流

後端提供 `/ops/v1` 的 `/me`、`/dashboard`、`/work-orders`、`/work-orders/{id}`、`/sources`、`/runs/{id}`、`/events`。契約中其餘操作一律回 501 `application/problem+json`，沒有任何寫入。

### 本機啟動

先 `npm run reset`（建立 `ops_api` 角色、測資與授權關係，並寫出 `.local/store.json`），再於儲存庫根目錄執行：

~~~sh
OPS_DB_URL='postgres://ops_api:localonly@127.0.0.1:25432/ops?sslmode=disable' \
OPS_DEV_TOKENS=tests/fixtures/dev-tokens.json \
OPS_NOW=2026-12-15T09:50:00+08:00 \
go run ./cmd/api
~~~

預設監聽 `127.0.0.1:28100`。PowerShell 用 `$env:OPS_DB_URL='...'` 逐項設定後執行 `go run ./cmd/api`。未設定 `OPS_DEV_TOKENS` 或資料庫角色是超級使用者、可略過 RLS、擁有資料表時，伺服器拒絕啟動。

| 環境變數 | 說明 |
|---|---|
| `OPS_DB_URL` | 必填。必須是 `ops_api` 這類非擁有者、無 BYPASSRLS 的角色 |
| `OPS_DEV_TOKENS` | 必填。本機開發用的靜態 token 檔。啟動時會明確記錄「開發認證已啟用」，且只允許監聽回送位址。真正的 OIDC 待資安簽核 |
| `OPS_ADDR` | 預設 `127.0.0.1:28100` |
| `OPS_FGA_URL`、`OPS_FGA_STORE_FILE` | 預設 `http://127.0.0.1:28080`、`.local/store.json` |
| `OPS_NOW` | 選填。RFC 3339 固定時鐘，與假 ERP 基準對齊時用 `2026-12-15T09:50:00+08:00`；不設則用系統時間 |
| `OPS_TZ` | 據點時區，預設 `Asia/Taipei` |
| `OPS_SSE_HEARTBEAT`、`OPS_SSE_POLL` | 心跳間隔（預設 15s）、讀取新事件間隔（預設 1s） |
| `OPS_SNAPSHOT_TTL`、`OPS_EVENT_RETENTION` | 總覽快照有效期（預設 30m）、事件補送保留窗口（預設 24h） |

請求帶 `Authorization: Bearer <token>`。測資 token 在 `tests/fixtures/dev-tokens.json`：

| token | 使用者 | 租戶 | 關係（見 `tests/fixtures/authz.yaml`） |
|---|---|---|---|
| `dev-token-M1`、`dev-token-M2` | M1、M2 | demo | 據點 A 主管 |
| `dev-token-MB` | MB | demo | 據點 B 主管 |
| `dev-token-T7` | T7 | demo | 據點 A 技師，獲派 W-1001 |
| `dev-token-wall` | wall | demo | 據點 A 大螢幕 |
| `dev-token-auditor` | auditor | demo | 租戶稽核 |
| `dev-token-other-M1` | other-M1 | other | 租戶 other 據點 A 主管 |

`/me` 回傳的據點識別就是 `/dashboard?site=` 的參數。demo 據點 A 為 `a58313c7-4218-421b-f932-f8e6f2b3462e`，據點 B 為 `70e2204d-6457-b6a0-4f75-6f6bd70ba042`。工單識別是不透明的 `object_id`，demo 據點 A 的 W-1001 是 `1b46a410-4286-2512-62c7-88e8f19e8e52`（`md5('demoAW-1001')::uuid`）。其餘可由 `/dashboard` 取得快照後從 `/work-orders` 列出。

### 設計要點

- 三層：資料庫角色 `ops_api`（migration `00003`）每個交易以 `set local app.tenant_id` 開頭；OpenFGA 檢查（無法連線一律拒絕，不快取允許結果，讀取要求較高一致性）；`internal/app/policy.go` 的純函式負責遮罩、無權回 404、可用動作與來源新鮮度。
- OpenFGA 呼叫一律在資料庫交易之外。需要先授權的流程先問 OpenFGA 取得可見的據點或物件識別，再開交易以識別限縮讀取；需要先讀的流程（工單詳情、執行詳情）先在交易內讀出並關閉，再問 OpenFGA，最後只用已讀出的資料組回應。
- OpenFGA 物件識別與資料庫一致：`site:<site_id>`、`work_order:<object_id>`、`tenant:<tenant_id>`、`source:<tenant_id>_<source_id>`。`authz.yaml` 保留可讀名稱，`npm run reset` 載入時以 `md5` 轉成同一組 UUID。
- 總覽快照：API 角色只有 `metric_snapshot` 的新增權，沒有更新與刪除。快照記下範圍據點與擁有者，只有同一使用者在有效期內可用它鑽取，其餘一律 410。
- 事件：outbox 序號在租戶交易鎖下配置，等於提交順序；`/dashboard` 的 `stream_cursor` 與指標同一個 REPEATABLE READ 視圖。`Last-Event-ID` 是 `event_id`，`cursor` 是序號或 `event_id`；兩者都沒有就從現在開始，過期或不認得送 `event: reset` 後關閉。每則事件送出前重新向 OpenFGA 檢查，撤權後下一則即不送；授權無法確認時中止連線而不推進游標。每條連線每次最多讀一批（預設 100），落後超過 5000 則送 reset 並斷線，寫出有期限，沒有另起 goroutine。
- `GET /sources` 與 `/runs/{id}` 不輸出 `source_run.error`。隔離原因只在狀態為 `quarantined` 時輸出，並逐則過濾字元。
- 工單 revision：內容相同的再發佈不推進 `revision`，也不產生 `object_changed` 事件，資料集版本通知仍每次發佈一則（S1-18）。

### 執行測試

~~~sh
npm run reset
npm run pipeline   # 含 S1-18 的 TestUnchangedKeepsRevision
npm run api        # 批次 4 整合測試
~~~

`npm run api` 用 `go test -json` 檢查結果：任何被略過、失敗或必要而未通過的測試都使指令失敗，所以服務沒起來不會得到綠燈。單獨執行 `go test ./...` 時，這些整合測試因沒有 `PLTR_API_INTEGRATION=1` 而略過。

| 稽核 | 測試 | 核對內容 |
|---|---|---|
| S1-10 | TestStreamResume、TestStreamExpiredCursorGetsReset、TestStreamHeartbeatIsNamedEvent | Last-Event-ID 補送且不重複、從中間續傳、無游標從現在開始；過期、不認得、超前的游標收到 reset 後關閉；心跳是具名事件且間隔可調。畫面端的去重與選取列屬瀏覽器測試 |
| S1-11 | TestStreamPayloadHasNoFieldValues | 事件鍵只有 `event_id`、`kind`、`object_id`、`revision`、`release_id`，內容不含狀態值或期限 |
| S1-12 | TestT24ReadEndpoints、TestInterleavedTenantsDoNotLeak、TestStreamAuthorizationPerEvent、TestStreamRevocationStopsNextEvent、TestStreamFailsClosedAndLosesNothing、TestFailClosedWhenAuthorizationDown | B 據點主管、另一租戶、同名帳號、大螢幕、稽核與技師對詳情、計數、清單、串流的可見範圍；兩租戶在 2 條連線的池上交錯並行不外洩；撤權後下一事件不送；授權失聯時拒絕 |
| S1-13 | TestT24ReadEndpoints（detail 與 sources 子案例）、TestUnauthenticated、TestSourcesNeverExposeRawErrors、TestSnapshotGone | 無權與不存在的 404 回應型別、標題、長度相同（只有 trace_id 不同）；錯誤本文不含 SQL、憑證、來源原文；`/sources` 不含原始錯誤；快照不存在、到期、別人的都是 410 |
| S1-9 API | TestStaleSourceDisablesComplete | 180 秒可完工、181 秒停用且原因為 `stale_source`、空批成功後恢復、班表不受影響 |
| S1-18 | TestUnchangedKeepsRevision、TestOutboxSequenceDense（`npm run pipeline`） | 相同內容再發佈全量，revision 與物件事件不變、版本通知多一則；有變的加一；更高版本但內容相同也不動；事件序號連續且版本通知在物件事件之後 |

## 批次 4 戰情室畫面

`apps/console` 是 Nuxt 單頁應用，共五頁：總覽 `/`、明細 `/work-orders`、物件詳情 `/work-orders/{id}`、資料健康 `/sources`、唯讀大螢幕 `/wallboard?site=<據點 id>`。正式環境以 `nuxt generate apps/console` 產出靜態檔，與 Go API 同源部署。

```sh
npm run console          # http://127.0.0.1:23000，使用內建模擬 API，不需要任何服務
npm run console:test     # 對模擬 API 的瀏覽器測試
npm run reset && npm run console:api   # 對真實 Go API 的瀏覽器測試，必須緊接在 reset 之後
```

首次執行瀏覽器測試前先 `npx playwright install chromium`。兩支測試設 `SHOTS=資料夾` 會存截圖。

要用瀏覽器看真實後端，先照上一節啟動 API，再執行下列指令。`NUXT_API_TOKEN` 決定以哪個測資使用者登入，token 見上一節。這個代送只存在於本機開發伺服器。

```sh
NUXT_API_ORIGIN=http://127.0.0.1:28100 NUXT_API_TOKEN=dev-token-M1 npm run console
```

沒有設定 `NUXT_API_ORIGIN` 時，`apps/console/server` 的模擬 API 會回應 `/ops/v1`，並可用 `POST /__mock` 切換狀態。PowerShell 範例：

```powershell
function Set-Mock($json) { Invoke-RestMethod -Method Post -Uri http://127.0.0.1:23000/__mock -ContentType 'application/json' -Body $json }
Set-Mock '{"set":{"staleErp":true}}'      # ERP 資料過期
Set-Mock '{"set":{"role":"auditor"}}'     # 稽核身分，切換後重新整理頁面。另有 wallboard、supervisor
Set-Mock '{"advance":41}'                 # 時鐘推進 41 分鐘
Set-Mock '{"set":{"sseDown":true},"drop":true}'   # 串流中斷，改為輪詢
Set-Mock '{"reset":true}'                 # 回到 09:50 基準
```

| 稽核 | 測試 | 核對內容 |
|---|---|---|
| S1-8（T13 畫面） | console.mjs「T13」 | 卡片數字等於同快照明細筆數，剩餘 40 分，快照到期時提示而不自動跳走 |
| S1-9 畫面 | console.mjs「S1-14」、console-api.mjs「主管 M1」 | ERP 過期橫幅，完工顯示「已停用：來源資料過期」 |
| S1-10 | console.mjs「S1-10」 | 斷線期間改三次後補送、重複與亂序事件不重取、過期游標整頁重取、選取列與焦點不變 |
| S1-14 | console.mjs「S1-14」 | 四種空狀態文案互不相同，未知不補零，遮罩顯示「已遮罩」 |
| S1-15 | console.mjs「S1-15」、console-api.mjs「大螢幕 wall」 | 沒有任何可操作元素，不出現工單、技師或客戶 |
| S1-16 | console.mjs「S1-16 輔助」 | 只檢查 Tab 可到達與焦點框，正式驗收是人工走查 |
| S1-17 | console.mjs「S1-17」、console-api.mjs「S1-17」 | 兩個瀏覽器同步。真實 API 那一案直接改資料庫並寫 outbox，另確認 B 據點主管收不到 |
| S1-12 畫面 | console-api.mjs「稽核」、「B 據點主管與另一租戶」 | 稽核看到已遮罩，B 據點與另一租戶只看到「找不到這個項目」 |

畫面尚未提供、留待後續批次的部分：班別切換（沒有班別資料）、耗料的帳面與可用量、欄位原值、資料健康的重跑、異常佇列與對帳中心。物件詳情的耗料、證據、時間軸後端尚未回傳，畫面顯示「未知，伺服器尚未提供」。正式登入（OIDC）未定，瀏覽器的 EventSource 不能帶 Authorization 標頭，正式環境需要 cookie 工作階段或等效機制。

## Explorer（分支 `feat/explorer`，不屬於批次 4）

畫面外形參考 Foundry 類主控台：總覽改成卡片格線加快捷操作，另有三頁。

| 頁面 | 路徑 | 資料來源 |
|---|---|---|
| Ontology Explorer | `/ontology` | `GET /ontology`：物件類型、連結類型、動作類型 |
| Object Explorer | `/objects?type=…&id=…` | `GET /objects`、`GET /objects/{type}/{id}` |
| Action Explorer | `/actions` | `GET /ontology` 的動作類型 |

- 前端不寫死任何類型，欄位、左欄與連結名稱都依 `GET /ontology` 產生。後端的定義集中在 `internal/app/ontology.go`。
- 目前只有工單存在 `object_current`。技師、據點、倉料批、證據是讀取時由可見工單推導的（`internal/app/explore.go`），發票草稿沒有資料來源。之後應由管線投影進 `object_current` 與 `object_link`。
- 可見性規則見 `docs/Operations-Authz.md` §02，待資安簽核。
- 動作全部標為尚未開放：表單只呈現參數，不能送出，寫入端點在批次 5 至 7。
- 通用平台的方向、順序與護欄見 `docs/Operations-Readiness.md` 的 D11 至 D13，後續工作見 Backlog 批次 8–10。

測試：`npm run api` 含 `TestExplorer…` 各案；`npm run console:test` 與 `npm run console:api` 各有一案 Explorer。跑瀏覽器測試前要先停掉自己開的 `npm run console`，Nuxt 不允許同一目錄同時跑兩個開發伺服器。

## 批次 3 管線與投影

完成下方首次準備後，依序執行。重設會清空本專案的暫存資料。請在假 ERP 呼叫次數仍為零時執行管線測試。

```sh
npm run reset
npm run pipeline
```

單獨執行 `go test ./...` 只跑不依賴服務的測試。`npm run pipeline` 會開啟整合測試，使用實際 PostgreSQL、SeaweedFS 和假 ERP 的唯讀狀態。每案建立獨立租戶，輸出租戶 UUID 供查核。案例資料保留到下次重設。管線角色 `ops_pipeline` 只在本機測資建立，沒有超級使用者或略過 RLS 的權限。

| 稽核 | 測試 | 核對內容 |
|---|---|---|
| S1-5、S1-7 | TestT05 | 一萬筆基線、12 事件、10 個異動鍵、10,003 有效物件。比較增量、獨立全量、原租戶重建的業務 SHA-256，檢查舊值、重送與 ERP 呼叫數 |
| S1-6 | TestT06、TestPublishRollback | 第三頁失敗、manifest PUT 失敗、資料庫投影失敗。保存失敗紀錄，重用已落地分頁，前版持續可讀 |
| S1-6 | TestT07、TestT09 | 同來源租約、重疊窗口、逆序版本、缺欄、null、明確清空、同版矛盾及空全量 |
| S1-8 | TestT13 | 10:30、10:31、缺期限、同快照唯一鍵與舊快照回讀 |
| S1-9 | TestT15 | ERP 覆蓋停滯 180 與 181 秒，完工因 `stale_source` 停用，成功空增量後解除，班表水位不變 |

`internal/projection.Pipeline.Run` 接受固定上下界及按頁讀取的 JSONL。合成資料用單調版本排序，站點與工單號共同識別工單。部分事件省略欄位即保留原值，期限清空使用 `{"clear":true}`，語意未定的 null 會隔離。刪除需明確墓碑。拒絕缺少既有有效鍵的全量。班表僅接收覆蓋心跳。相同 run 是不可變批次，修正來源資料後請使用新 run。

原始分頁及 Parquet 分片按內容雜湊存於本機 `evidence` 桶。驗證後才寫 manifest。從 `dataset_version.manifest_key` 與 `parent_version` 可追溯分片與基線。`source_attempt` 保留每次成功或失敗，`base_history` 保留來源版本，`object_current.provenance` 記錄欄位來源。發佈交易一次更新投影、版本、水位與 outbox。掃描鍵數是增量查詢的相異鍵數，業務雜湊比對另讀全量。

`Pipeline.Snapshot` 在讀取時用同一資料庫快照計算並保存卡片與明細鍵集合。`SnapshotMetrics` 可用快照 ID 回讀。此層的完工動作只表示來源時效條件，實際權限與畫面驗收在批次 4。

## 批次 2 領域規則

使用 Go 1.24.5，在儲存庫根目錄執行即可，不需啟動服務。

```sh
go test -v -count=1 -cover ./internal/domain ./internal/ports
```

| 稽核項目 | 重跑時查看的測試 | 驗收對照 |
|---|---|---|
| S1-1、S1-4 | TestCompletionSimulation、TestQuantityExact、TestERPQuantityBoundary | T08、T17、T22 的換算與庫存計算 |
| S1-2 | TestMergeField、TestPlatformProjectionAndEvidence、TestVersionAndClear | T09 的欄位與版本判定 |
| S1-3 | TestCommandNeverRegresses、TestCommandBlockingAndLookup | T20、T23 的狀態轉移 |
| S1-8 計算 | TestDeadlineSnapshot、TestShortageAndBusinessDay、TestTimeThresholds | T13、T15 的計數與時間門檻 |

試算每次傳入一個倉料批的快照與全部耗料行。數量依資料表採用 `numeric(18,6)`，無法精確寫入時回報錯誤。假 ERP 只接受整件。計算指標時，呼叫端須提供已授權、同版本的資料、穩定唯一鍵與據點當地時間。`Matches.Count()` 的第二個回傳值為假時，總數未知。以上測試只涵蓋領域計算，完整驗收仍須整合投影、授權與畫面。

## 首次準備

使用 Go 1.24.5、Node.js 22、npm、curl、Git、Docker Compose v2 與 Linux 容器。模擬器以 linux/amd64 建置。從儲存庫根目錄執行下列指令。PowerShell 若限制指令碼，可用 `npm.cmd`。

```sh
npm ci --ignore-scripts
go install github.com/openfga/cli/cmd/fga@v0.6.5
npm run reset
```

## 重設與檢查

每次執行 `npm run reset` 會重建本專案的暫存容器並清空測試資料。只限隔離的本機 Docker 環境，使用預設 Compose 專案名稱 pltr-s0。服務只發布到 127.0.0.1，S3 與模擬器不需登入，請勿放入真實資料。

| 服務 | 連接埠 | 重設時驗證 |
|---|---|---|
| PostgreSQL | 25432 | Goose 空庫 up、down、up，三張同名工單、可用 7 EA |
| OpenFGA | 28080 | 模型驗證、關係載入、跨據點與跨租戶拒絕。識別碼見 `.local/store.json` |
| SeaweedFS S3 | 29000 | 寫入並讀回 `evidence/demo/A/D8` |
| 模擬器 | 28090 | [查看狀態](http://127.0.0.1:28090/state)，台北 2026-12-15 09:50、版本 41、零呼叫 |

```sh
npm run contracts
gofmt -l cmd contracts internal
npm test
go test -v -count=1 ./...
node tests/simulator.mjs
npm run reset
```

契約檢查執行 Redocly、重產 Go 介面和 TypeScript 型別並檢查前端匯入。格式檢查應無輸出。`npm test` 依序建置、執行 vet 與單元測試。HTTP 測試需從初始狀態開始，會推進時間、丟回覆、查單及重送。結束開發可用 `docker compose down`。Linux CI 另跑 `go test -race ./...`。

## 假 ERP 操作

模擬器只處理 demo 據點 A 的 W-1001。下列路徑相對於 `http://127.0.0.1:28090`，請使用 JSON。狀態保存在記憶體，獨立於 PostgreSQL 投影。

| 方法與路徑 | 請求或結果 |
|---|---|
| POST /advance | `{"Minutes":40}` 到期當刻仍為 due_soon，再推進一分鐘轉 overdue |
| PUT /faults | `{"DelayMS":100,"DropReply":true,"Partial":false,"Reject":false}` 整組替換，傳 `{}` 清除 |
| POST /complete | `{"Key":"A9","Order":"W-1001","Line":"L1","Version":41,"Quantity":2}` |
| GET /receipts/A9 | 依原鍵查單，成功時回傳 TX-9 與 F9。相同鍵換內容回 409 |

延遲發生在提交前，丟回覆發生在提交後。部分成功會扣料、關閉工單並凍結，保留技師且不建草稿。業務拒絕不扣料。S9、A9、TX-9 和 F9 是驗收案例識別碼，初始狀態不預建成功交易。

## 草稿調整

- 工單顯示編號按租戶和據點唯一，允許 demo A、demo B、other A 同時有 W-1001。OpenFGA 使用帶租戶和據點的識別碼。U1 只有追蹤欄位，沒有額外授權。
- OpenAPI 修正無型別欄位、可空數量和動作的 nullable 宣告，明列 401，並以擴充欄位記錄 SSE 資料型別。Redocly 仍提示缺授權宣告與 StreamEvent 未引用。產碼保留未被標準路徑引用的 schema。
- 授權模型沿用 [授權設計 §04](docs/Operations-Authz.md)。合成關係放在 `tests/fixtures/authz.yaml`，採 JSON 相容的 YAML。
- 批次 4：OpenFGA 物件識別改為 UUID（`site:<site_id>`、`work_order:<object_id>`、`tenant:<tenant_id>`），由 `infra/reset.mjs` 從 `authz.yaml` 的可讀名稱轉換；新增 `source:<tenant_id>_<source_id>` 關係供資料健康頁授權。
- 批次 4：`StreamEvent.object_id` 與 `revision` 改為可為 null（`metrics_changed` 不針對單一物件）。outbox 新增 `object_changed` 種類，每個內容有變的物件一則，與每次發佈一則的 `release.published` 同交易寫入。
