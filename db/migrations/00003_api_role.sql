-- +goose Up
-- 批次 4：API 應用角色與總覽快照範圍。
-- 角色不是表擁有者、不能略過 RLS，只授權讀取 API 用到的表，唯一的寫入是 metric_snapshot 新增。
-- 密碼不放在 migration。本機由 tests/fixtures/reset.sql 設定，正式環境由部署流程注入。

-- +goose StatementBegin
do $$
begin
  if not exists (select 1 from pg_roles where rolname = 'ops_api') then
    create role ops_api login nosuperuser nobypassrls nocreatedb nocreaterole noinherit;
  end if;
end $$;
-- +goose StatementEnd

grant usage on schema public to ops_api;
grant select on
  object_current, active_release, dataset_version, source_run, source_attempt,
  outbox, metric_snapshot, action_request, receipt, stock_bucket, reservation
  to ops_api;

-- 總覽快照由 API 在讀取時寫入，所以只給這張表新增。不給 update、delete：
-- 快照不可變，過期清理由維運排程（擁有者角色）處理。RLS 的 with check 限定只能寫自己的租戶。
grant insert on metric_snapshot to ops_api;

-- 快照記下當時的據點範圍與擁有者。明細鑽取只認同一使用者建立、且仍在有效期內的快照。
alter table metric_snapshot
  add column site_ids uuid[],
  add column owner text,
  add column created_at timestamptz not null default now();

-- +goose Down
alter table metric_snapshot drop column site_ids, drop column owner, drop column created_at;
drop owned by ops_api;
drop role if exists ops_api;
