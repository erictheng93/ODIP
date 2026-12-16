-- +goose Up
-- Explorer：API 角色讀取證據（附件）。倉料批與預留已在 00003 授權。
-- 資料表由 00001 啟用並強制 RLS（tenant_scope），角色不是擁有者、不能略過。
-- 欄位層級授權：不含 storage_key。就算查詢寫錯，API 角色也讀不到物件儲存位置。
grant select (tenant_id, attachment_id, version, work_order_id, sha256, bytes, scan_status, uploaded_by, uploaded_at)
  on attachment to ops_api;

-- +goose Down
revoke select on attachment from ops_api;
