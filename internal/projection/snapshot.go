package projection

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"pltr/internal/domain"
)

type ActionAvailability struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Reason  string `json:"blocked_reason,omitempty"`
}

type Dashboard struct {
	ID               string               `json:"snapshot_id"`
	Release          int64                `json:"release_id"`
	Coverage         map[string]time.Time `json:"covered_at"`
	Metrics          domain.Metrics       `json:"metrics"`
	OrderIDs         []string             `json:"-"`
	AvailableActions []ActionAvailability `json:"available_actions"`
}

// SnapshotMetrics 以原快照的唯一鍵集合鑽取，後到的變更不改寫原卡片。
func (p Pipeline) SnapshotMetrics(ctx context.Context, id string) (domain.Metrics, error) {
	var metrics domain.Metrics
	c, err := pgx.Connect(ctx, p.DSN)
	if err != nil {
		return metrics, err
	}
	defer c.Close(ctx)
	err = p.transaction(ctx, c, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "select metrics from metric_snapshot where tenant_id=$1 and snapshot_id=$2", p.Tenant, id).Scan(&metrics)
	})
	return metrics, err
}

// 過期門檻。管線快照與 API 讀取共用，避免兩處各寫一份。
const (
	ERPThreshold   = 180 * time.Second
	ShiftThreshold = 26 * time.Hour
)

// Snapshot 在同一個 MVCC 快照讀取已發佈版本和明細。時間由讀取端傳入。
// 此處只決定來源新鮮度，權限及其他前提須由上層疊加。
func (p Pipeline) Snapshot(ctx context.Context, now time.Time) (Dashboard, error) {
	var d Dashboard
	c, err := pgx.Connect(ctx, p.DSN)
	if err != nil {
		return d, err
	}
	defer c.Close(ctx)
	err = p.scoped(ctx, c, pgx.RepeatableRead, func(tx pgx.Tx) error {
		var err error
		d, err = LoadMetrics(ctx, tx, p.Tenant, now, nil)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `insert into metric_snapshot(tenant_id,computed_at,release_id,covered_at,metrics)
 values($1,$2,$3,$4,$5) returning snapshot_id::text`, p.Tenant, now, d.Release, d.Coverage, d.Metrics).Scan(&d.ID)
	})
	return d, err
}

// LoadMetrics 在呼叫端提供的交易內計算指標，不寫入任何資料。
// 呼叫端負責已設定租戶上下文的 REPEATABLE READ 交易，才能讓版本、水位與明細取自同一視圖。
// sites 為 nil 表示租戶全部據點，非 nil 則只計入這些據點的工單與操作；來源新鮮度不分據點。
func LoadMetrics(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, now time.Time, sites []uuid.UUID) (Dashboard, error) {
	var d Dashboard
	d.OrderIDs = []string{}
	d.Coverage = make(map[string]time.Time)
	var scope []string
	if sites != nil {
		scope = make([]string, len(sites))
		for i, id := range sites {
			scope[i] = id.String()
		}
	}
	err := func() error {
		s := domain.Snapshot{Now: now}
		rows, err := tx.Query(ctx, `select a.release_id,a.version,d.source_id,d.covered_at from active_release a
 join dataset_version d using(tenant_id,dataset,version) where a.tenant_id=$1`, tenant)
		if err != nil {
			return err
		}
		for rows.Next() {
			var release int64
			var version, id string
			var covered time.Time
			if err = rows.Scan(&release, &version, &id, &covered); err != nil {
				return err
			}
			d.Coverage[id] = covered.UTC()
			if id == "erp" {
				d.Release = release
				s.Version = version
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		s.Sources = []domain.Coverage{
			{ID: "erp", CoveredAt: d.Coverage["erp"], Threshold: ERPThreshold},
			{ID: "shift", CoveredAt: d.Coverage["shift"], Threshold: ShiftThreshold},
		}
		rows, err = tx.Query(ctx, `select a.action_id::text,a.state,min(r.received_at)
 from action_request a left join receipt r using(tenant_id,action_id)
 where a.tenant_id=$1 and a.state in ('accepted','unknown','partial') and ($2::uuid[] is null or a.site_id=any($2))
 group by a.tenant_id,a.action_id,a.state`, tenant, scope)
		if err != nil {
			return err
		}
		for rows.Next() {
			var a domain.Action
			var accepted *time.Time
			if err = rows.Scan(&a.ID, &a.State, &accepted); err != nil {
				return err
			}
			if accepted != nil {
				a.AcceptedAt = *accepted
			}
			s.Actions = append(s.Actions, a)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		// S1 合成工單每張至多一個 EA 需求。缺少指定倉料批或分錄時保持未知。
		rows, err = tx.Query(ctx, `select o.object_id::text,o.status,o.due_at,o.attrs->>'completed_at',
 a.action_id is not null,o.attrs->>'demand_ea',
 case when b.unknown_reason is null then
 (b.on_hand-coalesce((select sum(r.base_qty) from reservation r
 where r.tenant_id=b.tenant_id and r.bucket_id=b.bucket_id and r.state='active'
 and r.action_id is distinct from a.action_id),0))::text end
 from object_current o left join stock_bucket b on b.tenant_id=o.tenant_id and b.warehouse=o.attrs->>'site'
 and b.sku=o.attrs->>'sku' and b.lot=o.attrs->>'lot' and b.base_uom='EA'
 left join action_request a on a.tenant_id=o.tenant_id and a.work_order_id=o.object_id
 and a.operation='complete' and a.state in ('submitted','queued','dispatching','accepted','unknown','partial')
 where o.tenant_id=$1 and o.object_type='work_order' and o.frozen_reason is distinct from 'tombstone'
 and ($2::uuid[] is null or o.site_id=any($2))
 order by o.due_at nulls last,o.display_key,o.object_id`, tenant, scope)
		if err != nil {
			return err
		}
		for rows.Next() {
			var o domain.Order
			var status string
			var due *time.Time
			var completed, demand, available *string
			var pending bool
			if err = rows.Scan(&o.ID, &status, &due, &completed, &pending, &demand, &available); err != nil {
				return err
			}
			if due != nil {
				o.Due = *due
			}
			o.Cancelled = status == "cancelled"
			o.Confirmed = status == "completed" && !pending
			if demand != nil {
				var need domain.Need
				need.Required, err = domain.ParseQuantity(*demand)
				if err != nil {
					return err
				}
				if available != nil {
					need.Available, err = domain.ParseQuantity(*available)
					if err != nil {
						return err
					}
				}
				o.Needs = []domain.Need{need}
			}
			if completed != nil {
				o.CompletedAt, err = time.Parse(time.RFC3339Nano, *completed)
				if err != nil {
					return err
				}
			}
			s.Orders = append(s.Orders, o)
			d.OrderIDs = append(d.OrderIDs, o.ID)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		d.Metrics = s.Metrics()
		stale, known := s.Sources[0].Stale(now)
		action := ActionAvailability{Name: "complete", Enabled: known && !stale}
		if !action.Enabled {
			action.Reason = "stale_source"
		}
		d.AvailableActions = []ActionAvailability{action}
		return nil
	}()
	return d, err
}
