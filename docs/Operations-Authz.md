# 即時營運戰情室｜角色矩陣與授權模型

**草稿 1.0　·　2026-12-15　·　待資安負責人簽核**

依據 PRD §02 角色表與工程設計 §07。矩陣是把 PRD 的文字邊界展開成逐操作的允許與拒絕；OpenFGA 模型是提案，尚未用 `fga model validate` 驗證。

## 01　三層檢查

每個請求依序通過，任一層拒絕即拒絕，拒絕原因寫入 `audit_event`。

| 層 | 負責 | 回答的問題 |
|---|---|---|
| PostgreSQL RLS | 租戶隔離 | 這列屬於當前租戶嗎 |
| OpenFGA | 關係 | 這個人對這個據點、工單、附件有這種關係嗎 |
| Go 政策層 | 情境規則 | 職責分離、狀態、資料新鮮度、版本、欄位遮罩 |

OpenFGA 失聯時停寫，讀取也不得從快取放行。

## 02　角色 × 操作矩陣

✓ 允許　·　△ 有條件　·　空白 拒絕

| 操作（API） | 值班主管 | 現場技師 | 倉管 | 財會 | 資料管理員 | 平台維運 | 稽核 | 大螢幕 |
|---|---|---|---|---|---|---|---|---|
| 總覽 `GET /dashboard` | ✓ 管轄據點 | ✓ 本據點 | ✓ 本據點 | ✓ | ✓ | | ✓ | ✓ 遮罩 |
| 工單清單與詳情 | ✓ 管轄據點 | △ 僅獲派案件 | ✓ 本據點 | ✓ | ✓ | | ✓ 遮罩 | |
| 看金額與成本欄位 | ✓ | | | ✓ | | | | |
| 看客戶與技師個資 | ✓ | △ 僅獲派案件 | | | | | | |
| 指派追蹤人 `assign` | ✓ | | | | | | | |
| 異常認領、轉派、註記、暫停 | ✓ | △ 僅註記 | △ 僅缺料類 | | | | | |
| 試算 `POST /scenarios` | ✓ | △ 僅獲派案件 | ✓ | | | | | |
| 提出完工 `complete` | | △ 僅獲派案件 | | | | | | |
| 覆核 `decision` | △ 不得核准自己的提案 | | | | | | | |
| 查單 `reconcile` | ✓ | | | ✓ | | ✓ | | |
| 對帳中心人工結案 | △ 雙人覆核 | | | △ 雙人覆核 | | | | |
| 裁定衝突 `resolve` | ✓ 業務欄位 | | | | ✓ 來源對照 | | | |
| 上傳附件 | ✓ | △ 僅獲派案件 | | | | | | |
| 下載附件 | ✓ | △ 僅獲派案件 | | ✓ | | | ✓ | |
| 資料健康 `GET /sources`、`/runs/{id}` | | | | | ✓ | ✓ | ✓ | |
| 啟動建置 `POST /sources/{id}/runs` | | | | | ✓ | | | |
| 改欄位規則、來源對照 | | | | | △ 第二人覆核 | | | |
| 讀稽核紀錄 | | | | | | | ✓ | |
| 事件串流 `GET /events` | 依上述讀取權逐事件過濾 | 同左 | 同左 | 同左 | 同左 | 僅技術事件 | 同左 | 僅指標事件 |

Explorer 的三個唯讀端點（`GET /ontology`、`GET /objects`、`GET /objects/{type}/{id}`，分支 `feat/explorer`）沒有新增 OpenFGA 類型，規則只有一條，**待資安簽核**：

- 工單的可見性與上表「工單清單與詳情」完全相同。
- 其他類型（技師、據點、倉料批、證據、發票草稿）的物件，只有與呼叫者看得到的工單相連才看得到；連結也只列出看得到的物件。
- 技師物件與證據的上傳者另需該工單的個資權限；金額欄位另需金額權限。沒有權限時，技師物件整個不出現，欄位回 `masked`。
- 大螢幕身分列不出任何物件（清單 403、單一物件 404）；`/ontology` 的定義對所有登入者相同，但它的物件數為 null。
- 證據不回傳儲存位置；API 角色對 `attachment.storage_key` 沒有欄位讀取權。

這條規則的代價是沒有被任何可見工單耗用的倉料批看不到。若要讓倉管看整個倉庫，須在 OpenFGA 模型增加倉料批類型，另行簽核。

明確禁止，任何角色都沒有對應 API：

- 修改帳面庫存、成本、應收；作廢或補開發票。這些只能在 ERP 內做。
- 倉管回報盤差只建立盤差案，不改 `stock_bucket.on_hand`。
- AI 助理沒有自己的身分。它以委託者的權限查詢，不能呼叫 `decision`、不持有 ERP 密鑰。

待資安確認的四格：技師能否看本據點其他工單的摘要、財會是否限定據點、稽核的遮罩範圍、主管能否代技師提出完工（PRD 只寫技師送審，本稿照此不開放）。

## 03　Go 政策層規則

OpenFGA 表達不了的條件，放在 `internal/app` 的政策函式，純函式、可單測。

| 規則 | 觸發點 | 驗收 |
|---|---|---|
| 核准者 ≠ 提案者 | `decision` | T18 |
| `proposal_hash` 與當前提案一致 | `decision` | T18 |
| 依賴來源未過期（ERP 180 秒） | `complete`、`decision`、派送前 | T15 |
| 依賴版本未變動 | `decision`、派送前 | T01、T02 |
| 派送前重驗提案者與核准者的權限仍有效 | worker 領取後、外呼前 | T18 |
| 物件未凍結、無未決衝突 | 所有寫入 | T02、T23 |
| 人工結案需兩名不同使用者 | 對帳中心 | T23 |
| 規則變更需第二人覆核並先列影響清單 | 資料管理 | T08 |
| 欄位遮罩：無金額權者 `FieldValue.status = masked` 且不含值 | 所有讀取、匯出、SSE | T24、T25 |
| 無權物件回 404，不回 403，不透露存在與否 | 所有讀取 | T24 |

## 04　OpenFGA 模型（提案）

存成 `contracts/authz.fga`。模型版本寫入每筆 `approval` 與 `audit_event`。

~~~fga
model
  schema 1.1

type user

type group
  relations
    define member: [user]

type tenant
  relations
    define finance: [user, group#member]
    define data_steward: [user, group#member]
    define platform_ops: [user, group#member]
    define auditor: [user, group#member]

type site
  relations
    define tenant: [tenant]
    define supervisor: [user, group#member]
    define technician: [user, group#member]
    define warehouse: [user, group#member]
    define wallboard: [user]
    define finance: finance from tenant
    define data_steward: data_steward from tenant
    define auditor: auditor from tenant
    define can_view_dashboard: supervisor or technician or warehouse or wallboard or finance or data_steward or auditor
    define can_list_work_orders: supervisor or warehouse or finance or data_steward or auditor
    define can_manage_alerts: supervisor

type work_order
  relations
    define site: [site]
    define assigned_technician: [user]
    define can_view: assigned_technician or can_list_work_orders from site
    define can_view_amount: supervisor from site or finance from site
    define can_view_pii: assigned_technician or supervisor from site
    define can_assign: supervisor from site
    define can_simulate: assigned_technician or supervisor from site or warehouse from site
    define can_propose_complete: assigned_technician
    define can_decide: supervisor from site
    define can_reconcile: supervisor from site or finance from site
    define can_attach: assigned_technician or supervisor from site
    define can_download_evidence: assigned_technician or supervisor from site or finance from site or auditor from site

type source
  relations
    define tenant: [tenant]
    define can_view_health: data_steward from tenant or platform_ops from tenant or auditor from tenant
    define can_run: data_steward from tenant
~~~

### 關係資料從哪裡來

| 關係 | 來源 | 更新時機 |
|---|---|---|
| `site#supervisor`、`#warehouse`、`#technician` | 企業 OIDC 群組對照表（待資安提供） | 登入時同步，加上定時對帳 |
| `work_order#assigned_technician` | ERP 工單的技師指派 | 投影交易內隨物件更新寫入 |
| `work_order#site` | ERP 工單的據點 | 同上 |
| `tenant#*` | 人工維護 | 變更需稽核 |

`assigned_technician` 的寫入與投影不在同一個資料庫交易內。先寫 PostgreSQL、經 outbox 寫 OpenFGA；撤權（技師被改派）走同一條路，並在本地記撤權紀錄，高風險動作同時核對本地紀錄與 OpenFGA 強一致查詢。

## 05　對應測資

驗收手冊 §01 的固定人員對應如下，放進 `tests/fixtures/authz.yaml`。

| 測資 | 關係 |
|---|---|
| T7 | `site:A#technician`、`work_order:W-1001#assigned_technician` |
| U1 | 驗收手冊只說是追蹤人，角色待定。追蹤人是平台欄位，本身不帶授權關係 |
| M1、M2 | `site:A#supervisor` |
| B 主管 | `site:B#supervisor` |
| 稽核 | `tenant:demo#auditor` |
| 大螢幕 | `site:A#wallboard` |
| 租戶 other 的同名帳號 | 只在 `tenant:other` 下有關係 |
