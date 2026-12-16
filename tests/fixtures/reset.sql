begin;
-- 僅用於本機合成資料。應用連線不得沿用 migration 擁有者。
create role ops_pipeline login password 'localonly' nosuperuser nobypassrls;
grant usage on schema public to ops_pipeline;
grant select, insert, update on source_run, active_release, object_current to ops_pipeline;
grant select, insert on source_attempt, dataset_version, base_history, identity_map,
  metric_snapshot, outbox to ops_pipeline;
grant select on action_request, receipt, stock_bucket, reservation to ops_pipeline;
-- API 讀取角色由 migration 00003 建立，密碼只在本機測資設定。
alter role ops_api password 'localonly';
set local timezone = 'Asia/Taipei';
insert into object_current
  (tenant_id, object_type, object_id, display_key, site_id, status, due_at,
   revision, base_version, policy_version, attrs, updated_at)
select md5(org)::uuid, 'work_order', md5(org || site || 'W-1001')::uuid,
  'W-1001', md5(org || site)::uuid, 'in_progress', '2026-12-15 10:30+08',
  17, '41', 1, jsonb_build_object('tenant',org,'site',site) ||
  case when org='demo' and site='A' then
    '{"technician":"T7","occupied":true,"tracker":"U1","demand_ea":"2","pack_ea":"10","sku":"P1","lot":"B01"}'::jsonb
    else '{}'::jsonb end, '2026-12-15 09:50+08'
from (values ('demo','A'),('demo','B'),('other','A')) as fixture(org,site);

insert into stock_bucket (tenant_id,bucket_id,warehouse,sku,lot,base_uom,on_hand,source_version,updated_at)
values (md5('demo')::uuid,md5('A-P1-B01')::uuid,'A','P1','B01','EA',10,'1','2026-12-15 09:50+08');
insert into reservation (tenant_id,action_id,line_id,bucket_id,base_qty,created_at)
values (md5('demo')::uuid,md5('other-order')::uuid,'other',md5('A-P1-B01')::uuid,3,'2026-12-15 09:50+08');
insert into attachment (tenant_id,attachment_id,version,work_order_id,storage_key,sha256,bytes,scan_status,uploaded_by,uploaded_at)
values (md5('demo')::uuid,md5('D8')::uuid,1,md5('demoAW-1001')::uuid,'demo/A/D8',
  encode(sha256(convert_to('D8','UTF8')),'hex'),2,'clean','T7','2026-12-15 09:50+08');
commit;
