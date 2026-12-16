package httpapi_test

import (
	"net/url"
	"strings"
	"testing"

	api "pltr/contracts"
)

// 固定測資（tests/fixtures/reset.sql）中非工單物件的識別：md5 衍生，與測資檔一致。
const (
	bucketA   = "26246a69-bc2c-383f-03f4-6bda319b201a" // md5('A-P1-B01')
	evidenceA = "b1522194-d726-a396-729c-3148c2b3a0bd" // md5('D8')
)

var explorerTypes = []string{"work_order", "technician", "site", "stock_bucket", "evidence", "invoice_draft"}

// listAll 走完所有分頁。
func (e *env) listAll(t *testing.T, token, query string) ([]api.ObjectSummary, response) {
	t.Helper()
	var all []api.ObjectSummary
	cursor := ""
	for {
		path := "/objects?" + query + "&limit=1"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		r := e.get(t, token, path)
		if r.Status != 200 {
			return nil, r
		}
		var page struct {
			Items      []api.ObjectSummary `json:"items"`
			NextCursor *string             `json:"next_cursor"`
		}
		r.json(t, &page)
		all = append(all, page.Items...)
		if page.NextCursor == nil {
			return all, r
		}
		cursor = *page.NextCursor
	}
}

func keysOf(items []api.ObjectSummary) []string {
	out := []string{}
	for _, i := range items {
		out = append(out, i.DisplayKey)
	}
	return out
}

func detailOf(t *testing.T, e *env, token, typ, id string) api.ObjectDetail {
	t.Helper()
	r := e.get(t, token, "/objects/"+typ+"/"+id)
	if r.Status != 200 {
		t.Fatalf("%s %s/%s: %d %s", token, typ, id, r.Status, r.Body)
	}
	var d api.ObjectDetail
	r.json(t, &d)
	return d
}

func hasLink(d api.ObjectDetail, linkType string, dir api.ObjectLinkDirection, typ, id string) bool {
	for _, l := range d.Links {
		if l.LinkType == linkType && l.Direction == dir && l.Object.Type == typ && l.Object.Id == id {
			return true
		}
	}
	return false
}

func TestExplorerM1SeesTheOrderAndEverythingLinkedToIt(t *testing.T) {
	e := fixtureEnv(t)
	m1 := tok("M1")

	wo := detailOf(t, e, m1, "work_order", orderA)
	if wo.DisplayKey != "W-1001" || wo.Revision == nil || *wo.Revision != 17 {
		t.Fatalf("%+v", wo)
	}
	if v := wo.Properties["technician"]; v.Status != api.FieldValueStatusTrusted || v.Value == nil || *v.Value != "T7" {
		t.Fatalf("supervisor sees technician: %+v", v)
	}
	if wo.Properties["amount"].Status != api.FieldValueStatusUnknown || wo.Properties["amount"].Value != nil {
		t.Fatalf("amount is unknown, not 0: %+v", wo.Properties["amount"])
	}

	techs, _ := e.listAll(t, m1, "type=technician")
	if len(techs) != 1 || techs[0].DisplayKey != "T7" {
		t.Fatalf("technicians: %v", keysOf(techs))
	}
	tech := detailOf(t, e, m1, "technician", techs[0].Id)
	if !hasLink(tech, "assigned_to", api.In, "work_order", orderA) {
		t.Fatalf("technician links: %+v", tech.Links)
	}
	again, _ := e.listAll(t, m1, "type=technician")
	if again[0].Id != techs[0].Id {
		t.Fatal("technician id must be stable across requests")
	}

	buckets, _ := e.listAll(t, m1, "type=stock_bucket")
	if len(buckets) != 1 || buckets[0].Id != bucketA || buckets[0].DisplayKey != "A-P1-B01" {
		t.Fatalf("buckets: %+v", buckets)
	}
	p := buckets[0].Properties
	if p["on_hand"] == nil || *p["on_hand"] != "10" || p["reserved"] == nil || *p["reserved"] != "3" {
		t.Fatalf("quantities are decimal strings: %v %v", p["on_hand"], p["reserved"])
	}
	bucket := detailOf(t, e, m1, "stock_bucket", bucketA)
	if !hasLink(bucket, "consumes", api.In, "work_order", orderA) {
		t.Fatalf("bucket links: %+v", bucket.Links)
	}

	evidence, _ := e.listAll(t, m1, "type=evidence")
	if len(evidence) != 1 || evidence[0].Id != evidenceA || *evidence[0].Properties["uploaded_by"] != "T7" {
		t.Fatalf("evidence: %+v", evidence)
	}
	ev := detailOf(t, e, m1, "evidence", evidenceA)
	if !hasLink(ev, "has_evidence", api.In, "work_order", orderA) {
		t.Fatalf("evidence links: %+v", ev.Links)
	}

	sites, _ := e.listAll(t, m1, "type=site")
	if len(sites) != 1 || sites[0].Id != siteA || sites[0].DisplayKey != "A" {
		t.Fatalf("sites: %+v", sites)
	}

	// 工單往外的一跳連結涵蓋全部相連物件。
	for _, want := range []struct{ link, typ, id string }{
		{"at_site", "site", siteA}, {"assigned_to", "technician", techs[0].Id},
		{"consumes", "stock_bucket", bucketA}, {"has_evidence", "evidence", evidenceA},
	} {
		if !hasLink(wo, want.link, api.Out, want.typ, want.id) {
			t.Errorf("work order lacks %s -> %s: %+v", want.link, want.typ, wo.Links)
		}
	}

	if items, _ := e.listAll(t, m1, "type=invoice_draft"); len(items) != 0 {
		t.Fatalf("no invoice draft source: %v", items)
	}
	for _, name := range []string{"/objects?type=stock_bucket", "/ontology", "/objects/evidence/" + evidenceA} {
		t.Logf("M1 GET %s => %s", name, e.get(t, m1, name).Body)
	}
}

func TestExplorerTechnicianSeesOnlyWhatDerivesFromTheAssignedOrder(t *testing.T) {
	e := fixtureEnv(t)
	t7 := tok("T7")
	for typ, want := range map[string]int{"work_order": 1, "technician": 1, "site": 1, "stock_bucket": 1, "evidence": 1, "invoice_draft": 0} {
		items, r := e.listAll(t, t7, "type="+typ)
		if r.Status != 200 || len(items) != want {
			t.Errorf("T7 %s: want %d got %d (%d %s)", typ, want, len(items), r.Status, r.Body)
		}
	}
	// 沒有金額權：工單的金額被遮罩。
	items, _ := e.listAll(t, t7, "type=work_order")
	if items[0].Masked == nil || strings.Join(*items[0].Masked, ",") != "amount" {
		t.Fatalf("technician masks amount only: %+v", items[0].Masked)
	}
	for _, id := range []string{siteB, orderB} {
		for _, typ := range []string{"site", "work_order"} {
			problemOf(t, e.get(t, t7, "/objects/"+typ+"/"+id), 404, "not_found")
		}
	}
}

func TestExplorerAuditorGetsTechnicianMaskedAndHidden(t *testing.T) {
	e := fixtureEnv(t)
	au := tok("auditor")
	orders, r := e.listAll(t, au, "type=work_order")
	if len(orders) != 2 {
		t.Fatalf("auditor spans demo A and B: %v %s", keysOf(orders), r.Body)
	}
	for _, o := range orders {
		if o.Properties["technician"] != nil || o.Masked == nil || strings.Join(*o.Masked, ",") != "amount,technician" {
			t.Fatalf("masked: %+v", o)
		}
	}
	if techs, _ := e.listAll(t, au, "type=technician"); len(techs) != 0 {
		t.Fatalf("technician objects need the PII grant: %v", keysOf(techs))
	}
	// 技師識別由 M1 取得；稽核拿它換不到任何東西，與不存在同一個答案。
	var list struct {
		Items []api.ObjectSummary `json:"items"`
	}
	e.get(t, tok("M1"), "/objects?type=technician").json(t, &list)
	problemOf(t, e.get(t, au, "/objects/technician/"+list.Items[0].Id), 404, "not_found")

	// 證據仍可見，但上傳者（技師身分）被遮罩。
	r = e.get(t, au, "/objects/evidence/"+evidenceA)
	var d api.ObjectDetail
	r.json(t, &d)
	if d.Properties["uploaded_by"].Status != api.FieldValueStatusMasked || strings.Contains(string(r.Body), "T7") {
		t.Fatalf("uploaded_by must be masked: %s", r.Body)
	}
	for _, typ := range explorerTypes {
		items, r := e.listAll(t, au, "type="+typ)
		if strings.Contains(string(r.Body), "T7") {
			t.Fatalf("%s leaks technician: %s", typ, r.Body)
		}
		for _, i := range items {
			if strings.Contains(strings.Join(keysOf([]api.ObjectSummary{i}), ""), "T7") {
				t.Fatalf("%s leaks technician in display_key", typ)
			}
		}
	}
	// site 篩選。
	if items, _ := e.listAll(t, au, "type=work_order&site="+siteB); len(items) != 1 || items[0].Id != orderB {
		t.Fatalf("site filter: %v", items)
	}
}

func TestExplorerWallboardGetsNothingItCouldNotGetBefore(t *testing.T) {
	e := fixtureEnv(t)
	wall := tok("wall")
	for _, typ := range explorerTypes {
		problemOf(t, e.get(t, wall, "/objects?type="+typ), 403, "forbidden")
	}
	problemOf(t, e.get(t, wall, "/objects/work_order/"+orderA), 404, "not_found")
	problemOf(t, e.get(t, wall, "/objects/stock_bucket/"+bucketA), 404, "not_found")
	r := e.get(t, wall, "/ontology")
	var o api.Ontology
	r.json(t, &o)
	for _, ot := range o.ObjectTypes {
		if ot.Count != nil {
			t.Errorf("wallboard has no list permission, count must be null not %d: %s", *ot.Count, ot.ApiName)
		}
	}
}

func TestExplorerOtherTenantAndOtherSiteCannotSee(t *testing.T) {
	e := fixtureEnv(t)
	missing := problemOf(t, e.get(t, tok("M1"), "/objects/evidence/"+nonexistent), 404, "not_found")
	var list struct {
		Items []api.ObjectSummary `json:"items"`
	}
	e.get(t, tok("M1"), "/objects?type=technician").json(t, &list)
	techID := list.Items[0].Id

	targets := []struct{ typ, id string }{
		{"stock_bucket", bucketA}, {"evidence", evidenceA}, {"technician", techID}, {"site", siteA}, {"work_order", orderA},
	}
	for _, user := range []string{"MB", "other-M1"} {
		for _, typ := range []string{"stock_bucket", "evidence", "technician"} {
			if items, r := e.listAll(t, tok(user), "type="+typ); r.Status != 200 || len(items) != 0 {
				t.Errorf("%s sees %s of another site or tenant: %v", user, typ, keysOf(items))
			}
		}
		for _, c := range targets {
			r := e.get(t, tok(user), "/objects/"+c.typ+"/"+c.id)
			p := problemOf(t, r, 404, "not_found")
			if p.Title != missing.Title || p.Type != missing.Type || strings.Contains(string(r.Body), "W-1001") {
				t.Errorf("%s %s/%s: %s", user, c.typ, c.id, r.Body)
			}
			assertClean(t, r)
		}
	}
	// 各自只看到自己的工單與據點。
	if items, _ := e.listAll(t, tok("MB"), "type=site"); len(items) != 1 || items[0].Id != siteB {
		t.Fatalf("MB sites: %v", items)
	}
	if items, _ := e.listAll(t, tok("other-M1"), "type=work_order"); len(items) != 1 || items[0].Id != otherOrderA {
		t.Fatalf("other-M1 orders: %v", items)
	}
	// 同名帳號在另一租戶：OpenFGA 的關係指向 demo 的據點，但 RLS 讓該租戶看不到任何列，所以是空清單。
	for _, typ := range explorerTypes {
		if items, r := e.listAll(t, "same-name-other-tenant", "type="+typ); r.Status != 200 || len(items) != 0 {
			t.Errorf("same-name account in another tenant sees %s: %d %s", typ, r.Status, r.Body)
		}
	}
	// 要求別人的據點與不存在的據點：同一個答案。
	for _, site := range []string{siteB, otherSiteA, nonexistent, "garbage"} {
		problemOf(t, e.get(t, tok("M1"), "/objects?type=work_order&site="+site), 404, "not_found")
	}
}

func TestExplorerRejectsUnknownTypesAndBadInput(t *testing.T) {
	e := fixtureEnv(t)
	for _, path := range []string{"/objects?type=nosuch", "/objects/nosuch/" + orderA, "/objects/work_order/not-a-uuid", "/objects/work_order/" + nonexistent} {
		r := e.get(t, tok("M1"), path)
		problemOf(t, r, 404, "not_found")
		assertClean(t, r)
	}
	for _, path := range []string{"/objects?type=site&cursor=x", "/objects?type=site&cursor=-1"} {
		problemOf(t, e.get(t, tok("M1"), path), 400, "invalid_request")
	}
	problemOf(t, e.get(t, tok("M1"), "/objects?type=site&limit=0"), 400, "invalid_request")
	problemOf(t, e.get(t, tok("M1"), "/objects"), 400, "invalid_request")
	for _, path := range []string{"/ontology", "/objects?type=site", "/objects/site/" + siteA} {
		problemOf(t, e.get(t, "", path), 401, "unauthenticated")
	}
}

func TestExplorerOntologyCountsEqualListLengths(t *testing.T) {
	e := fixtureEnv(t)
	for _, user := range []string{"M1", "M2", "MB", "auditor", "T7", "other-M1"} {
		var o api.Ontology
		e.get(t, tok(user), "/ontology").json(t, &o)
		if len(o.ObjectTypes) != 6 || len(o.LinkTypes) != 5 || len(o.ActionTypes) != 5 {
			t.Fatalf("%s: definition changed with the caller: %d %d %d", user, len(o.ObjectTypes), len(o.LinkTypes), len(o.ActionTypes))
		}
		for _, a := range o.ActionTypes {
			if a.Status != api.Planned {
				t.Errorf("%s is not implemented yet: %s", a.ApiName, a.Status)
			}
		}
		for _, ot := range o.ObjectTypes {
			items, _ := e.listAll(t, tok(user), "type="+ot.ApiName)
			if ot.Count == nil || *ot.Count != len(items) {
				t.Errorf("%s %s: count %v, list %d", user, ot.ApiName, ot.Count, len(items))
			}
		}
	}
}

// storage_key 與物件儲存位置不得出現在任何回應。
func TestExplorerNeverExposesStorageKey(t *testing.T) {
	e := fixtureEnv(t)
	for _, user := range []string{"M1", "M2", "MB", "auditor", "T7", "wall", "other-M1"} {
		paths := []string{"/ontology", "/objects/evidence/" + evidenceA}
		for _, typ := range explorerTypes {
			paths = append(paths, "/objects?type="+typ)
		}
		for _, path := range paths {
			body := strings.ToLower(string(e.get(t, tok(user), path).Body))
			if strings.Contains(body, "storage_key") || strings.Contains(body, "demo/a/d8") {
				t.Fatalf("%s %s exposes the storage location: %s", user, path, body)
			}
		}
	}
}

func TestExplorerFailsClosedWhenAuthorizationDown(t *testing.T) {
	e := fixtureEnv(t)
	e.gate.down.Store(true)
	for _, path := range []string{"/ontology", "/objects?type=stock_bucket", "/objects/stock_bucket/" + bucketA} {
		r := e.get(t, tok("M1"), path)
		problemOf(t, r, 503, "authz_unavailable")
		if strings.Contains(string(r.Body), "A-P1-B01") {
			t.Fatalf("%s leaked data while authorization was down: %s", path, r.Body)
		}
	}
	e.gate.down.Store(false)
	if r := e.get(t, tok("M1"), "/objects/stock_bucket/"+bucketA); r.Status != 200 {
		t.Fatalf("recovers after outage: %d", r.Status)
	}
}
