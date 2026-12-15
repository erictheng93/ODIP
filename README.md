# 即時營運戰情室

批次 1 涵蓋 [S0 A 組](docs/Operations-Phases.md)。批次 2 加入領域規則與假 ERP 的整件數量轉換。產品 API、worker、Nuxt 與真實 ERP 串接留待後續批次。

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
