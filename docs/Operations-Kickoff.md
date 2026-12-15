# 即時營運戰情室｜開工指南

**草稿 1.0　·　2026-12-15　·　後端、前端、資料、維運**

這份文件告訴工程師今天可以做什麼、照哪份文件做、做到什麼算完成，以及哪些工作被什麼擋住。人力與日期未提供，以下只排依賴順序，不排時程。

## 01　文件地圖

| 要回答的問題 | 看哪裡 |
|---|---|
| 產品要做什麼、不做什麼 | [Operations-PRD.md](Operations-PRD.md) |
| 架構、演算法、交易邊界 | [Operations-Engineering.md](Operations-Engineering.md) |
| 分幾個階段、每個階段怎樣算過 | [Operations-Phases.md](Operations-Phases.md) |
| 每個測試案例的步驟與通過條件 | [Operations-Acceptance.md](Operations-Acceptance.md) |
| 哪些還沒決定、先照什麼預設做 | [Operations-Readiness.md](Operations-Readiness.md) §03 |
| API 的欄位與狀態碼 | [contracts/openapi.yaml](../contracts/openapi.yaml) |
| 資料表欄位 | [db/migrations/00001_init.sql](../db/migrations/00001_init.sql) |
| 誰能做什麼 | [Operations-Authz.md](Operations-Authz.md) |
| 畫面長什麼樣、警示怎麼分級 | [Operations-UI.md](Operations-UI.md) |
| ERP 能做什麼（待填） | [M0-ERP-Contract.md](M0-ERP-Contract.md) |

文件衝突時的優先序：已簽核的決策 → PRD → 工程設計 → 本批草稿。發現衝突請開 issue，不要自行擇一實作。

## 02　現在能做與不能做

| 可以開始 | 被擋住 | 擋住的原因 |
|---|---|---|
| 契約、假 ERP、資料庫結構 | 真實 ERP 的擷取對接 | 沒有 ERP 規格與樣本（M0） |
| 領域純函式：合併、試算、狀態機、指標 | 真實 ERP 的寫回執行器 | 能力判定未完成（M0 §04） |
| 用合成測資跑通唯讀管線 | Node.js → Go 的寫入切換 | 既有程式碼未複核（WP1） |
| API 唯讀端點、SSE、前端全部頁面 | 班表 Excel 解析器的欄位對照 | 沒有實際樣本 |
| 對假 ERP 開發命令、核准、outbox、對帳 | 正式部署拓撲 | 資料放置區域未簽 |

針對假 ERP 開發 L3 是可以的，因為工程設計已定義 A 級能力的契約。風險是 M0 判定若為 B 或 C 級，執行器與對帳要改。所以 L3 排在唯讀之後，並把 ERP 互動全部收在 `internal/ports` 的介面後面。

## 03　工作包

工作包對應的階段：WP0–WP3 屬 S0，WP4–WP6 屬 S1，WP7 的第 1、2 步屬 S3，第 3、4 步屬 S4，WP8 屬 S5。各階段的完整驗收標準以 [Operations-Phases.md](Operations-Phases.md) 為準，下面的「完成」只是摘要。

### WP0　ERP 能力實測　·　ERP 負責人、後端一人

- 做：照 `M0-ERP-Contract.md` 填寫並實測。
- 完成：§04 能力判定與 §05 待簽事項簽核。
- 擋住：WP7 的真實對接、WP8。

### WP1　既有程式碼複核　·　後端一人

- 做：取得儲存庫與 commit。對工程設計 §02 表中六列逐一寫行為測試，確認現象仍在。錄製既有 API 的去識別請求、回應、錯誤碼作為相容基準。
- 完成：六列各有「已確認／已修復／描述不符」結論與測試。更新工程設計 §02。
- 擋住：WP8。

### WP2　儲存庫骨架與契約　·　後端、前端各一人

- 做：照工程設計 §08 建目錄。由 `openapi.yaml` 產生 Go 介面與 TypeScript 型別。CI 跑格式、`go vet`、`go test`、契約破壞性變更檢查。本機環境用 compose 啟動 PostgreSQL、S3 相容儲存、OpenFGA。
- 完成：空庫套用 migration 成功；`go build ./...` 通過；前端能匯入產生的型別。
- 依賴：無。

### WP3　假 ERP 與固定測資　·　後端一人

- 做：`tests/fixtures` 放驗收手冊 §01 的測資（W-1001、A-P1-B01、T7、兩租戶三據點）。假 ERP 實作 A 級契約：完工單一命令、條件版本、防重鍵、依鍵查單，並可注入延遲、丟回覆、部分成功、拒絕。固定時鐘可推進。
- 完成：一個指令重設到 09:50 基準狀態。四種故障各有開關。
- 依賴：WP2。
- 註：M0 取得真實規格後，假 ERP 的介面要對齊真實 ERP，不是反過來。

### WP4　領域規則　·　後端

- 做：`internal/domain` 純函式，傳入固定時間與版本，不碰網路與資料庫。
  - 三方合併（工程設計 §04 投影演算法六列）
  - 命令狀態機（§05 狀態表，只准合法前進）
  - 試算與包裝換算（十進位，不用 float64）
  - 可用量：帳面 − 有效預留，`reflected` 不重扣
  - 六個指標的口徑（PRD §04 指標字典）
- 完成：合併六列各有表格測試；狀態機有屬性測試（任意事件序列不會倒退）；PRD §03 的數字全部重現：可承諾量 7、完工後帳面 8、可用 5、一包短缺 3。
- 依賴：WP2。

### WP5　唯讀管線與投影（P0-a）　·　資料、後端

- 做：合成來源 → 落地 → 清洗 → 版本與 manifest → PostgreSQL staging → 投影到 `object_current`。來源過期判定。指標快照。
- 完成：T05、T06、T07、T09 以合成資料通過。同一批重送不重複發佈。
- 依賴：WP2、WP3。真實 ERP 擷取等 WP0。

### WP6　唯讀 API、串流與戰情室（P0-a）　·　後端、前端

- 做：`GET /dashboard`、`/work-orders`、`/work-orders/{id}`、`/sources`、`/runs/{id}`、`/events`。OpenFGA 與政策層接上讀取路徑。Nuxt 做總覽、明細、物件詳情、資料健康、大螢幕。
- 完成：T13、T24 通過；T14、T15 通過唯讀部分（串流補送與重設、過期顯示與停用），完整案例分別在 S3、S4。四種空狀態文案正確。兩個瀏覽器同步呈現。
- 依賴：WP4、WP5。

### WP7　協作與受控動作（P0-b、P0-c，對假 ERP）　·　後端、前端

- 做，依序：
  1. 指派與版本檢查（T12、T14），異常佇列（T16），重建期間指派（T10）
  2. 試算（T17 的試算部分），附件上傳與掃描（T11、T25）
  3. 提案、覆核、衝突、本地原子交易（T01、T02、T17、T18、T19、T21、T22）
  4. outbox、worker 租約與 fencing、派送、回讀、對帳（T03、T04、T15、T20、T23）
- 完成：列出的案例對假 ERP 全部通過，含 `go test -race`。
- 依賴：WP6。第 4 步的真實 ERP 驗證等 WP0。

### WP8　真實 ERP 整合與切換　·　後端、維運

- 做：ERP 介面接真實沙箱。T01–T27 在沙箱重跑。壓測（T26）、復原演練（T27）。照工程設計 §02「分批切換 Go 服務」執行。
- 完成：M2 通過條件。
- 依賴：WP0 判定為 A 級、WP1、WP7。若為 B 或 C 級，先回頭重估範圍。

### 依賴關係

~~~text
WP0 ERP 實測 ─────────────────────────────────┐
WP1 舊程式碼複核 ─────────────────────────────┤
WP2 骨架 ─┬─ WP3 假 ERP ─┬─ WP5 管線 ─┐       ├─ WP8 真實整合
          └─ WP4 領域 ───┴────────────┴─ WP6 唯讀 ─ WP7 動作 ─┘
~~~

WP0、WP1、WP2 同時開始。

## 04　本機環境

需要：Go、Node.js、Python、PostgreSQL 16、Docker（OpenFGA 與 S3 相容儲存）。版本鎖定寫在儲存庫，升級留紀錄。

啟動順序（工程設計 §08）：

1. 起 PostgreSQL、物件儲存、OpenFGA、假 ERP，設固定時鐘。
2. 套 migration、寫入授權模型與測資。
3. 跑一次資料建置與對帳。
4. 起 API、worker、Nuxt。

資料庫連線規則，違反會造成租戶外洩：

- 應用連線用非擁有者、無 `BYPASSRLS` 的角色。
- 每個交易開頭 `set local app.tenant_id = '<uuid>'`。沒設時所有查詢回零列。
- 交易內的查詢全部綁同一個 tx，包含稽核與 outbox。
- 連線池重用測試必過（T24）。

## 05　每個工作都要守的規則

出自工程設計與驗收手冊，code review 逐條檢查。

| 規則 | 出處 |
|---|---|
| 數量與金額用十進位型別，不用 float64 | 工程設計 §01 |
| 所有寫入要求 `Idempotency-Key`；物件動作另要求 `If-Match` | §06 |
| 不在 HTTP handler 內起 goroutine 承擔正式交易；先持久化命令，再由 worker 領取 | §01 |
| 外部呼叫不放在資料庫交易內 | §01 |
| 逾時、5xx、不完整回覆一律 `unknown`，只查單、不重送 | §05 |
| 不因數值相同就判定成功；確認需交易號與明細證據 | §04、§05 |
| SSE 只送識別與版本，不送欄位值 | §06 |
| 無權物件回 404；錯誤訊息不含 SQL、憑證、來源原文 | §06 |
| 未知值是 `null`，不是 0 | PRD §04 |
| 重播、重建、回放不得觸發 ERP 命令 | §03、§04 |
| 提交訊息與 PR 不加 AI 署名 | 團隊慣例 |

## 06　草稿的驗證狀態

| 檔案 | 已驗證 | 未驗證 |
|---|---|---|
| `contracts/openapi.yaml` | YAML 可解析，所有 `$ref` 可解析，`operationId` 不重複 | 未跑 OpenAPI linter，未實際產生 Go 與 TypeScript 程式碼 |
| `db/migrations/00001_init.sql` | 在 PostgreSQL 16 空庫可升可降；租戶 RLS 與 `ux_open_completion` 行為符合預期 | 未用 Goose 執行；未做效能與索引驗證 |
| `Operations-Authz.md` 的 OpenFGA 模型 | 無 | 未用 `fga model validate` 驗證語法 |
| `Operations-UI.md` | 無 | 未經使用者走查 |

WP2 的第一件事是把上表右欄補驗完，有錯直接修草稿。
