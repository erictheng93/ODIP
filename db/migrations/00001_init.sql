-- +goose Up
-- 即時營運戰情室 初始結構（草稿 0.1，2026-12-15）
-- 依據工程設計 1.1 §04 邏輯資料表與 §05 約束片段展開到欄位級。
-- 欄位名稱與型別是提案；表名、唯一鍵與索引方向來自原文。
-- 數量一律 numeric，禁止 float。時間一律 timestamptz（UTC）。
-- 需要 PostgreSQL 13 以上（gen_random_uuid）。

-- ── L1 來源與版本 ────────────────────────────────────────────
create table source_run (
  tenant_id     uuid not null,
  source_id     text not null,
  run_id        text not null,
  mode          text not null check (mode in ('full','delta')),
  dry_run       boolean not null default false,
  state         text not null check (state in ('running','landed','built','published','quarantined','failed')),
  cursor_after  text,
  cursor_through text,
  received      bigint not null default 0,
  duplicates    bigint not null default 0,
  quarantined   bigint not null default 0,
  quarantine_reasons jsonb not null default '[]',
  error         text,
  started_at    timestamptz not null default now(),
  finished_at   timestamptz,
  covered_at    timestamptz,           -- 空批成功也要更新
  primary key (tenant_id, source_id, run_id)
);

create table dataset_version (
  tenant_id     uuid not null,
  dataset       text not null,
  version       text not null,
  parent_version text,
  mode          text not null check (mode in ('full','delta')),
  source_id     text not null,
  run_id        text not null,
  schema_version int not null,
  mapping_version int not null,
  model_commit  text not null,
  manifest_key  text not null,          -- 物件儲存上的 manifest 路徑
  manifest_sha256 text not null,
  covered_at    timestamptz not null,
  created_at    timestamptz not null default now(),
  primary key (tenant_id, dataset, version),
  foreign key (tenant_id, source_id, run_id) references source_run
);

create table active_release (
  tenant_id     uuid not null,
  dataset       text not null,
  release_id    bigint not null,        -- 單調遞增
  version       text not null,
  edit_watermark bigint not null default 0,
  policy_version int not null,
  switched_at   timestamptz not null default now(),
  primary key (tenant_id, dataset),
  foreign key (tenant_id, dataset, version) references dataset_version
);

create table identity_map (
  tenant_id     uuid not null,
  source_ns     text not null,          -- 公司＋來源＋類型
  external_key  text not null,
  object_id     uuid not null,
  mapped_by     text not null,          -- 'auto' 或使用者 ID
  reviewed_by   text,
  revoked_at    timestamptz,
  created_at    timestamptz not null default now(),
  primary key (tenant_id, source_ns, external_key)
);
create index ix_identity_object on identity_map (tenant_id, object_id);

-- 不可變來源值。只增不改。
create table base_history (
  tenant_id     uuid not null,
  source_ns     text not null,
  external_key  text not null,
  source_version text not null,         -- 來源單調版本；判斷新舊只看這個
  object_id     uuid not null,
  payload       jsonb not null,         -- 區分 absent（鍵不存在）與 null
  payload_hash  text not null,
  tombstone     boolean not null default false,
  valid_at      timestamptz,            -- 業務有效時間
  received_at   timestamptz not null default now(),  -- 系統得知時間，只供追蹤
  run_id        text not null,
  primary key (tenant_id, source_ns, external_key, source_version)
);
create index ix_base_object on base_history (tenant_id, object_id, received_at);

-- ── L2 物件、編輯與衝突 ──────────────────────────────────────
create table object_current (
  tenant_id     uuid not null,
  object_type   text not null check (object_type in
                ('work_order','technician','site','stock_bucket','evidence','invoice_draft')),
  object_id     uuid not null,
  display_key   text not null,          -- 例如 W-1001
  site_id       uuid,
  status        text,                   -- 正式值
  pending_status text,                  -- 待生效值
  due_at        timestamptz,
  revision      bigint not null default 1,   -- 只增不減，對外即 ETag
  base_version  text,
  edit_seq      bigint not null default 0,
  policy_version int not null,
  release_id    bigint,
  frozen_reason text,                   -- 墓碑、部分成功等凍結原因
  attrs         jsonb not null default '{}',   -- 稀疏屬性
  provenance    jsonb not null default '{}',   -- 欄位 → 來源、版本、時間、規則
  updated_at    timestamptz not null default now(),
  primary key (tenant_id, object_type, object_id)
);
create index ix_object_queue on object_current (tenant_id, site_id, status, due_at, object_id);
create unique index ux_object_display on object_current (tenant_id, object_type, display_key)
  where object_type <> 'work_order' or site_id is null;
create unique index ux_work_order_display on object_current (tenant_id, site_id, display_key)
  where object_type = 'work_order' and site_id is not null;

create table object_link (
  tenant_id     uuid not null,
  link_id       uuid not null default gen_random_uuid(),
  from_type     text not null,
  from_id       uuid not null,
  relation      text not null,          -- assigned_to、consumes、has_evidence、has_draft、at_site
  to_type       text not null,
  to_id         uuid not null,
  valid_from    timestamptz not null default now(),
  valid_to      timestamptz,
  primary key (tenant_id, link_id)
);
create index ix_link_from on object_link (tenant_id, from_id, relation);
create index ix_link_to   on object_link (tenant_id, to_id, relation);

create table edit_event (
  tenant_id     uuid not null,
  object_id     uuid not null,
  field         text not null,
  edit_seq      bigint not null,
  base_value    jsonb,                  -- 提出時看到的舊基值
  intent_value  jsonb,
  actor_id      text not null,
  on_behalf_of  text,
  reason        text not null,
  policy_version int not null,
  action_id     uuid,                   -- 由命令產生時填
  revoked_at    timestamptz,
  created_at    timestamptz not null default now(),
  primary key (tenant_id, object_id, field, edit_seq)
);

create table conflict (
  tenant_id     uuid not null,
  conflict_id   uuid not null default gen_random_uuid(),
  object_id     uuid not null,
  site_id       uuid,
  field         text not null,
  base_value    jsonb,
  source_value  jsonb,
  edit_value    jsonb,
  source_version text not null,
  rule          text not null,
  state         text not null default 'open' check (state in ('open','resolved')),
  decision      text,
  evidence      text,
  resolved_by   text,
  resolved_at   timestamptz,
  created_at    timestamptz not null default now(),
  primary key (tenant_id, conflict_id)
);
create index ix_conflict_open on conflict (tenant_id, site_id, created_at) where state = 'open';

-- ── 庫存與預留 ──────────────────────────────────────────────
create table stock_bucket (
  tenant_id     uuid not null,
  bucket_id     uuid not null,
  warehouse     text not null,
  sku           text not null,
  lot           text not null default '',
  base_uom      text not null,
  on_hand       numeric(18,6),          -- null 表示未知，不可當 0
  source_version text,
  unknown_reason text,                  -- 快照無法證明包含哪些異動時填，暫停新增耗料
  updated_at    timestamptz not null default now(),
  primary key (tenant_id, bucket_id),
  unique (tenant_id, warehouse, sku, lot)
);

create table reservation (
  tenant_id     uuid not null,
  action_id     uuid not null,
  line_id       text not null,
  bucket_id     uuid not null,
  base_qty      numeric(18,6) not null check (base_qty > 0),
  state         text not null default 'active' check (state in ('active','reflected','released')),
  erp_movement_id text,                 -- 對應的 ERP 異動分錄
  created_at    timestamptz not null default now(),
  closed_at     timestamptz,
  foreign key (tenant_id, bucket_id) references stock_bucket
);
create unique index ux_reserve on reservation (tenant_id, action_id, line_id);
create index ix_reserve_bucket on reservation (tenant_id, bucket_id) where state = 'active';
-- 可用量 = on_hand − sum(active 預留)。reflected 的預留已含在 on_hand 內，不再扣。

-- ── L3 命令、核准、回條 ─────────────────────────────────────
create table action_request (
  tenant_id     uuid not null,
  action_id     uuid not null default gen_random_uuid(),
  operation     text not null check (operation in ('complete')),
  work_order_id uuid not null,
  site_id       uuid not null,
  actor_id      text not null,
  idempotency_key text not null,
  request_hash  text not null,          -- 規範化請求雜湊；同鍵異雜湊回 409
  payload       jsonb not null,         -- 不可變請求摘要
  versions      jsonb not null,         -- 依賴的版本集合
  state         text not null default 'submitted' check (state in
                ('submitted','queued','dispatching','accepted','unknown','partial',
                 'confirmed','rejected','cancelled','expired','compensated')),
  blocked_reason text,
  owner_id      text,                   -- 對帳負責人
  attempts      int not null default 0,
  next_attempt_at timestamptz,
  lease_owner   text,
  lease_until   timestamptz,
  fencing_token bigint not null default 0,
  expires_at    timestamptz,
  created_at    timestamptz not null default now(),
  updated_at    timestamptz not null default now(),
  primary key (tenant_id, action_id)
);
create unique index ux_req_key on action_request
  (tenant_id, actor_id, operation, idempotency_key);
create unique index ux_open_completion on action_request
  (tenant_id, work_order_id)
  where operation = 'complete' and state in
  ('submitted','queued','dispatching','accepted','unknown','partial');
create index ix_action_dispatch on action_request (next_attempt_at)
  where state = 'queued' and blocked_reason is null;
create index ix_action_pending on action_request (tenant_id, site_id, updated_at)
  where state in ('accepted','unknown','partial');

create table approval (
  tenant_id     uuid not null,
  action_id     uuid not null,
  approval_id   uuid not null default gen_random_uuid(),
  approver_id   text not null,
  decision      text not null check (decision in ('approve','reject')),
  proposal_hash text not null,
  reason        text not null,
  authz_model_version text not null,
  superseded_at timestamptz,            -- 資料變動使舊核准失效時填
  created_at    timestamptz not null default now(),
  primary key (tenant_id, approval_id),
  foreign key (tenant_id, action_id) references action_request
);
create unique index ux_approval_active on approval (tenant_id, action_id)
  where superseded_at is null;
-- 核准者 ≠ 提案者由應用層在同一交易內檢查，並有 T18 覆蓋。

create table receipt (
  tenant_id     uuid not null,
  source_id     text not null,
  external_tx_id text not null,
  action_id     uuid not null,
  via           text not null check (via in ('response','sync','lookup')),
  payload       jsonb not null,
  ev_work_order boolean,                -- 四項業務證據：true 已核對、false 已知缺漏、null 未取得
  ev_stock_movement boolean,
  ev_technician_release boolean,
  ev_invoice_draft boolean,
  received_at   timestamptz not null default now(),
  foreign key (tenant_id, action_id) references action_request
);
create unique index ux_receipt on receipt (tenant_id, source_id, external_tx_id);

-- ── 可靠派送、防重、稽核 ────────────────────────────────────
create table outbox (
  event_id      uuid primary key default gen_random_uuid(),
  tenant_id     uuid not null,
  seq           bigint not null,        -- 租戶內交易鎖下配置，保證依提交順序；SSE 游標用這個
  kind          text not null,
  object_id     uuid,
  revision      bigint,
  release_id    bigint,
  payload       jsonb not null default '{}',
  created_at    timestamptz not null default now(),
  dispatched_at timestamptz,
  unique (tenant_id, seq)
);
create index ix_outbox_pending on outbox (created_at) where dispatched_at is null;

create table inbox (
  consumer      text not null,
  event_id      text not null,          -- 外部回條或來源事件的穩定鍵
  tenant_id     uuid not null,
  processed_at  timestamptz not null default now(),
  primary key (consumer, event_id)
);

-- 只能追加。部署時對應用角色 revoke update, delete, truncate。
create table audit_event (
  tenant_id     uuid not null,
  audit_id      uuid not null default gen_random_uuid(),
  at            timestamptz not null default now(),
  actor_id      text not null,
  on_behalf_of  text,
  operation     text not null,
  object_id     uuid,
  action_id     uuid,
  outcome       text not null check (outcome in ('allowed','denied','error')),
  deny_reason   text,
  authz_model_version text,
  business_reason text,
  masked_diff   jsonb,
  external_tx_id text,
  trace_id      text not null,
  primary key (tenant_id, audit_id)
);
create index ix_audit_time on audit_event (tenant_id, at);

-- ── 附件、試算、警示 ────────────────────────────────────────
create table attachment (
  tenant_id     uuid not null,
  attachment_id uuid not null,
  version       int not null,
  work_order_id uuid not null,
  storage_key   text not null,
  sha256        text not null,
  bytes         bigint not null,
  scan_status   text not null default 'pending' check (scan_status in ('pending','clean','rejected')),
  uploaded_by   text not null,
  uploaded_at   timestamptz not null default now(),
  primary key (tenant_id, attachment_id, version)
);
create index ix_attachment_wo on attachment (tenant_id, work_order_id);

create table scenario (
  tenant_id     uuid not null,
  scenario_id   uuid not null default gen_random_uuid(),
  work_order_id uuid not null,
  actor_id      text not null,
  lines         jsonb not null,
  result        jsonb not null,
  versions      jsonb not null,
  expires_at    timestamptz not null,   -- 建立後 10 分鐘
  created_at    timestamptz not null default now(),
  primary key (tenant_id, scenario_id)
);

create table alert (
  tenant_id     uuid not null,
  alert_id      uuid not null default gen_random_uuid(),
  object_id     uuid not null,
  site_id       uuid not null,
  rule          text not null,          -- overdue、due_soon、shortage、writeback_pending、stale_source
  severity      text not null check (severity in ('s1','s2','s3')),
  reason        text,
  owner_id      text,
  snoozed_until timestamptz,
  snooze_reason text,
  escalated_at  timestamptz,
  revision      bigint not null default 1,
  opened_at     timestamptz not null default now(),
  last_changed_at timestamptz not null default now(),
  closed_at     timestamptz,
  primary key (tenant_id, alert_id)
);
create unique index ux_alert_open on alert (tenant_id, object_id, rule) where closed_at is null;
create index ix_alert_queue on alert (tenant_id, site_id, severity, opened_at) where closed_at is null;

-- 認領、轉派、註記、暫停的軌跡。只增不改。
create table alert_event (
  tenant_id     uuid not null,
  alert_id      uuid not null,
  seq           bigint generated always as identity,
  kind          text not null check (kind in ('claim','transfer','note','snooze','resume','escalate','close')),
  actor_id      text not null,
  detail        jsonb not null default '{}',
  at            timestamptz not null default now(),
  primary key (tenant_id, alert_id, seq)
);

-- ── 租戶防線（RLS）──────────────────────────────────────────
-- 只是租戶隔離。據點與欄位遮罩由 OpenFGA 與 Go 政策層負責。
-- 應用角色不得為表擁有者，不得有 BYPASSRLS。每個交易開頭 set local app.tenant_id。
-- +goose StatementBegin
do $$
declare t text;
begin
  foreach t in array array[
    'source_run','dataset_version','active_release','identity_map','base_history',
    'object_current','object_link','edit_event','conflict','stock_bucket','reservation',
    'action_request','approval','receipt','outbox','inbox','audit_event',
    'attachment','scenario','alert','alert_event']
  loop
    execute format('alter table %I enable row level security', t);
    execute format('alter table %I force row level security', t);
    execute format(
      'create policy tenant_scope on %I
         using (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid)
         with check (tenant_id = nullif(current_setting(''app.tenant_id'', true), '''')::uuid)', t);
  end loop;
end $$;
-- +goose StatementEnd

-- +goose Down
drop table if exists alert_event, alert, scenario, attachment, audit_event, inbox, outbox,
  receipt, approval, action_request, reservation, stock_bucket, conflict, edit_event,
  object_link, object_current, base_history, identity_map, active_release,
  dataset_version, source_run cascade;
