-- +goose Up
-- 擷取上界與發佈水位分開，避免失敗批次被當成成功覆蓋。
alter table source_run
  add column requested_coverage timestamptz,
  add column page_count int check (page_count > 0),
  add column landed_inputs jsonb not null default '[]';

-- 保留每次嘗試，重跑同一 run 不會洗掉前一次失敗。
create table source_attempt (
  tenant_id uuid not null,
  source_id text not null,
  run_id text not null,
  attempt bigint generated always as identity,
  state text not null,
  detail text,
  inputs jsonb not null default '[]',
  recorded_at timestamptz not null default now(),
  primary key (tenant_id, source_id, run_id, attempt),
  foreign key (tenant_id, source_id, run_id) references source_run
);

create table metric_snapshot (
  tenant_id uuid not null,
  snapshot_id uuid not null default gen_random_uuid(),
  computed_at timestamptz not null,
  release_id bigint not null,
  covered_at jsonb not null,
  metrics jsonb not null,
  primary key (tenant_id, snapshot_id)
);

create unique index ux_version_run on dataset_version (tenant_id, source_id, run_id);
create index ix_history_version on base_history (tenant_id, source_ns, external_key, (source_version::bigint) desc)
  where source_ns = 'erp:work_order';

-- +goose StatementBegin
do $$
declare t text;
begin
  foreach t in array array['source_attempt','metric_snapshot'] loop
    execute format('alter table %I enable row level security',t);
    execute format('alter table %I force row level security',t);
    execute format('create policy tenant_scope on %I
      using (tenant_id = nullif(current_setting(''app.tenant_id'',true),'''')::uuid)
      with check (tenant_id = nullif(current_setting(''app.tenant_id'',true),'''')::uuid)',t);
  end loop;
end $$;
-- +goose StatementEnd

-- +goose Down
alter table source_run drop column requested_coverage, drop column page_count, drop column landed_inputs;
drop index ix_history_version, ux_version_run;
drop table metric_snapshot, source_attempt;
