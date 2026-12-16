package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "pltr/contracts"
	"pltr/internal/ports"
)

// Explorer 的唯讀物件圖。
//
// 可見性只有一條規則：非工單物件，只有與呼叫者看得到的工單相連才看得到。
// 「看得到的工單」與 /work-orders 完全同一套（orderScope）；技師與證據上傳者另需該工單的個資權限，
// 金額欄位需要金額權限。OpenFGA 失聯時整個請求失敗，不退回放行。
//
// ponytail: 目前 object_current 只有工單、object_link 是空的（管線尚未投影其他類型），
// 所以其他類型在讀取時由可見工單推導，每次請求載入呼叫者可見的全部工單再於記憶體內分組與分頁，
// 授權也逐工單詢問。上限是單一呼叫者可見工單數在數千張內。升級路徑：由管線把這些類型投影進
// object_current／object_link，授權改為對物件本身的關係，清單改為資料庫分頁。
// 技師沒有自己的表：以 uuid v5（命名空間為租戶識別、名稱為 "technician:" + 姓名）產生穩定識別。

// needs 是這次請求要載入哪些授權與關聯資料，避免不需要時白問 OpenFGA。
type needs struct{ pii, amount, related bool }

func needsFor(typ string, detail bool) needs {
	switch typ {
	case typeWorkOrder:
		return needs{pii: true, amount: true, related: detail}
	case typeTechnician:
		return needs{pii: true}
	case typeBucket:
		return needs{related: true}
	case typeEvidence:
		return needs{pii: true, related: true}
	}
	return needs{}
}

type bucketRow struct {
	id, key string
	fields  map[string]api.FieldValue
	orders  []string
}

type evidenceRow struct {
	id, key, order string
	fields         map[string]api.FieldValue
}

type graph struct {
	tenant      uuid.UUID
	orders      []WorkOrder
	byID        map[string]WorkOrder
	sites       map[string]string // 據點識別 → 名稱
	covered     *time.Time
	stale       bool
	pii, amount map[string]bool
	buckets     []bucketRow
	evidence    []evidenceRow
}

type obj struct {
	typ, id, key string
	revision     *int
	fields       map[string]api.FieldValue
	links        []api.ObjectLink
}

func knownType(typ string) bool {
	for _, t := range objectTypes() {
		if t.ApiName == typ {
			return true
		}
	}
	return false
}

func fieldOf(value any, source string) api.FieldValue {
	return api.FieldValue{Status: api.FieldValueStatusTrusted, Value: &value, Source: &source}
}

// textOrUnknown 的 nil 是未知，不是空字串或 0。
func textOrUnknown(v *string, source string) api.FieldValue {
	if v == nil {
		return api.FieldValue{Status: api.FieldValueStatusUnknown}
	}
	return fieldOf(*v, source)
}

func techID(tenant uuid.UUID, name string) string {
	return uuid.NewSHA1(tenant, []byte("technician:"+name)).String()
}

func orderIDs(orders []WorkOrder) []string {
	ids := make([]string, len(orders))
	for i, w := range orders {
		ids[i] = w.ID
	}
	return ids
}

// explore 載入呼叫者的可見工單，以及依 n 載入授權與關聯資料。
// 回傳 ErrForbidden 表示呼叫者沒有任何可列的工單（與 /work-orders 的回應一致）。
func (s *Service) explore(ctx context.Context, id ports.Identity, site *string, n needs) (*graph, error) {
	allowed, err := s.listObjects(ctx, id, "can_view_dashboard", "site")
	if err != nil {
		return nil, err
	}
	candidates := validUUIDs(allowed)
	if site != nil {
		// 無權與不存在不可區分。
		if _, err := uuid.Parse(*site); err != nil || !allowed[*site] {
			return nil, ErrNotFound
		}
		candidates = []string{*site}
	}
	full, individually, err := s.orderScope(ctx, id, candidates)
	if err != nil {
		return nil, err
	}

	g := &graph{tenant: id.Tenant, byID: map[string]WorkOrder{}, pii: map[string]bool{}, amount: map[string]bool{}}
	err = s.DB.Read(ctx, id.Tenant, func(tx pgx.Tx) error {
		var err error
		if g.sites, err = siteNames(ctx, tx, candidates); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `select object_id::text,display_key,coalesce(site_id::text,''),status,pending_status,due_at,revision,
 base_version,frozen_reason,attrs,provenance,provenance->>'version'
 from object_current
 where object_type='work_order' and frozen_reason is distinct from 'tombstone'
  and site_id=any($1::uuid[])
  and (site_id=any($2::uuid[]) or object_id=any($3::uuid[]))
 order by display_key,object_id`, candidates, full, individually)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var w WorkOrder
			if err = rows.Scan(&w.ID, &w.DisplayKey, &w.Site, &w.Status, &w.Pending, &w.DueAt, &w.Revision, &w.BaseVersion, &w.Frozen, &w.Attrs, &w.Prov, &w.ProvVersion); err != nil {
				return err
			}
			g.orders = append(g.orders, w)
			g.byID[w.ID] = w
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		_, g.covered, err = erpCoverage(ctx, tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	g.stale = ERPStale(g.covered, s.Clock.Now()) && g.covered != nil

	// 交易已關閉，才逐工單詢問個資與金額權限。
	var checks []check
	for _, w := range g.orders {
		if n.pii {
			checks = append(checks, check{"can_view_pii", orderRef(w.ID)})
		}
		if n.amount {
			checks = append(checks, check{"can_view_amount", orderRef(w.ID)})
		}
	}
	granted, err := s.checkAll(ctx, id, checks)
	if err != nil {
		return nil, err
	}
	for _, w := range g.orders {
		if n.pii {
			g.pii[w.ID], granted = granted[0], granted[1:]
		}
		if n.amount {
			g.amount[w.ID], granted = granted[0], granted[1:]
		}
	}
	if n.related && len(g.orders) > 0 {
		err = s.DB.Read(ctx, id.Tenant, func(tx pgx.Tx) error { return g.loadRelated(ctx, tx) })
	}
	return g, err
}

// loadRelated 讀出可見工單耗用的倉料批與附件。附件的 storage_key 不讀、不外送。
func (g *graph) loadRelated(ctx context.Context, tx pgx.Tx) error {
	ids := orderIDs(g.orders)
	// 工單耗用的倉料批：倉別等於工單據點名稱，料號與批號相同（與 projection/snapshot.go 的可用量連接一致）。
	rows, err := tx.Query(ctx, `select b.bucket_id::text,b.warehouse,b.sku,b.lot,b.base_uom,trim_scale(b.on_hand)::text,b.unknown_reason,
 trim_scale(coalesce((select sum(r.base_qty) from reservation r where r.tenant_id=b.tenant_id and r.bucket_id=b.bucket_id and r.state='active'),0))::text,
 array_agg(o.object_id::text order by o.object_id)
 from stock_bucket b join object_current o on o.tenant_id=b.tenant_id and o.object_type='work_order'
  and o.object_id=any($1::uuid[]) and o.attrs->>'site'=b.warehouse and o.attrs->>'sku'=b.sku and o.attrs->>'lot'=b.lot
 group by b.tenant_id,b.bucket_id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b bucketRow
		var warehouse, sku, lot, uom string
		var onHand, reason *string
		var reserved string
		if err = rows.Scan(&b.id, &warehouse, &sku, &lot, &uom, &onHand, &reason, &reserved, &b.orders); err != nil {
			return err
		}
		b.key = strings.Join(nonEmpty(warehouse, sku, lot), "-")
		// 帳面量為 null，或快照無法證明包含哪些異動時，都是未知（與可用量的算法一致）。
		if reason != nil {
			onHand = nil
		}
		b.fields = map[string]api.FieldValue{
			"bucket_key": fieldOf(b.key, "platform"), "warehouse": fieldOf(warehouse, "erp"), "sku": fieldOf(sku, "erp"),
			"lot": fieldOf(lot, "erp"), "base_uom": fieldOf(uom, "erp"), "on_hand": textOrUnknown(onHand, "erp"),
			"reserved": fieldOf(reserved, "platform"),
		}
		if reason != nil {
			b.fields["unknown_reason"] = fieldOf(*reason, "erp")
		}
		g.buckets = append(g.buckets, b)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()

	// 每個附件編號取最新版本。
	rows, err = tx.Query(ctx, `select distinct on (attachment_id) attachment_id::text,work_order_id::text,sha256,bytes,scan_status,uploaded_by,uploaded_at
 from attachment where work_order_id=any($1::uuid[]) order by attachment_id,version desc`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e evidenceRow
		var sha, scan, by string
		var size int64
		var at time.Time
		if err = rows.Scan(&e.id, &e.order, &sha, &size, &scan, &by, &at); err != nil {
			return err
		}
		e.key = sha
		e.fields = map[string]api.FieldValue{
			"sha256": fieldOf(sha, "platform"), "bytes": fieldOf(size, "platform"), "scan_status": fieldOf(scan, "platform"),
			"uploaded_by": fieldOf(by, "platform"), "uploaded_at": fieldOf(at.UTC().Format(time.RFC3339Nano), "platform"),
		}
		g.evidence = append(g.evidence, e)
	}
	return rows.Err()
}

func nonEmpty(v ...string) []string {
	out := v[:0:0]
	for _, s := range v {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func ref(typ, id, key string) api.ObjectRef { return api.ObjectRef{Type: typ, Id: id, DisplayKey: key} }

func (g *graph) ordRef(id string) api.ObjectRef {
	return ref(typeWorkOrder, id, g.byID[id].DisplayKey)
}

// objects 回傳某類型呼叫者看得到的全部物件（含一跳連結），依 display_key、id 排序。
func (g *graph) objects(typ string) []obj {
	var out []obj
	switch typ {
	case typeWorkOrder:
		consumed := map[string]bucketRow{}
		for _, b := range g.buckets {
			for _, o := range b.orders {
				consumed[o] = b
			}
		}
		for _, w := range g.orders {
			grants := Grants{PII: g.pii[w.ID], Amount: g.amount[w.ID]}
			fields := ApplyFieldPolicy(BuildFields(w, g.covered, g.stale), grants)
			fields["work_order_no"] = fieldOf(w.DisplayKey, "platform")
			rev := int(w.Revision)
			o := obj{typ: typ, id: w.ID, key: w.DisplayKey, revision: &rev, fields: fields}
			if name, ok := g.sites[w.Site]; ok {
				o.links = append(o.links, api.ObjectLink{LinkType: "at_site", Direction: api.Out, Object: ref(typeSite, w.Site, name)})
			}
			if name, ok := str(w.Attrs, "technician"); ok && grants.PII {
				o.links = append(o.links, api.ObjectLink{LinkType: "assigned_to", Direction: api.Out, Object: ref(typeTechnician, techID(g.tenant, name), name)})
			}
			if b, ok := consumed[w.ID]; ok {
				o.links = append(o.links, api.ObjectLink{LinkType: "consumes", Direction: api.Out, Object: ref(typeBucket, b.id, b.key)})
			}
			for _, e := range g.evidence {
				if e.order == w.ID {
					o.links = append(o.links, api.ObjectLink{LinkType: "has_evidence", Direction: api.Out, Object: ref(typeEvidence, e.id, e.key)})
				}
			}
			out = append(out, o)
		}
	case typeTechnician:
		byName := map[string]*obj{}
		for _, w := range g.orders {
			name, ok := str(w.Attrs, "technician")
			if !ok || !g.pii[w.ID] {
				continue
			}
			o := byName[name]
			if o == nil {
				o = &obj{typ: typ, id: techID(g.tenant, name), key: name, fields: map[string]api.FieldValue{"name": fieldOf(name, "erp")}}
				byName[name] = o
			}
			o.links = append(o.links, api.ObjectLink{LinkType: "assigned_to", Direction: api.In, Object: g.ordRef(w.ID)})
		}
		for _, o := range byName {
			out = append(out, *o)
		}
	case typeSite:
		for id, name := range g.sites {
			o := obj{typ: typ, id: id, key: name, fields: map[string]api.FieldValue{"name": fieldOf(name, "erp")}}
			for _, w := range g.orders {
				if w.Site == id {
					o.links = append(o.links, api.ObjectLink{LinkType: "at_site", Direction: api.In, Object: g.ordRef(w.ID)})
				}
			}
			out = append(out, o)
		}
	case typeBucket:
		for _, b := range g.buckets {
			o := obj{typ: typ, id: b.id, key: b.key, fields: b.fields}
			for _, w := range b.orders {
				o.links = append(o.links, api.ObjectLink{LinkType: "consumes", Direction: api.In, Object: g.ordRef(w)})
			}
			out = append(out, o)
		}
	case typeEvidence:
		for _, e := range g.evidence {
			fields := ApplyFieldPolicy(e.fields, Grants{PII: g.pii[e.order]})
			out = append(out, obj{typ: typ, id: e.id, key: e.key, fields: fields,
				links: []api.ObjectLink{{LinkType: "has_evidence", Direction: api.In, Object: g.ordRef(e.order)}}})
		}
	}
	// 連結順序固定，回應才可重現。
	sort.Slice(out, func(i, j int) bool {
		if out[i].key != out[j].key {
			return out[i].key < out[j].key
		}
		return out[i].id < out[j].id
	})
	for i := range out {
		l := out[i].links
		sort.SliceStable(l, func(a, b int) bool {
			if l[a].LinkType != l[b].LinkType {
				return l[a].LinkType < l[b].LinkType
			}
			return l[a].Object.DisplayKey < l[b].Object.DisplayKey
		})
		if out[i].links == nil {
			out[i].links = []api.ObjectLink{}
		}
	}
	return out
}

func (o obj) summary() api.ObjectSummary {
	props := make(map[string]*string, len(o.fields))
	var masked []string
	for name, f := range o.fields {
		switch {
		case f.Status == api.FieldValueStatusMasked:
			masked = append(masked, name)
			props[name] = nil
		case f.Value == nil:
			props[name] = nil
		default:
			v := fmt.Sprint(*f.Value)
			props[name] = &v
		}
	}
	s := api.ObjectSummary{Type: o.typ, Id: o.id, DisplayKey: o.key, Revision: o.revision, Properties: props}
	if len(masked) > 0 {
		sort.Strings(masked)
		s.Masked = &masked
	}
	return s
}

// ---- /ontology ----

// Ontology 的定義對所有人相同，count 是呼叫者看得到的物件數。呼叫者沒有任何可列的工單時 count 為 null
// （與其他清單一致地「不可列」，而不是以 0 代替）。
func (s *Service) Ontology(ctx context.Context, id ports.Identity) (api.Ontology, error) {
	out := api.Ontology{ObjectTypes: objectTypes(), LinkTypes: linkTypes(), ActionTypes: actionTypes()}
	g, err := s.explore(ctx, id, nil, needs{pii: true, related: true})
	if errors.Is(err, ErrForbidden) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	for i := range out.ObjectTypes {
		n := len(g.objects(out.ObjectTypes[i].ApiName))
		out.ObjectTypes[i].Count = &n
	}
	return out, nil
}

// ---- /objects ----

func (s *Service) ListObjects(ctx context.Context, id ports.Identity, typ string, site, cursor *string, limit *int) ([]api.ObjectSummary, *string, error) {
	if !knownType(typ) {
		return nil, nil, ErrNotFound
	}
	offset := 0
	if cursor != nil {
		var err error
		if offset, err = DecodeOffset(*cursor); err != nil {
			return nil, nil, err
		}
	}
	n := 50
	if limit != nil {
		n = *limit
	}
	if n < 1 || n > 100 {
		return nil, nil, ErrInvalid
	}
	g, err := s.explore(ctx, id, site, needsFor(typ, false))
	if err != nil {
		return nil, nil, err
	}
	all := g.objects(typ)
	if offset > len(all) {
		offset = len(all)
	}
	page := all[offset:]
	var next *string
	if len(page) > n {
		page = page[:n]
		v := EncodeOffset(offset + n)
		next = &v
	}
	items := make([]api.ObjectSummary, len(page))
	for i, o := range page {
		items[i] = o.summary()
	}
	return items, next, nil
}

// GetObject 不存在與無權都回 ErrNotFound，包含呼叫者完全沒有清單權的情況。
func (s *Service) GetObject(ctx context.Context, id ports.Identity, typ, rawID string) (api.ObjectDetail, error) {
	var out api.ObjectDetail
	object, err := uuid.Parse(rawID)
	if err != nil || !knownType(typ) {
		return out, ErrNotFound
	}
	g, err := s.explore(ctx, id, nil, needsFor(typ, true))
	if errors.Is(err, ErrForbidden) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	for _, o := range g.objects(typ) {
		if o.id == object.String() {
			return api.ObjectDetail{Type: o.typ, Id: o.id, DisplayKey: o.key, Revision: o.revision, Properties: o.fields, Links: o.links}, nil
		}
	}
	return out, ErrNotFound
}
