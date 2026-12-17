package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "pltr/contracts"
	"pltr/internal/db"
	"pltr/internal/domain"
	"pltr/internal/ports"
	"pltr/internal/projection"
)

// Service 是三層授權下的唯讀用例。
//
// 交易與外部呼叫的順序規則：OpenFGA 呼叫一律在資料庫交易之外。
// 需要先授權的流程是「先問 OpenFGA 得到可見的據點或物件識別，再開交易讀取並以識別限縮」；
// 需要先讀才能授權的流程是「開交易讀出、關閉，再問 OpenFGA，最後只用已讀出的資料組回應」。
type Service struct {
	DB             *db.Store
	Authz          ports.Authorizer
	Clock          domain.Clock
	SnapshotTTL    time.Duration
	EventRetention time.Duration
}

// KnownSources 是系統定義的來源。沒有任何執行紀錄時仍要出現在資料健康頁（狀態 unknown）。
var KnownSources = []string{"erp", "shift"}

func datasetOf(source string) string {
	if source == "shift" {
		return "shift"
	}
	return "work_orders"
}

func thresholdOf(source string) time.Duration {
	if source == "shift" {
		return projection.ShiftThreshold
	}
	return projection.ERPThreshold
}

func userRef(id ports.Identity) string       { return "user:" + id.User }
func siteRef(id string) string               { return "site:" + id }
func orderRef(id string) string              { return "work_order:" + id }
func sourceRef(t uuid.UUID, s string) string { return "source:" + t.String() + "_" + s }

type check struct{ relation, object string }

// checkAll 並行詢問 OpenFGA。任何一個失敗整批失敗，不回傳部分結果。
// 這些 goroutine 只做外部查詢，不持有任何資料庫交易。
func (s *Service) checkAll(ctx context.Context, id ports.Identity, checks []check) ([]bool, error) {
	out := make([]bool, len(checks))
	if len(checks) == 0 {
		return out, nil
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	sem := make(chan struct{}, 8)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for i, c := range checks {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			ok, err := s.Authz.Check(ctx, userRef(id), c.relation, c.object)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if first == nil {
					first = err
					cancel()
				}
				return
			}
			out[i] = ok
		}()
	}
	wg.Wait()
	if first != nil {
		return nil, mapAuthzError(ctx, first)
	}
	return out, nil
}

func mapAuthzError(ctx context.Context, err error) error {
	if errors.Is(err, ports.ErrAuthzUnavailable) {
		return ErrUnavailable
	}
	if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, context.Canceled) {
		return err
	}
	return err
}

func (s *Service) listObjects(ctx context.Context, id ports.Identity, relation, objectType string) (map[string]bool, error) {
	ids, err := s.Authz.ListObjects(ctx, userRef(id), relation, objectType)
	if err != nil {
		return nil, mapAuthzError(ctx, err)
	}
	set := make(map[string]bool, len(ids))
	for _, v := range ids {
		set[v] = true
	}
	return set, nil
}

func validUUIDs(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for v := range set {
		if _, err := uuid.Parse(v); err == nil {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// ---- /me ----

func (s *Service) Me(ctx context.Context, id ports.Identity) (api.Me, error) {
	me := api.Me{User: id.User, Sites: []struct {
		CanListWorkOrders bool   `json:"can_list_work_orders"`
		Id                string `json:"id"`
		Name              string `json:"name"`
	}{}}
	allowed, err := s.listObjects(ctx, id, "can_view_dashboard", "site")
	if err != nil {
		return me, err
	}
	candidates := validUUIDs(allowed)
	var checks []check
	for _, site := range candidates {
		checks = append(checks, check{"can_list_work_orders", siteRef(site)})
	}
	for _, source := range KnownSources {
		checks = append(checks, check{"can_view_health", sourceRef(id.Tenant, source)})
	}
	results, err := s.checkAll(ctx, id, checks)
	if err != nil {
		return me, err
	}
	canList := map[string]bool{}
	for i, site := range candidates {
		canList[site] = results[i]
	}
	for _, ok := range results[len(candidates):] {
		me.CanViewSources = me.CanViewSources || ok
	}
	// 只列出本租戶實際存在的據點。來自其他租戶的授權關係在這裡被 RLS 擋掉。
	var names map[string]string
	err = s.DB.Read(ctx, id.Tenant, func(tx pgx.Tx) (err error) {
		names, err = siteNames(ctx, tx, candidates)
		return err
	})
	if err != nil {
		return me, err
	}
	for _, site := range candidates {
		name, ok := names[site]
		if !ok {
			continue
		}
		me.Sites = append(me.Sites, struct {
			CanListWorkOrders bool   `json:"can_list_work_orders"`
			Id                string `json:"id"`
			Name              string `json:"name"`
		}{CanListWorkOrders: canList[site], Id: site, Name: name})
	}
	sort.Slice(me.Sites, func(i, j int) bool { return me.Sites[i].Name < me.Sites[j].Name })
	return me, nil
}

// siteNames 回傳候選據點中本租戶實際有工單的據點與名稱。其他租戶的授權關係在這裡被 RLS 擋掉。
func siteNames(ctx context.Context, tx pgx.Tx, candidates []string) (map[string]string, error) {
	names := map[string]string{}
	rows, err := tx.Query(ctx, `select site_id::text,coalesce(min(attrs->>'site'),site_id::text) from object_current
 where object_type='work_order' and site_id=any($1::uuid[]) group by site_id`, candidates)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var site, name string
		if err = rows.Scan(&site, &name); err != nil {
			return nil, err
		}
		names[site] = name
	}
	return names, rows.Err()
}

// erpCoverage 回傳目前發佈的 ERP 版本編號與覆蓋時間；尚未發佈時兩者皆為 nil。
func erpCoverage(ctx context.Context, tx pgx.Tx) (release *int64, covered *time.Time, err error) {
	err = tx.QueryRow(ctx, `select a.release_id,d.covered_at from active_release a
 join dataset_version d using(tenant_id,dataset,version) where d.source_id='erp'`).Scan(&release, &covered)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	return release, covered, err
}

// ---- /dashboard ----

func (s *Service) now(asOf *time.Time) time.Time {
	if asOf != nil {
		return *asOf
	}
	return s.Clock.Now()
}

func (s *Service) Dashboard(ctx context.Context, id ports.Identity, site *string, asOf *time.Time) (api.Dashboard, error) {
	var out api.Dashboard
	allowed, err := s.listObjects(ctx, id, "can_view_dashboard", "site")
	if err != nil {
		return out, err
	}
	candidates := validUUIDs(allowed)
	if site != nil {
		// 無權與不存在不可區分：不在授權集合內一律 404。
		if _, err := uuid.Parse(*site); err != nil || !allowed[*site] {
			return out, ErrNotFound
		}
		candidates = []string{*site}
	}
	now := s.now(asOf)
	err = s.DB.Snapshotting(ctx, id.Tenant, func(tx pgx.Tx) error {
		// 範圍 = 授權集合 ∩ 本租戶實際有資料的據點，防止其他租戶的授權關係滲入。
		var scope []uuid.UUID
		rows, err := tx.Query(ctx, `select distinct site_id::text from object_current
 where object_type='work_order' and site_id=any($1::uuid[]) order by 1`, candidates)
		if err != nil {
			return err
		}
		for rows.Next() {
			var raw string
			if err = rows.Scan(&raw); err != nil {
				rows.Close()
				return err
			}
			scope = append(scope, uuid.MustParse(raw))
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if len(scope) == 0 {
			if site != nil {
				return ErrNotFound
			}
			return ErrForbidden
		}
		d, err := projection.LoadMetrics(ctx, tx, id.Tenant, now, scope)
		if err != nil {
			return err
		}
		scopeIDs := make([]string, len(scope))
		for i, v := range scope {
			scopeIDs[i] = v.String()
		}
		var snapshot string
		err = tx.QueryRow(ctx, `insert into metric_snapshot(tenant_id,computed_at,release_id,covered_at,metrics,site_ids,owner)
 values($1,$2,$3,$4,$5,$6::uuid[],$7) returning snapshot_id::text`,
			id.Tenant, now, d.Release, d.Coverage, snapshotMetrics{d.Metrics, d.OrderIDs}, scopeIDs, id.User).Scan(&snapshot)
		if err != nil {
			return err
		}
		// 與指標同一個 REPEATABLE READ 視圖：已提交事件的水位。事件序號在交易鎖下配置，
		// 可見集合必為連續前綴，這個水位之後的事件才不會漏。
		var cursor int64
		if err = tx.QueryRow(ctx, `select coalesce(max(seq),0) from outbox`).Scan(&cursor); err != nil {
			return err
		}
		covered := map[string]time.Time{}
		for k, v := range d.Coverage {
			covered[k] = v.UTC()
		}
		out = api.Dashboard{
			Cards: Cards(d.Metrics), SnapshotId: snapshot, ComputedAt: now.UTC(), CoveredAt: covered,
			StaleSources: StaleSources(d.Metrics, d.Coverage), StreamCursor: fmt.Sprint(cursor),
		}
		return nil
	})
	return out, err
}

// ---- /work-orders ----

// 沿用指標 JSON 的原欄位，另存同一交易內依期限排序的工單識別碼。
type snapshotMetrics struct {
	domain.Metrics
	OrderIDs []string `json:"order_ids"`
}

type snapshotRow struct {
	snapshotMetrics
	sites []string
}

func (s *Service) loadSnapshot(ctx context.Context, id ports.Identity, snapshotID string) (snapshotRow, error) {
	var row snapshotRow
	if _, err := uuid.Parse(snapshotID); err != nil {
		return row, ErrGone
	}
	err := s.DB.Read(ctx, id.Tenant, func(tx pgx.Tx) error {
		var owner string
		var expired bool
		err := tx.QueryRow(ctx, `select metrics,coalesce(site_ids,'{}')::text[],coalesce(owner,''),
 now()-created_at > make_interval(secs => $2) from metric_snapshot where snapshot_id=$1::uuid`,
			snapshotID, s.SnapshotTTL.Seconds()).Scan(&row.snapshotMetrics, &row.sites, &owner, &expired)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrGone
		}
		if err != nil {
			return err
		}
		// 別人的快照與到期的快照對呼叫者都是「已到期」，不洩漏存在。
		if expired || owner != id.User || row.OrderIDs == nil {
			return ErrGone
		}
		return nil
	})
	return row, err
}

// orderScope 決定呼叫者在 scope（已限定為可看總覽的據點）內看得到哪些工單：
// full 是有整據點清單權的據點，individually 是其餘據點內個別有 can_view 的工單（例如獲派技師）。
// 兩者皆空回 ErrForbidden。OpenFGA 呼叫都在資料庫交易之外。
func (s *Service) orderScope(ctx context.Context, id ports.Identity, scope []string) (full, individually []string, err error) {
	var checks []check
	for _, site := range scope {
		checks = append(checks, check{"can_list_work_orders", siteRef(site)})
	}
	results, err := s.checkAll(ctx, id, checks)
	if err != nil {
		return nil, nil, err
	}
	full = []string{}
	partial := false
	for i, site := range scope {
		if results[i] {
			full = append(full, site)
		} else {
			partial = true
		}
	}
	if partial {
		set, err := s.listObjects(ctx, id, "can_view", "work_order")
		if err != nil {
			return nil, nil, err
		}
		individually = validUUIDs(set)
	}
	if len(full) == 0 && len(individually) == 0 {
		return nil, nil, ErrForbidden
	}
	return full, individually, nil
}

func (s *Service) ListWorkOrders(ctx context.Context, id ports.Identity, snapshotID string, filter *api.CardKind, cursor *string, limit *int) ([]api.WorkOrderSummary, *string, error) {
	snap, err := s.loadSnapshot(ctx, id, snapshotID)
	if err != nil {
		return nil, nil, err
	}
	ids := snap.OrderIDs
	if cursor != nil && *cursor != "" {
		pos := slices.Index(ids, *cursor)
		if pos < 0 {
			return nil, nil, ErrInvalid
		}
		ids = ids[pos+1:]
	}
	n := 50
	if limit != nil {
		n = *limit
	}
	if n < 1 || n > 100 {
		return nil, nil, ErrInvalid
	}

	// 授權先於讀取，且撤權優先於快照：快照內的據點必須現在仍可看總覽。
	dashboard, err := s.listObjects(ctx, id, "can_view_dashboard", "site")
	if err != nil {
		return nil, nil, err
	}
	var scope []string
	for _, site := range snap.sites {
		if dashboard[site] {
			scope = append(scope, site)
		}
	}
	full, individually, err := s.orderScope(ctx, id, scope)
	if err != nil {
		return nil, nil, err
	}
	if scope == nil {
		scope = []string{}
	}

	var members []string
	restrict := false
	if filter != nil {
		restrict = true
		for k := range Members(snap.Metrics, *filter).Yes {
			members = append(members, k)
		}
	}
	var rows []WorkOrder
	err = s.DB.Read(ctx, id.Tenant, func(tx pgx.Tx) error {
		if restrict && *filter == api.WritebackPending {
			// 成員鍵是操作識別，換成它們所屬的工單。
			mapped := []string{}
			r, err := tx.Query(ctx, `select distinct work_order_id::text from action_request where action_id::text=any($1)`, members)
			if err != nil {
				return err
			}
			for r.Next() {
				var w string
				if err = r.Scan(&w); err != nil {
					r.Close()
					return err
				}
				mapped = append(mapped, w)
			}
			if err = r.Err(); err != nil {
				return err
			}
			members = mapped
		}
		if restrict && *filter == api.StaleSources {
			members = []string{} // 成員是來源，不是工單。
		}
		var memberArg any
		if restrict {
			if members == nil {
				members = []string{}
			}
			memberArg = members
		}
		r, err := tx.Query(ctx, `select object_id::text,display_key,site_id::text,status,pending_status,due_at,revision,
 base_version,frozen_reason,attrs,provenance
 from unnest($6::uuid[]) with ordinality as snapshot(id, position)
 join object_current on object_id=snapshot.id
 where object_type='work_order' and frozen_reason is distinct from 'tombstone'
  and ($1::uuid[] is null or object_id=any($1))
  and site_id=any($2::uuid[])
  and (site_id=any($3::uuid[]) or object_id=any($4::uuid[]))
 order by snapshot.position
 limit $5`, memberArg, scope, full, individually, n+1, ids)
		if err != nil {
			return err
		}
		defer r.Close()
		for r.Next() {
			var w WorkOrder
			if err = r.Scan(&w.ID, &w.DisplayKey, &w.Site, &w.Status, &w.Pending, &w.DueAt, &w.Revision, &w.BaseVersion, &w.Frozen, &w.Attrs, &w.Prov); err != nil {
				return err
			}
			rows = append(rows, w)
		}
		return r.Err()
	})
	if err != nil {
		return nil, nil, err
	}
	var next *string
	if len(rows) > n {
		rows = rows[:n]
		v := rows[n-1].ID
		next = &v
	}

	// 個資權限逐列詢問（交易已關閉）。無法確認時整個請求失敗，不退回未遮罩的值。
	pii := make([]check, len(rows))
	for i, w := range rows {
		pii[i] = check{"can_view_pii", orderRef(w.ID)}
	}
	granted, err := s.checkAll(ctx, id, pii)
	if err != nil {
		return nil, nil, err
	}
	items := make([]api.WorkOrderSummary, len(rows))
	for i, w := range rows {
		summary := Summary(w)
		flags := Flags(snap.Metrics, w.ID)
		summary.Flags = &flags
		items[i] = MaskSummary(summary, Grants{PII: granted[i]})
	}
	return items, next, nil
}

// ---- /work-orders/{id} ----

func (s *Service) GetWorkOrder(ctx context.Context, id ports.Identity, rawID string, include []api.GetWorkOrderParamsInclude) (api.WorkOrderDetail, error) {
	var out api.WorkOrderDetail
	object, err := uuid.Parse(rawID)
	if err != nil {
		return out, ErrNotFound
	}
	var w WorkOrder
	var covered *time.Time
	var release *int64
	err = s.DB.Consistent(ctx, id.Tenant, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `select object_id::text,display_key,coalesce(site_id::text,''),status,pending_status,due_at,revision,
 base_version,frozen_reason,attrs,provenance,provenance->>'version' from object_current
 where object_type='work_order' and object_id=$1 and frozen_reason is distinct from 'tombstone'`, object).
			Scan(&w.ID, &w.DisplayKey, &w.Site, &w.Status, &w.Pending, &w.DueAt, &w.Revision, &w.BaseVersion, &w.Frozen, &w.Attrs, &w.Prov, &w.ProvVersion)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		release, covered, err = erpCoverage(ctx, tx)
		return err
	})
	if err != nil {
		return out, err
	}

	// 交易已關閉。先確認能看，無權與不存在同為 404。
	visible, err := s.checkAll(ctx, id, []check{{"can_view", orderRef(w.ID)}})
	if err != nil {
		return out, err
	}
	if err = Resolve(true, visible[0]); err != nil {
		return out, err
	}
	checks := []check{{"can_view_pii", orderRef(w.ID)}, {"can_view_amount", orderRef(w.ID)}}
	for _, name := range ActionNames() {
		checks = append(checks, check{ActionRelation(name), orderRef(w.ID)})
	}
	granted, err := s.checkAll(ctx, id, checks)
	if err != nil {
		return out, err
	}
	now := s.Clock.Now()
	stale := ERPStale(covered, now)
	fields := ApplyFieldPolicy(BuildFields(w, covered, stale && covered != nil), Grants{PII: granted[0], Amount: granted[1]})
	actions := make([]api.AvailableAction, 0, len(ActionNames()))
	for i, name := range ActionNames() {
		actions = append(actions, Availability(name, ActionState{Permitted: granted[2+i], Frozen: w.Frozen != nil, Stale: stale}))
	}
	out = api.WorkOrderDetail{
		Id: w.ID, DisplayKey: w.DisplayKey, Revision: int(w.Revision), Fields: fields, AvailableActions: actions,
	}
	if release != nil {
		r := fmt.Sprint(*release)
		out.ReleaseId = &r
	}
	for _, inc := range include {
		if inc == api.GetWorkOrderParamsIncludeLinks {
			links := []api.Link{}
			if w.Site != "" {
				links = append(links, api.Link{Type: api.LinkTypeSite, Id: w.Site, Relation: "at_site"})
			}
			if v, ok := str(w.Attrs, "technician"); ok && granted[0] {
				links = append(links, api.Link{Type: api.LinkTypeTechnician, Id: v, Relation: "assigned_to"})
			}
			out.Links = &links
		}
	}
	return out, nil
}

// ---- /sources 與 /runs/{id} ----

func (s *Service) viewableSources(ctx context.Context, id ports.Identity) ([]string, error) {
	var checks []check
	for _, source := range KnownSources {
		checks = append(checks, check{"can_view_health", sourceRef(id.Tenant, source)})
	}
	results, err := s.checkAll(ctx, id, checks)
	if err != nil {
		return nil, err
	}
	var out []string
	for i, ok := range results {
		if ok {
			out = append(out, KnownSources[i])
		}
	}
	return out, nil
}

// Sources 不回傳 source_run.error：該欄是原始錯誤文字，可能含資料庫或物件儲存訊息。
func (s *Service) Sources(ctx context.Context, id ports.Identity) ([]api.SourceHealth, error) {
	allowed, err := s.viewableSources(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(allowed) == 0 {
		return nil, ErrForbidden
	}
	now := s.Clock.Now()
	items := []api.SourceHealth{}
	err = s.DB.Consistent(ctx, id.Tenant, func(tx pgx.Tx) error {
		for _, source := range allowed {
			h := api.SourceHealth{SourceId: source}
			threshold := int(thresholdOf(source) / time.Second)
			h.ThresholdSeconds = &threshold
			var covered *time.Time
			err := tx.QueryRow(ctx, `select d.version,d.covered_at from active_release a
 join dataset_version d using(tenant_id,dataset,version) where d.source_id=$1 and a.dataset=$2`, source, datasetOf(source)).Scan(&h.ActiveVersion, &covered)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if covered != nil {
				t := covered.UTC()
				h.CoveredAt = &t
			}
			var lastState string
			var quarantined int
			err = tx.QueryRow(ctx, `select state,case when state='quarantined' then quarantined else 0 end from source_run
 where source_id=$1 order by started_at desc,run_id desc limit 1`, source).Scan(&lastState, &quarantined)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			h.QuarantinedRows = &quarantined
			err = tx.QueryRow(ctx, `select run_id,finished_at from source_run where source_id=$1 and state='published'
 order by finished_at desc,run_id desc limit 1`, source).Scan(&h.LastGoodRunId, &h.LastHeartbeatAt)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if h.LastHeartbeatAt != nil {
				t := h.LastHeartbeatAt.UTC()
				h.LastHeartbeatAt = &t
			}
			h.Status = SourceStatus(covered, thresholdOf(source), lastState, now)
			items = append(items, h)
		}
		return nil
	})
	return items, err
}

func (s *Service) GetRun(ctx context.Context, id ports.Identity, runID string, sourceID *string) (api.Run, error) {
	var out api.Run
	var raw struct {
		source, mode, state               string
		dryRun                            bool
		after, through                    *string
		received, duplicates, quarantined int64
		reasons                           []string
		inputs                            []projection.Part
		started                           time.Time
		finished, covered                 *time.Time
		version, parent                   *string
	}
	err := s.DB.Consistent(ctx, id.Tenant, func(tx pgx.Tx) error {
		// 舊客戶端未指定來源時只接受唯一的建置編號。
		err := tx.QueryRow(ctx, `select r.source_id,r.mode,r.state,r.dry_run,r.cursor_after,r.cursor_through,r.received,r.duplicates,
 r.quarantined,coalesce(array(select jsonb_array_elements_text(r.quarantine_reasons)),'{}'),r.landed_inputs,
 r.started_at,r.finished_at,r.covered_at,d.version,d.parent_version
 from source_run r left join dataset_version d using(tenant_id,source_id,run_id)
 where r.run_id=$1 and ($2::text is null or r.source_id=$2)
 and ($2 is not null or not exists (
   select 1 from source_run other where other.run_id=r.run_id and other.source_id<>r.source_id
 ))`, runID, sourceID).Scan(&raw.source, &raw.mode, &raw.state, &raw.dryRun, &raw.after, &raw.through,
			&raw.received, &raw.duplicates, &raw.quarantined, &raw.reasons, &raw.inputs, &raw.started, &raw.finished, &raw.covered, &raw.version, &raw.parent)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return out, err
	}
	ok, err := s.checkAll(ctx, id, []check{{"can_view_health", sourceRef(id.Tenant, raw.source)}})
	if err != nil {
		return out, err
	}
	if err = Resolve(true, ok[0]); err != nil {
		return out, err
	}
	inputs := make([]string, len(raw.inputs))
	for i, p := range raw.inputs {
		inputs[i] = "sha256:" + p.SHA
	}
	reasons := SafeQuarantineReasons(raw.state, raw.reasons)
	out = api.Run{
		RunId: runID, SourceId: raw.source, Mode: api.RunMode(raw.mode), DryRun: &raw.dryRun, State: api.RunState(raw.state),
		QuarantineReasons: &reasons, Inputs: &inputs, Version: raw.version, ParentVersion: raw.parent,
	}
	started := raw.started.UTC()
	out.StartedAt = &started
	if raw.finished != nil {
		t := raw.finished.UTC()
		out.FinishedAt = &t
	}
	if raw.covered != nil {
		t := raw.covered.UTC()
		out.CoveredAt = &t
	}
	out.Cursor = &struct {
		After   *string `json:"after"`
		Through *string `json:"through,omitempty"`
	}{After: raw.after, Through: raw.through}
	out.Counts = &struct {
		Duplicates  *int `json:"duplicates,omitempty"`
		Quarantined *int `json:"quarantined,omitempty"`
		Received    *int `json:"received,omitempty"`
	}{}
	d, q, r := int(raw.duplicates), int(raw.quarantined), int(raw.received)
	out.Counts.Duplicates, out.Counts.Quarantined, out.Counts.Received = &d, &q, &r
	return out, nil
}
