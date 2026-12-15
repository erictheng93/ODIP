# 即時營運戰情室

批次 1 涵蓋 [S0 A 組](docs/Operations-Phases.md)。批次 2 加入領域規則，批次 3 加入合成來源管線與 PostgreSQL 投影。產品 API、worker、Nuxt 與真實 ERP 串接留待後續批次。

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
