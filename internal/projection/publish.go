package projection

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func publish(ctx context.Context, tx pgx.Tx, source string, m Manifest, manifest Part, rows []record, release int64) error {
	tenant := uuid.MustParse(m.Tenant)
	_, err := tx.Exec(ctx, `insert into dataset_version
 (tenant_id,dataset,version,parent_version,mode,source_id,run_id,schema_version,mapping_version,model_commit,manifest_key,manifest_sha256,covered_at)
 values($1,$2,$3,nullif($4,''),$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		tenant, m.Dataset, m.Version, m.Parent, m.Mode, source, m.Run, m.Schema, m.Mapping, m.Model, manifest.Key, manifest.SHA, m.CoveredAt)
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		if err = stage(ctx, tx, tenant, rows, m, release); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `insert into active_release(tenant_id,dataset,release_id,version,policy_version)
 values($1,$2,$3,$4,1) on conflict(tenant_id,dataset) do update
 set release_id=excluded.release_id,version=excluded.version,switched_at=now()`, tenant, m.Dataset, release, m.Version)
	if err != nil {
		return err
	}
	// 同一租戶的事件序號按提交順序產生。
	_, err = tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1,1))`, m.Tenant)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `insert into outbox(tenant_id,seq,kind,release_id,payload)
 select $1,coalesce(max(seq),0)+1,'release.published',$2,jsonb_build_object('dataset',$3::text,'version',$4::text)
 from outbox where tenant_id=$1`, tenant, release, m.Dataset, m.Version)
	return err
}

func stage(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, rows []record, m Manifest, release int64) error {
	_, err := tx.Exec(ctx, `create temporary table incoming(
 external_key text, version bigint, object_id uuid, site_id uuid, payload jsonb, hash text, deleted boolean,
 primary key(external_key,version)) on commit drop`)
	if err != nil {
		return err
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"incoming"}, []string{"external_key", "version", "object_id", "site_id", "payload", "hash", "deleted"}, pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
		r := rows[i]
		data, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		return []any{r.id(), r.Version, uuid.NewSHA1(tenant, []byte("erp:work_order:"+r.id())), uuid.NewSHA1(tenant, []byte("site:"+r.Site)), data, digest(data), r.Deleted}, nil
	}))
	if err != nil {
		return fmt.Errorf("staging: %w", err)
	}
	_, err = tx.Exec(ctx, `insert into identity_map(tenant_id,source_ns,external_key,object_id,mapped_by)
 select distinct $1::uuid,'erp:work_order',external_key,object_id,'auto' from incoming on conflict do nothing`, tenant)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `update incoming i set object_id=m.object_id from identity_map m
 where m.tenant_id=$1 and m.source_ns='erp:work_order' and m.external_key=i.external_key and i.object_id<>m.object_id`, tenant)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `insert into base_history(tenant_id,source_ns,external_key,source_version,object_id,payload,payload_hash,tombstone,run_id)
 select $1,'erp:work_order',external_key,version::text,object_id,payload,hash,deleted,$2 from incoming on conflict do nothing`, tenant, m.Run)
	if err != nil {
		return err
	}
	// 同鍵同秒先保留所有版本，再只投影末版。墓碑保留識別與平台欄位。
	_, err = tx.Exec(ctx, `insert into object_current as o
 (tenant_id,object_type,object_id,display_key,site_id,status,due_at,base_version,policy_version,release_id,frozen_reason,attrs,provenance)
 select $1,'work_order',object_id,payload->>'key',site_id,payload->>'status',nullif(payload->>'due_at','')::timestamptz,
 version::text,1,$2,case when deleted then 'tombstone' end,
 jsonb_build_object('site',payload->>'site','tombstone',deleted,'completed_at',nullif(payload->>'completed_at','')),
 jsonb_build_object('source','erp','run_id',$3::text,'version',version,'external_key',external_key,
 'status',payload->>'status_run','due_at',payload->>'due_run','covered_at',$4::text)
 from (select distinct on (external_key) * from incoming order by external_key,version desc) latest
 on conflict(tenant_id,object_type,object_id) do update set
 status=excluded.status,due_at=excluded.due_at,base_version=excluded.base_version,release_id=excluded.release_id,
 frozen_reason=case when excluded.frozen_reason is not null then excluded.frozen_reason when o.frozen_reason<>'tombstone' then o.frozen_reason end,
 attrs=o.attrs||excluded.attrs,provenance=excluded.provenance,revision=o.revision+1,updated_at=now()`,
		tenant, release, m.Run, m.CoveredAt.Format(time.RFC3339Nano))
	return err
}
