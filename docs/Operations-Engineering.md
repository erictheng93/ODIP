# 即時營運戰情室｜工程設計與開發指南

**設計基線 1.1　·　2026-12-15　·　資料、後端、前端、資安及維運**

本文件定義試點預期行為。路徑與 SQL 為目標設計或片段，現況判讀來自需求方提供的程式碼摘要，未取得指定儲存庫與 commit 進行複核。文末列出官方參考資料。本案的表名、交易協議、效能預算及部署選擇均為自行設計。

## 01　架構決策與參考界線

| 問題 | 官方資料可支持的範圍 | 本案決策 |
|---|---|---|
| 資料建置 | Foundry 提供快照、增量運算及不同轉換方式 [1][2] | 單機先驗證成本。日批小表全量，高頻工單增量。Spark 依量測再引入 |
| OSv2 | Funnel 批次流程含 Changelog、Merge changes、Indexing、Hydration [3] | 分離來源、編輯及查詢投影。提交時更新受影響投影，背景重建可重播 |
| 合併 | OSv2 有物件類型層級的編輯策略，包括依資料來源時間判斷 [4] | 本案增加欄位權威和三方比較。一般查詢讀已算好的投影，稽核才重播 |
| 物化 | 可將來源與編輯合成的最新物件狀態輸出為資料集 [5] | 固定版本匯出供分析，禁止自動回灌同一來源 |
| 外部執行 | 一般 Webhook 與 Writeback Webhook 執行順序和錯誤行為不同 [6] | 採非同步命令、查單與對帳契約。通知不得承擔正式交易 |

### 服務分工與流向

| 路徑 | 輸入、處理與輸出 | 失敗時的隔離邊界 |
|---|---|---|
| 資料路徑 | ERP／Excel／文件 → Go 管線（`internal/projection`）擷取或受控解析器 → 原始檔 → 以領域規則清洗 → Parquet 與 manifest → PostgreSQL 暫存及發佈 | 錯誤批次停在隔離區，沿用最後成功版並註記時效 |
| 互動路徑 | Nuxt → Go API → OpenFGA 與業務政策 → PostgreSQL 當前物件、關聯與指標 → SSE 更新 | 使用者與批次工作不共用 DuckDB，畫面不等待建置 |
| 執行路徑 | 核准交易 → outbox → 執行器 → ERP 業務 API → 查單與來源同步 → 對帳交易 → 畫面 | 外部呼叫不占用資料庫交易，結果不明時保留追蹤 |
| 分析路徑 | 已發佈的 Parquet 與 manifest、固定水位投影 → DuckDB、dbt 模型 → 遮罩與物化 → R2 Parquet → DuckDB 或 ClickHouse | 報表讀取獨立資源。匯出不得生成新操作 |

**部署選擇。** 後端核心引擎已定案採用 Go。首版建議使用模組化單體架構，Go API 與獨立工作程序共用一個 PostgreSQL 交易域。營運路徑的擷取、清洗與發佈由 Go 管線負責，以常駐迴圈加 `source_run` 排程，不部署 Dagster。分析路徑用 DuckDB 與 dbt，DuckDB 每次建置獨立檔案或單一寫入者 [7–9]。R2 存檔案及清單，不提供物件圖查詢。Nuxt 使用同源 API。Prometheus 收指標、Alertmanager 路由告警、Grafana 看工程健康。

**管線分工（2026-12-15 決策）。** 原設計由 Python（dlt、dbt、DuckDB、Dagster）承擔整條資料路徑，現改為混合：

- 營運路徑（來源 → `object_current`）用 Go。理由是 ERP 過期門檻 180 秒要求一兩分鐘一批、發佈須與投影同一個 PostgreSQL 交易、未提供／null／清空與版本判斷只保留 `internal/domain` 一份規則。
- 分析路徑（匯出、彙總、FR15）用 DuckDB 與 dbt，只讀已發佈的 Parquet，不在即時路徑上。試點階段尚未建置。
- 兩者的契約是 manifest 與 Parquet 分片的格式（§03 版本清單範本）。改動格式視為破壞性變更。日後若把擷取或清洗換成其他引擎，只要產出相同的 manifest，發佈器不需改動。
- 班表 Excel 先由 Go 解析。真實檔案若需要大量表格清理，可改用 Python 解析器，只負責產出原始 JSONL。
- 重新評估的條件，任一成立即檢討是否加入 Python 擷取或轉換層：來源超過三個、M0 判定 ERP 可用現成連接器、出現需由分析人員維護的口徑、FR16 立項。

**Temporal 的導入點。** 先保留 WorkflowPort。試點單步過帳可用 PostgreSQL 任務表與租約。若既有 Temporal 服務可用，或跨日審批、補償流程增多，採用 Temporal Go SDK，在獨立的 Go Worker 執行工作流程，與 API 共用同一套領域規則。每個命令僅啟用一種執行器。Workflow ID 固定為 tenant/action_id，外部 I/O 限 Activity，重試仍須業務防重 [10]。

### Go 核心實作基線

Go 是已確認的後端語言。以下套件及目錄為首版建議，團隊可依相容性測試調整。服務共用一個 Go module，按執行入口分開部署。前端與分析管線各自維護依賴。

| 邊界 | 建議工具 | 實作要求 |
|---|---|---|
| API 與 SSE | net/http、chi、OpenAPI | 由同一份契約產生 Go 介面與 TypeScript 型別，入口驗證請求。慢速訂閱者使用有界佇列，溢位時要求重新取得快照 |
| 資料存取 | pgx、pgxpool、sqlc、Goose | SQL 及 migration 入版控。交易由應用服務建立，交易中的查詢一律綁定同一個 tx，包含租戶上下文、稽核和 outbox |
| 領域規則 | Go 純函式與明確型別 | 合併、試算、狀態轉移傳入固定時間和版本，不直接操作網路。數量用定點或十進位型別，禁止用 float64 計帳 |
| 授權 | OIDC、OpenFGA Go SDK | 取得身分、檢查物件關係後再套用領域政策。核准與派送分別檢查，拒絕原因寫稽核 |
| 非同步工作 | Go Worker、可選 Temporal Go SDK | 每來源限制並行與速率。先將命令持久化，再由背景程序領取。禁止僅靠 HTTP handler 啟動 goroutine 承擔正式交易 |
| 監控 | slog、OpenTelemetry、Prometheus | 以 trace_id 串接 API、任務、ERP 查單與對帳。遮罩個資並限制指標維度 |

**取消、逾時與關機。** 查詢沿用請求的 context 並設期限。命令提交後由 Worker 以獨立期限執行，瀏覽器斷線不得取消已受理操作。關機先停止領取，再等候在途工作；超過期限仍未取得確定回覆的派送，重啟後按原鍵查單。API 與 Worker 分配獨立連線池預算，總上限須保留維運及資料匯入容量。

## 02　既有系統改造清單

先標記實際 commit，逐條做行為測試。若主線已修復，保留測試並調整工作量。既有 API 的相容性以錄製的去識別請求、回應和錯誤碼為準。

| 需求方提供的位置 | 待驗證現象 | 改造與切換證據 |
|---|---|---|
| packages/pipeline/src/executor.ts 約 288 行 | 記憶體陣列及動態 JS 運算 | 停用未受信任的 CUSTOM、DERIVE；白名單算子轉受控 SQL。舊範例重跑比對 |
| services/svc-datasets/src/routes/v2/pipelines.ts 約 533、574–620 行 | 從物件讀取、只在 HTTP 回傳 | 建置 API 回 run_id；正式上游限版本資料集。新程序可讀 outputDataset 及前版 |
| 同服務 connectivity.ts 約 45–49 行及 schedule | 只有設定、無執行器 | 建立來源探測、一次手動、兩次定時及一次中斷續跑證據 |
| scripts/sync-kelava-incremental.sh | 逐筆 upsert，缺倉儲版本 | 影子匯入及差異報表。切換前凍結舊寫入帳號，留唯讀查核 |
| services/svc-objects/src/store/object-store.ts 約 396–410 行 | 淺層合併混淆編輯來源 | 匯出舊值比對 ERP。無法歸因標 legacy_unknown，人工確認後再建 edit |
| services/svc-actions/src/objects-client.ts 約 105 行及 complete-service-job.ts 約 42–98 行 | 四次 PUT 部分成功、缺回寫與通知 | 改為單一命令，移除直接改正式欄位的入口。逐步注入故障驗證 outbox 與查單 |

不要求一次重寫 Node.js。先在舊路由後新增介面，針對讀取做新舊雙讀比對。正式交易只允許一條寫入路徑。舊客戶端若把 2xx 視為已完成，須先升級或禁止呼叫非同步動作，不能把 202 偽裝成完工。

### 分批切換 Go 服務

1. 先固定既有 HTTP 契約與測資，由 Go 接管內網連接、批次接收及唯讀投影。擷取游標由 Go 管線擁有（`source_run`）。Python 只用於分析路徑。每個來源只指定一個正式游標擁有者。
2. 對同一來源版本和編輯水位執行新舊雙讀，比對狀態、數量、權限遮罩與錯誤碼。Go 影子環境不得持有正式 ERP 寫入權。
3. 在各適用環境完成 T01–T27 並通過 ERP 沙箱整合驗證後，按據點停用舊派送、清點在途鍵、移交防重紀錄及查單責任，再啟用 Go 正式寫入。既有 API 可保留相容路由，所有正式命令由同一執行端處理。
4. 回退先關閉 Go 新派送，保留未決交易查核。舊版不能辨識新狀態與防重鍵時只恢復唯讀，待對帳完成才評估恢復寫入。

## 03　L1 來源、清洗與發佈契約

### 接入順序

1. 登錄來源擁有人、租戶、資料分類、允許網域、時區、主鍵、增量游標、刪除事件、頻率、速率限制、密鑰引用與樣本。擷取帳號唯讀，另設最小寫回帳號。內網採主動向外連線的受控代理。
2. 對 ERP 固定本次上界 H，讀取上次已發佈水位 W 至 H。優先使用變更序號。僅有時間戳時採重疊窗口及 (updated_at, source_id) 分頁，同鍵同秒多次變更另需版本序號或來源快照。無法保證者每日全比對並揭露侷限。
3. 原文以租戶、來源、批次、分片雜湊隔離保存。JSONL 保留擷取序列，CSV、Excel 保留原檔與編碼、工作表、欄位對照，拒絕巨集及超出解壓限制的檔案。禁止執行公式。PDF 通過掃描才可預覽。
4. Go 管線依來源排程，同一租戶來源單一有效租約。落地成功只推進擷取檢查點。轉換失敗從已落地批次重跑，不能拿擷取進度當營運發佈水位。
5. 清洗在 Go 管線內完成，呼叫 `internal/domain` 的規則；分析路徑的 dbt 模型另分 staging、intermediate、backing。將時間轉 UTC 並保留原時區，數量用 decimal、金額按幣別及最小單位，保留原始單位與轉換版本。自然鍵以租戶、公司、來源、類型與外部鍵界定；映射到穩定 UUID。
6. 驗證鍵唯一、必要欄位、狀態合法、關聯完整、筆數與對帳合計。主鍵重複且同版內容矛盾、金額失衡、必要欄消失均阻擋該發佈單元。可選備註格式錯誤隔離欄位並告警。來源空表突降要覆核，禁止推導大量刪除。
7. 先寫不可變 Parquet 分片再驗證大小與 SHA-256，最後寫 manifest。匯入 PostgreSQL staging、計算受影響鍵及差異，成功才以資料庫交易更新指標、水位和事件。R2 未引用檔案延後清理。相同 run 重送不得重複發佈。

### 版本清單範本

下列為縮短的合成範例。正式版每檔須有完整雜湊、位元組數、欄位結構版本及上游清單。增量版本須能沿 parent 找到完整基線，定期壓實並比對全量結果。

~~~json
{
  "tenant": "demo", "dataset": "work_orders", "version": "v42",
  "parent": "v41", "mode": "delta", "run_id": "r42",
  "cursor": {"after": 410, "through": 428},
  "schema": 3, "mapping": 7, "model_commit": "example-commit",
  "inputs": ["raw/erp/r42/part-0.jsonl"],
  "parts": [{"key": "backing/work_orders/v42/p0.parquet",
             "rows": 17, "bytes": 8920, "sha256": "example-only"}],
  "counts": {"received": 18, "duplicates": 1, "quarantined": 0},
  "covered_at": "2026-12-15T01:50:00Z"
}
~~~

**異動與重建。** 以來源版本及規範化雜湊判斷新增、變更、刪除和未變。部分更新須區分 absent、null、clear。刪除只接受 tombstone 或經驗證完整快照的差集。含未決操作的物件保留墓碑並凍結動作。主檔換算率改動時，沿反向相依重算受影響訂單與彙總。舊版回放不觸發命令。

### 第二條示範管線：每日商品淨銷售

電商訂單 API 經 dlt 分頁落地，DuckDB 載入清洗後的交易明細。dbt 先按 (tenant_id, event_id) 選最新有效版本，再以店家當地入帳日期、SKU、幣別彙總。假設 sale 與 refund 是獨立事件，輸入金額皆為非負，退款在退款日沖減。

~~~sql
select tenant_id, posting_day, sku, currency,
       sum(case when kind='refund' then -amount_minor
                else amount_minor end) as net_minor
from {{ ref('int_latest_postings') }}
where state='posted' and kind in ('sale','refund')
group by tenant_id, posting_day, sku, currency
~~~

每日小表全量重算。增量時先取變更前後的日期與 SKU 鍵集，刪除舊彙總後從完整有效明細重算受影響組，含最後一筆被撤銷的空組。示例同日售 1200、退款 200、退款重播一次，結果應為 1000。不同幣別不得相加。此支線驗證管線可重用性，不拖延工單試點。

## 04　L2 物件模型、索引與一致性

### 關係與基數

WorkOrder 隸屬一個 Site，透過 Assignment 保留歷次 Technician 分派，試點同時最多一位主技師。WorkOrder 有多筆 Consumption，各自指向一個 StockBucket（倉、SKU、批號、基準單位）。同一工單可有多份 Evidence、一張有效 InvoiceDraft 和多次 Action。外部交易號須連到原命令。關聯含有效起迄時間，禁止跨租戶連結。

| 邏輯資料表 | 唯一性或索引 | 責任 |
|---|---|---|
| source_run、dataset_version、active_release | 租戶＋來源＋run；租戶＋資料集＋版本 | 稽核擷取、父版、發佈指標、模型與水位 |
| identity_map、base_history | 租戶＋來源命名空間＋外部鍵＋版本 | 外部鍵對照、不可變來源值、事件及接收時間 |
| edit_event、conflict | 物件＋欄位＋事件序；未決衝突依據點及時間 | 舊基值、意圖、操作者、原因、規則版本、解決證據 |
| object_current、object_link | 租戶＋類型＋物件；關聯兩端各建索引 | 已解析值、正式與待生效狀態、版本、來源追蹤 |
| stock_bucket、reservation | 倉料批唯一；命令＋耗料行唯一 | 帳面量、有效預留與 ERP 異動對應 |
| action_request、approval、receipt | 防重鍵、單一有效核准、來源交易號 | 不可變請求摘要、版本集合、執行狀態與外部證據 |
| outbox、inbox、audit_event | 事件 UUID、消費者＋事件唯一；按租戶與時間索引 | 可靠派送、防重、審計及關聯追蹤 |
| attachment、scenario、alert | 文件版本、情境 ID、物件＋規則＋有效期 | 文件原文引用、短期試算與例外責任 |

所有唯一鍵與外鍵均帶 tenant_id。高頻條件 site_id、status、due_at、revision 用實體欄位。JSONB 留給稀疏屬性。典型索引為 (tenant_id,site_id,status,due_at,object_id)，待派送佇列用 next_attempt_at 部分索引。避免整份 JSON 無差別索引。讀取採鍵集分頁，限制 100 筆、兩跳與總節點上限 500。

### 投影演算法

對每欄比較舊來源 B、新來源 S、未結意圖 E。判斷依來源單調版本，接收時間只供追蹤。來源版本相同但內容不同進隔離。每次變更記錄 base_version、edit_seq、policy_version 和投影 revision。

| 條件 | 處理 |
|---|---|
| S 未提供該欄 | 部分事件保留 B。明確清空須符合欄位允許清空規則 |
| 無 E 或 E 已撤銷 | 使用合法 S。平台專屬欄位沿用平台值 |
| S 等於 B，E 有效 | 保留意圖。正式 ERP 欄仍顯示 B，平台欄顯示 E |
| S 與 E 相同且有對應交易、版本及明細證據 | 登記回音，依對帳結果收斂，不產生新命令 |
| S 與 E 相同但無證據 | 顯示來源值，操作仍待查。不得因字面相同判成功 |
| S、B、E 互異 | ERP 欄使用 S 並保留衝突；平台欄依政策使用 E 並記差異。未送的衝突命令禁止發送，已送的先查單 |

投影更新與版本遞增在同一交易。小批次依固定鍵順序鎖定相關物件，讀取當下有效編輯，再算查詢值和指標差額。大批重建先在影子代次綁定來源快照與編輯序號，追補期間變動；最後短暫阻擋相關寫入、補齊尾差、驗證校驗碼再切換 active_release。失敗仍讀舊版。重建不得令 revision 倒退或清掉未決意圖。

**歷史查詢。** 分開保存業務有效時間和系統得知時間，支援「當時看到什麼」和「事後修正後的當日結果」。匯出綁定發佈版、編輯水位、政策版本及遮罩規則。歷史查詢仍套用當前權限。物化產物標記 derived，禁止連回原輸入形成循環。

## 05　L3 命令、交易與 ERP 對帳

### 狀態與承諾

| 狀態 | 進入與可走的下一步 | 本地資源 |
|---|---|---|
| submitted | 通過初驗，待另一人覆核。可退回、撤回、過期或核准 | 只保存提案與版本，不占料 |
| queued | 核准及預留同時提交。可被執行器領取，未領取前可原子取消 | 鎖定有效完工意圖、建立預留 |
| dispatching | 已取得租約、將送出。回覆後轉 accepted、rejected、unknown 或 partial | 不允許使用者取消；租約失效先查單 |
| accepted | 已有 ERP 受理號，等待完整證據。可轉 confirmed、partial 或 unknown | 已包含在帳面量的明細停止重扣預留 |
| unknown | 逾時、回條遺失或無法判斷。只准查單與升級 | 保留尚未證實已扣的預留，禁止另起同業務命令 |
| partial | 已知部分成功。有缺項、金額或數量矛盾。轉人工處置或補償 | 凍結受影響範圍，保留所有已發生事實 |
| confirmed | 四項業務證據符合，正式結案 | 結清預留、關閉例外、記交易與來源版本 |
| rejected／cancelled／expired | 確認無外部效果才可撤銷意圖；退回後修改須新提案 | 釋放本命令的預留與暫存標記，保留稽核 |
| compensated | 補償單據已回讀且經覆核 | 原始過帳和反向單均保留，不刪歷史 |

另設 blocked_reason 表示過期、權限、版本或衝突阻擋。queued 被阻擋後禁止領取，已送出的案件持續查核。若已知無外部效果則取消並重新提案，不能悄悄改寫已核准內容。

### 本地交易邊界

**A．提出。** 驗證使用者、據點、權限、資料新鮮度、工單版本、技師狀態、耗料單位及附件。計算規範化請求雜湊。相同防重鍵、相同雜湊回原操作；不同雜湊回 409。重送先查既有結果並重驗讀取權，避免自身造成的 revision 變更讓重送失敗。

**B．核准。** 核准者與提案者分離。核准時比對的是來源及業務相依版本，提案本身新增的顯示標記不使自身失效。按租戶、物件類型及 UUID 排序鎖定工單、庫存桶、技師和草稿意圖；重驗所有相依版本與可用量。單一 PostgreSQL 交易寫入核准證據、工單待完成、庫存預留、技師待釋放、發票草稿意圖、投影、稽核及 outbox。任一步失敗全部回滾。多行同料先合計再檢查，防止分行超賣。

~~~sql
-- 約束片段。各資料表與角色需由正式 migration 建立。
create unique index ux_req_key on action_request
  (tenant_id, actor_id, operation, idempotency_key);
create unique index ux_open_completion on action_request
  (tenant_id, work_order_id)
  where operation='complete' and state in
  ('submitted','queued','dispatching','accepted','unknown','partial');
create unique index ux_receipt on receipt
  (tenant_id, source_id, external_tx_id);
create unique index ux_reserve on reservation
  (tenant_id, action_id, line_id);
~~~

**C．執行。** 多個 worker 以 FOR UPDATE SKIP LOCKED 領取，寫租約和遞增 fencing token 後提交。送出前再查封鎖、權限與業務前提。外呼帶穩定 action_id、ERP 預期版本、倉料批和單位。ERP 端亦須在自己的交易內驗證存量及狀態。舊 worker 不得用過期 token 更新狀態。外部副作用仍由 ERP 防重鍵保護。

**D．回讀。** 保存回條，按租戶、來源、外部交易號與命令鍵關聯。查明工單、耗料異動、技師釋放紀錄和草稿四項是否屬於同一業務交易。以明細證據確認，不用「庫存剛好少兩件」代替。來源可能早於 HTTP 回應抵達，兩條路都寫入同一 inbox 和對帳器，狀態只可合法前進。

**庫存不重扣。** 帳面 10、既有預留 3、新案預留 2，可用為 5。當 ERP 異動 −2 已包含在新帳面 8 時，在同一投影交易標記該筆預留 reflected，此時可用仍為 8 − 3＝5。其他三項證據缺失仍待查。若新庫存快照無法證明包含哪些異動，顯示未知並暫停該桶新增耗料，直到查到分錄。

### 外部能力分級

| ERP 能力 | 允許的模式 | 重試與失敗處理 |
|---|---|---|
| 單一原子業務命令、條件版本、穩定鍵防重及依鍵查詢 | 首版正式寫回 | 明確拒絕且無效果時釋放預留。未知只查單、不重送；查明未執行則轉 rejected 並釋放預留，要再做須重新提案 |
| 多支 API 各自防重，可查明細及反向單 | 後續採 Saga，首版只演練 | 每步有穩定子鍵及憑證。依已完成步驟逆序提出補償，需核准；不可逆項交財會 |
| 缺查單、防重或無法證明交易結果 | 唯讀與人工代辦 | 匯出人工任務，回填憑證並對帳。禁止自動重送及宣稱成功 |

試點可先設連線 3 秒、回應 15 秒。僅查詢採 5、15、45、120 秒加抖動退避，五分鐘未解升級，背景降頻查詢。429 遵循 Retry-After。5xx、網路逾時及不完整回覆預設 unknown。拒絕必須依 ERP 契約證明無副作用。防重鍵保存期須涵蓋最大重播、復原和查單窗口，過期未明移交人工。

## 06　API 與前端事件契約

路徑前綴 /ops/v1。租戶由已驗證的登入上下文決定。時間採 RFC 3339 UTC，數量為十進位字串，ID 為不透明字串。所有寫入要求 Idempotency-Key，物件動作另要求 If-Match，缺少版本回 428。回應均帶 trace_id。下例用簡短測試鍵。

| 方法與路徑 | 請求重點 | 回應及語意 |
|---|---|---|
| GET /dashboard | site、shift、as_of | cards、snapshot_id、covered_at、stale_sources、stream_cursor |
| GET /work-orders | snapshot_id、filter、cursor、limit | 同快照明細及 next_cursor，快照到期回 410 |
| GET /work-orders/{id} | include、depth | 正式值、待生效值、revision、引用、可用動作及 ETag |
| POST /scenarios | work_order_id、lines、versions | 200，情境 ID、缺口、限制、版本、10 分鐘到期時間 |
| POST /work-orders/{id}/assign | assignee、reason | 200，新 revision，僅更新平台追蹤人 |
| POST /work-orders/{id}/complete | 見下例 | 202，操作 ID 與查詢位址，僅代表受理提案 |
| POST /actions/{id}/decision | approve 或 reject、reason、proposal_hash | 202 或 200，綁提案版本，核准後排入佇列 |
| GET /actions/{id} | 無 | 狀態、事件、回條摘要、缺漏證據、允許的下一步 |
| POST /actions/{id}/reconcile | reason | 202，建立查詢工作，不送過帳 |
| GET /events | Last-Event-ID 或初始 cursor | text/event-stream，傳遞物件失效通知 |
| POST /sources/{id}/runs | mode、固定界線、dry_run | 202，回 run_id。唯資料管理角色可呼叫 |
| GET /runs/{id} | 無 | 水位、分片統計、隔離原因、版本和血緣 |
| POST /conflicts/{id}/resolve | expected_revision、decision、evidence | 200，新增裁定事件，改變交易內容時須重新提案 |

~~~http
POST /ops/v1/work-orders/W-1001/complete HTTP/1.1
Content-Type: application/json
If-Match: "17"
Idempotency-Key: demo-W1001-01

{"scenario_id":"S9","erp_version":"41","technician":"T7",
 "lines":[{"line_id":"L1","bucket":"A-P1-B01","qty":"2","uom":"EA"}],
 "evidence_ids":["D8"],"reason":"現場驗收完成"}
~~~

~~~json
{"action_id":"A9","state":"submitted","official_status":"in_progress",
 "requested_status":"completed","status_url":"/ops/v1/actions/A9",
 "trace_id":"demo-009"}
~~~

錯誤採 application/problem+json，含 type、title、status、code、trace_id、retryable 與可揭露的欄位差異。401 未登入、403 禁止動作、404 隱藏無權物件、409 防重鍵衝突或業務互斥、412 舊版本、422 數量或狀態不合法、429 限流、503 依賴不可用。不得將 SQL、憑證或來源原文放進錯誤。

### SSE、指標與同步

1. 初次讀取在同一一致視圖取得指標、快照及已提交事件水位。事件序號以租戶內交易鎖序列化配置，或採依提交順序的派送日誌。不能直接用可能倒序提交的自增主鍵當安全游標。
2. 通知只傳 event_id、kind、object_id、revision、release_id。先做物件授權，客戶端以 revision 去重後重取受影響資料。不得廣播未遮罩的前後值。
3. 每 15 秒心跳。斷線以 Last-Event-ID 補送，保留窗口提議 24 小時。游標過期送 reset，重新授權並重取全頁。降級時每 15 秒輪詢並標記更新模式。
4. 到期風險由分鐘排程重新計算，來源過期依心跳另計。明細快照可用短期成員清單保存，查詢仍重驗權限。撤權優先於維持舊快照相等。

## 07　權限、文件與 AI

身分由企業 OIDC 提供。OpenFGA 表達企業、據點、群組、物件與操作者關係；Go 政策層驗證職責分離、狀態、新鮮度、金額與欄位。高風險動作請求較強一致性並核對本地撤權紀錄 [11]。權限服務失聯時停寫，未能確認讀取權限的資料也不得從快取回傳。

資料庫使用非擁有者、無 BYPASSRLS 的執行角色，交易內設定租戶，驗證連線池重用時上下文不外洩。表啟用並強制 RLS [12]。以下僅為租戶防線，據點與欄位仍需額外策略。

~~~sql
alter table object_current enable row level security;
alter table object_current force row level security;
create policy tenant_scope on object_current
  using (tenant_id = nullif(current_setting('app.tenant_id',true),'')::uuid)
  with check (tenant_id = nullif(current_setting('app.tenant_id',true),'')::uuid);
~~~

- 附件使用私有儲存、隔離掃描和受控下載代理。每次下載重驗關係。版本換檔使舊抽取失效。匯出套用列、欄與公式注入防護，保存申請者、條件、雜湊與期限。
- 稽核保存操作者、委託者、權限模型版本、業務理由、遮罩差異、核准、外部交易號、時間及 trace。應用僅能追加，定期把摘要寫入獨立受保護儲存。保存、刪除及凍結期限由資料負責人簽核。
- P1 文件處理依文件版本、頁碼及段落建立索引。檢索前限縮授權範圍，回應前再驗證。內容一律視為資料，不能改變工具權限。第三方模型未獲准前不得傳送企業原文。
- AI 僅能查詢、解釋與產生情境。每項建議列來源、時間、限制與缺失。數量和成本交由確定性函式計算。人員檢視後另行提交，沿用標準審批。無證據、證據衝突或過期就列出缺口。

## 08　開發、部署及維運

### 建議模組與建置順序

| 目錄或模組 | 交付責任 | 最小自動測試 |
|---|---|---|
| contracts/ | OpenAPI、事件 schema、錯誤碼、ERP 能力與樣本 | 破壞性變更阻擋、舊客戶端契約 |
| data/dbt、data/assets | 分析路徑的 dbt 模型與物化輸出，讀已發佈的 Parquet。試點階段為空 | 與投影同水位的合計比對 |
| internal/domain、internal/projection | 權威、合併、單位、試算、狀態機；營運路徑的擷取、清洗、manifest、發佈與投影 | 屬性測試、時序亂序、版本單調、同批重播、晚到資料、全量增量等價 |
| cmd/api、cmd/worker、cmd/connector | Go 服務入口、背景工作與內網代理 | 啟停、期限、租約移交、並行上限 |
| internal/app、internal/ports、internal/adapters | 應用交易、授權、ERP、工作流程及儲存介面 | 交易注錯、當機、查單、撤權 |
| db/queries、db/migrations、internal/db | sqlc 查詢、Goose 版本與產生的 Go 程式碼 | 空庫、升級、RLS、交易回滾 |
| apps/console | Nuxt 看板、物件、對帳、例外 | 瀏覽器雙會話、鍵盤、斷線補送 |
| infra、tests/fixtures | 環境、資料庫演進、範例及復原流程 | 空庫安裝、前版升級、備份還原 |

本機以隔離 PostgreSQL、S3 相容測試儲存、OpenFGA、假 ERP 及固定時鐘啟動。先套 migration、權限模型、測資，再跑一次資料建置與對帳，最後啟動 API、worker、Nuxt。測試儲存與真實 R2 均需做契約驗證。所有依賴鎖版並保留升級記錄。CI 依序執行格式、靜態檢查、單元測試、資料模型、整合、瀏覽器與權限測試。發布前另跑壓測、復原及人工驗收。

### 容量決策

| 觀測到的現象 | 優先處理 | 進一步擴充條件 |
|---|---|---|
| 小表全量在更新預算內 | 保留全量，減少狀態維護 | 建置持續超出週期一半時，分析擷取及重算成本 |
| 單機記憶體或 I/O 吃緊 | 分區、欄位裁剪、外溢磁碟及調低並行 | 代表性全量重建仍超出復原窗口，才評估 Spark 與叢集成本 |
| 歷史彙總拖慢線上查詢 | 切離分析副本，預聚合 | 同負載下仍超時，測試 ClickHouse 的吞吐、成本與一致性 |
| 60 秒拉取無法達成來源目標 | 先量 ERP 延遲、限流及建置時間 | 取得來源日誌與重播能力後導入 CDC，監控偏移和缺口 |

單一 VPS 可跑開發驗證，正式拓撲須依故障域、備份和復原實測決定。建議試點以獨立資料庫及隔離運算資源測量。月成本拆為常駐運算、建置 CPU 時、儲存與請求、傳輸、備份、監控、模型用量及維運工時，按每千張已確認工單分攤。

### 監控與事故處置

- 追蹤 source_lag_seconds、build_duration、quarantine_rows、projection_lag、oldest_outbox_age、unknown_actions、reconcile_mismatch、api_latency、render_lag。標籤限制在服務、來源類別、狀態及區域，操作編號只放受控日誌。
- 來源逾時先凍結依賴該來源的動作，保留最後成功版。檢查來源、排程、原始檔和水位。補跑後比筆數及控制總額，覆核解除。積壓超過一個同步週期就通知值班。
- 發現重複過帳、租戶外洩或錯列完成，立即關閉該範圍新寫入與派送，保留查單，保存證據並核對所有在途交易。涉及資料外洩時同步封鎖相關讀取、下載及串流。
- 部署採先擴充 schema、雙讀、比對、切換、觀察再收舊欄。回退應用版本不撤銷真實 ERP 操作。復原時先隔離出口，還原 PostgreSQL 與檔案版本、重建投影、查核復原點之後的 ERP 單據及未決鍵，經雙人確認後才重啟派送。

## 09　官方參考資料與適用範圍

以下用於核對產品行為和技術限制。專案採用的狀態、門檻與權威策略應依實際 ERP 契約驗證。

1. [Palantir｜批次快照與增量](https://www.palantir.com/docs/foundry/pipeline-builder/datasets-computation-modes-for-batch)
2. [Palantir｜建立資料轉換](https://www.palantir.com/docs/foundry/code-repositories/create-transforms)
3. [Palantir｜Funnel 批次索引](https://www.palantir.com/docs/foundry/object-indexing/funnel-batch-pipelines)
4. [Palantir｜使用者編輯與衝突政策](https://www.palantir.com/docs/foundry/object-edits/how-edits-applied)
5. [Palantir｜物化輸出](https://www.palantir.com/docs/foundry/object-edits/materializations)
6. [Palantir｜動作與外部 Webhook](https://www.palantir.com/docs/foundry/action-types/explore-action-types)
7. [DuckDB｜並行存取與多程序寫入](https://duckdb.org/docs/1.4/connect/concurrency)
8. [dlt｜SQL 來源與增量游標](https://dlthub.com/docs/dlt-ecosystem/verified-sources/sql_database/configuration)
9. [dbt｜增量模型與唯一鍵](https://docs.getdbt.com/docs/build/incremental-models)
10. [Temporal｜Activity 與外部工作](https://docs.temporal.io/activities)
11. [OpenFGA｜一致性選項](https://openfga.dev/blog/query-consistency-options-announcement)
12. [PostgreSQL｜列層級安全政策](https://www.postgresql.org/docs/current/ddl-rowsecurity.html)
