# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 現況

「即時營運戰情室」（第一個業務是維修工單；2026-12-16 起方向改為通用平台，見 Readiness D11–D13 與 Backlog 批次 8–10）。批次 1（骨架）、批次 2（`internal/domain`）、批次 3（`internal/projection`）皆已稽核通過，結果在 `docs/audits/`。批次 4（唯讀 API、SSE、Nuxt 畫面，分支 `feat/batch-4-console`）已實作並於 2026-12-16 稽核通過（對象 `7bfed35`，已併入 `main` 為 `97f7445`，見 `docs/audits/批次4.md`；這一批由另一個 Claude 工作階段實作）。S1 全部標準已通過，待簽核。批次 5 前要處理該報告 §06 的四項。尚無寫入端點與 worker。下一批是批次 5（協作與試算）。

分支 `feat/explorer`（不屬於任何批次，未稽核）加了 Ontology、Object、Action 三個唯讀 Explorer 頁面與對應端點，是通用平台的第一步。批次 5–7 照原計畫進行，每個寫入端點通過稽核後才在 Action Explorer 開放（D12）。讓非工程人員定義類型、來源、動作的護欄（D13）尚未簽核，批次 9 之前不得動工。Explorer 的可見性規則待資安簽核，見 Authz §02。

批次 4 留下的已知缺口：OpenFGA 關係尚未由管線同步（S2 前必做，見 Backlog §03「之後」）；正式登入（OIDC）未定，目前只有本機用的靜態 token；物件詳情的耗料、證據、時間軸後端尚未回傳。

## 指令

從儲存庫根目錄執行，細節見 `README.md`。

```sh
npm ci --ignore-scripts          # 首次
npm run contracts                # Redocly lint、重產 Go 與 TS、tsc 檢查
npm test                         # go build、go vet、go test
go test -v -count=1 ./...
go test -v -run TestDropReply ./internal/adapters/fakeerp   # 單一測試
npm run reset                    # 重建容器、Goose up/down/up、載入測資與 FGA 關係，回到 09:50 基準
node tests/simulator.mjs         # 必須緊接在 reset 之後；會改變時鐘與 ERP 狀態
npm run pipeline                 # 管線整合測試，緊接在 reset 之後
npm run api                      # API 與串流整合測試；略過的測試算失敗
npm run console                  # Nuxt 畫面 http://127.0.0.1:23000，預設用內建模擬 API
npm run console:test             # 瀏覽器測試（模擬 API）
npm run console:api              # 瀏覽器測試（真實 API），緊接在 reset 之後
```

`go test -race` 在 Windows 需要 cgo，本機跑不了；用 Linux 容器或 CI。`npm run reset` 需要 Docker（Linux 容器）與 `go install github.com/openfga/cli/cmd/fga@v0.6.5`。本機連接埠：PostgreSQL 25432、OpenFGA 28080、S3 29000、模擬器 28090。

文件全部是繁體中文，新增文件與稽核報告也用繁體中文。

## 分工：使用者實作，Claude 稽核

使用者依 `docs/Operations-Backlog.md` §03 的批次 1–7 自行實作，每完成一批送稽核。Claude 的工作是照 §04 稽核，不是代寫：

- 自己重跑建置、測試、環境啟動，不採信未重跑的結果。
- 對該批次的每條標準（編號如 S0-A1、S1-5，定義在 `docs/Operations-Phases.md`）逐條判定：通過／失敗／阻塞／未執行，各附指令輸出或檔案行號。沒有可重跑證據就是未執行，不算通過。
- 讀程式碼查下方「硬性規則」，特別是測試沒涵蓋到的；並檢查測試是否真的在驗標準。
- 回歸：重跑所有先前批次的檢查。
- 結果寫到 `docs/audits/批次N.md`，並更新 `Operations-Phases.md` §12 簽核紀錄。
- **稽核時不改使用者的程式碼**，只回報，除非對方要求修。

`contracts/openapi.yaml`、`db/migrations/00001_init.sql`、`docs/Operations-Authz.md` §04 的 OpenFGA 模型是 Claude 起草的草稿，驗證狀態見 `docs/Operations-Kickoff.md` §06（OpenAPI 未過 linter、migration 未用 Goose 跑過、FGA 模型未 validate）。草稿有錯就指出並修草稿，不要要求程式去配合錯的草稿。

## 文件地圖

| 問題 | 檔案 |
|---|---|
| 做什麼、不做什麼、指標字典、欄位權威 | `docs/Operations-PRD.md` |
| 架構、演算法、交易邊界、目錄規劃（§08） | `docs/Operations-Engineering.md` |
| 階段 S0–S7 與逐條驗收標準 | `docs/Operations-Phases.md` |
| 測試案例 T01–T30 的步驟與通過條件、固定測資 | `docs/Operations-Acceptance.md` |
| 批次順序與稽核流程 | `docs/Operations-Backlog.md` |
| 工作包 WP0–WP8、本機環境、規則 | `docs/Operations-Kickoff.md` |
| 阻擋項、待簽決策 D1–D9 與建議預設 | `docs/Operations-Readiness.md` |
| 角色矩陣與授權模型 | `docs/Operations-Authz.md` |
| 畫面線框與警示規則 | `docs/Operations-UI.md` |
| ERP 能力實測（待 ERP 負責人填） | `docs/M0-ERP-Contract.md` |

`Operations-Handbook.html` 是 PRD、工程設計、驗收手冊三份的 HTML 合訂本。

文件衝突優先序：已簽核的決策 → PRD → 工程設計 → 草稿。發現衝突要提出，不要自行擇一。未簽的決策先照 Readiness §03 的「建議預設」（例如：保留 `tenant_id` 與 RLS 但只開一租戶、不部署 Temporal、程式只依賴 S3 API）。已決定的有：未知只查單不重送；管線採混合方案（D3、D7、D10）。

## 目標架構

Go 模組化單體（API、worker、營運資料管線共用一個 PostgreSQL 交易域）+ Nuxt 前端。分析路徑日後用 DuckDB 與 dbt，目前未建置。四條互相隔離的路徑：

- **資料路徑**：ERP／Excel → Go 管線（`internal/projection`）→ 原始檔 JSONL → 以 `internal/domain` 規則清洗 → Parquet 與 manifest → PostgreSQL staging → 發佈並投影到 `object_current`。manifest 與 Parquet 格式是與分析路徑之間的契約，改動視為破壞性變更。錯誤批次進隔離區，沿用最後成功版。
- **互動路徑**：Nuxt → Go API（chi、由 OpenAPI 產生介面）→ 三層權限（PostgreSQL RLS → OpenFGA → Go 政策層遮罩）→ 已算好的投影 → SSE。
- **執行路徑**：核准交易（單一本地交易寫入命令與 outbox）→ worker（租約、fencing token）→ ERP → 查單與回讀 → 對帳交易。
- **分析路徑**：已發佈的 Parquet、固定水位投影 → DuckDB、dbt → 物化 Parquet；匯出不得回灌或產生新操作。

規劃目錄（Engineering §08）：`cmd/{api,worker,connector}`、`internal/{domain,projection,app,ports,adapters,db}`、`db/{queries,migrations}`（sqlc、Goose）、`contracts/`、`data/{dbt,assets}`（分析路徑，目前為空）、`apps/console`（Nuxt）、`infra/`、`tests/fixtures`。

要點：

- `internal/domain` 是純函式（三方合併、命令狀態機、試算、可用量、六個指標），傳入固定時間與版本，不碰網路與資料庫。批次 2 單獨稽核它，因為錯了後面全錯。
- ERP 互動全部收在 `internal/ports` 介面後面。現階段對假 ERP 開發（假設 A 級能力）；M0 判定若為 B／C 級，執行器與對帳要改。假 ERP 要對齊真實 ERP，不是反過來。
- 真實 ERP 對接、Node.js → Go 寫入切換、班表 Excel 解析器目前被外部事項擋住（Backlog §02 的 X1–X8）。

## 硬性規則（Kickoff §05，稽核逐條檢查）

- 數量與金額用十進位型別，不用 float64。
- 所有寫入要求 `Idempotency-Key`；物件動作另要求 `If-Match`。
- 不在 HTTP handler 內起 goroutine 承擔正式交易；先持久化命令，再由 worker 領取。
- 外部呼叫不放在資料庫交易內。
- 逾時、5xx、不完整回覆一律 `unknown`，只查單、不重送。
- 不因數值相同就判定成功；確認需交易號與明細證據。
- SSE 只送識別與版本，不送欄位值。
- 無權物件回 404；錯誤訊息不含 SQL、憑證、來源原文。
- 未知值是 `null`，不是 0。
- 重播、重建、回放不得觸發 ERP 命令。
- 提交訊息與 PR 不加 AI 署名。

資料庫連線（違反會造成租戶外洩，T24 驗）：應用連線用非擁有者、無 `BYPASSRLS` 的角色；每個交易開頭 `set local app.tenant_id = '<uuid>'`（沒設時所有查詢回零列）；交易內所有查詢綁同一個 tx，含稽核與 outbox。

零容忍項（任一出現該階段不得簽核）：重複過帳、越權、靜默覆蓋、錯列完成。

## 啟動順序與測資

本機啟動順序：起 PostgreSQL、物件儲存、OpenFGA、假 ERP 並設固定時鐘 → 套 migration、寫授權模型與測資 → 跑一次資料建置與對帳 → 起 API、worker、Nuxt。

固定測資（Acceptance §01）：W-1001、A-P1-B01、T7、兩租戶三據點。領域規則必須重現 PRD §03 的數字：可承諾量 7、完工後帳面 8、可用 5、一包短缺 3。
