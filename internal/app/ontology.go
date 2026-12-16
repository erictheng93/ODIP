package app

import api "pltr/contracts"

// 本體定義（物件類型、連結類型、動作類型）集中在這一個檔案，對所有登入者相同。
// 物件類型的集合與 object_current.object_type 的檢查條件一致；屬性清單與 /objects 實際回傳的屬性一致。
// 動作的參數取自 contracts/openapi.yaml 對應操作的請求內容。

func prop(name, display string, t api.PropertyTypeType, sens ...api.PropertyTypeSensitivity) api.PropertyType {
	p := api.PropertyType{ApiName: name, DisplayName: display, Type: t}
	if len(sens) > 0 {
		p.Sensitivity = &sens[0]
	}
	return p
}

const (
	tString    = api.PropertyTypeTypeString
	tDecimal   = api.PropertyTypeTypeDecimal
	tInteger   = api.PropertyTypeTypeInteger
	tTimestamp = api.PropertyTypeTypeTimestamp
)

// 物件類型名稱。
const (
	typeWorkOrder    = "work_order"
	typeTechnician   = "technician"
	typeSite         = "site"
	typeBucket       = "stock_bucket"
	typeEvidence     = "evidence"
	typeInvoiceDraft = "invoice_draft"
)

// objectTypes 的順序即 /ontology 的回傳順序。Count 由 Service.Ontology 依呼叫者填入。
func objectTypes() []api.ObjectType {
	return []api.ObjectType{
		{ApiName: typeWorkOrder, DisplayName: "工單", PrimaryKey: "work_order_no", Description: "ERP 維修工單，唯一寫入目標的物件", Properties: []api.PropertyType{
			prop("work_order_no", "工單號", tString), prop("status", "狀態", tString), prop("due_at", "到期時間", tTimestamp),
			prop("site", "據點", tString), prop("tracker", "追蹤人", tString),
			prop("technician", "技師", tString, api.Pii), prop("demand_ea", "需求量（EA）", tDecimal),
			prop("amount", "金額", tDecimal, api.Amount)}},
		{ApiName: typeTechnician, DisplayName: "技師", PrimaryKey: "name", Description: "被指派到可見工單的現場技師；需對該工單有個資權限才看得到", Properties: []api.PropertyType{
			prop("name", "姓名", tString, api.Pii)}},
		{ApiName: typeSite, DisplayName: "據點", PrimaryKey: "name", Description: "呼叫者可看總覽的據點", Properties: []api.PropertyType{
			prop("name", "名稱", tString)}},
		{ApiName: typeBucket, DisplayName: "倉料批", PrimaryKey: "bucket_key", Description: "可見工單耗用的倉別、料號、批號的庫存桶", Properties: []api.PropertyType{
			prop("bucket_key", "倉料批", tString), prop("warehouse", "倉別", tString), prop("sku", "料號", tString),
			prop("lot", "批號", tString), prop("base_uom", "基本單位", tString), prop("on_hand", "帳面量", tDecimal),
			prop("reserved", "已預留量", tDecimal), prop("unknown_reason", "未知原因", tString)}},
		{ApiName: typeEvidence, DisplayName: "證據", PrimaryKey: "sha256", Description: "可見工單的附件證據（不含儲存位置）", Properties: []api.PropertyType{
			prop("sha256", "內容雜湊", tString), prop("bytes", "大小（位元組）", tInteger), prop("scan_status", "掃描狀態", tString),
			prop("uploaded_by", "上傳者", tString, api.Pii), prop("uploaded_at", "上傳時間", tTimestamp)}},
		{ApiName: typeInvoiceDraft, DisplayName: "發票草稿", PrimaryKey: "draft_no", Description: "尚無資料來源，目前沒有任何物件", Properties: []api.PropertyType{
			prop("draft_no", "草稿號", tString)}},
	}
}

func linkTypes() []api.LinkTypeDef {
	return []api.LinkTypeDef{
		{ApiName: "assigned_to", DisplayName: "指派給", From: typeWorkOrder, To: typeTechnician},
		{ApiName: "at_site", DisplayName: "位於據點", From: typeWorkOrder, To: typeSite},
		{ApiName: "consumes", DisplayName: "耗用", From: typeWorkOrder, To: typeBucket},
		{ApiName: "has_evidence", DisplayName: "附有證據", From: typeWorkOrder, To: typeEvidence},
		{ApiName: "has_draft", DisplayName: "附有發票草稿", From: typeWorkOrder, To: typeInvoiceDraft},
	}
}

func actionTypes() []api.ActionType {
	param := func(name, typ string, required bool, desc string) api.ActionParameter {
		return api.ActionParameter{ApiName: name, Type: typ, Required: required, Description: desc}
	}
	action := func(name, display, desc string, writesERP bool, params ...api.ActionParameter) api.ActionType {
		w := writesERP
		return api.ActionType{ApiName: name, DisplayName: display, Description: desc, ObjectType: typeWorkOrder,
			Status: api.Planned, WritesErp: &w, Parameters: params}
	}
	reason := param("reason", "string", true, "原因，至多 500 字")
	lines := param("lines", "array<ConsumptionLine>", true, "耗料明細：line_id、bucket、qty、uom")
	return []api.ActionType{
		action("assign", "指派追蹤人", "只改平台欄位，不寫 ERP", false,
			param("assignee", "string", true, "追蹤人"), reason),
		action("simulate", "試算", "不占料、不送 ERP，10 分鐘到期", false,
			param("work_order_id", "string", true, "工單識別"), lines,
			param("versions", "VersionSet", true, "試算所依據的版本集合")),
		action("complete", "提出完工", "提出提案，經覆核後才寫入 ERP；202 只代表受理", true,
			param("scenario_id", "string", true, "試算編號"), param("erp_version", "string", true, "ERP 版本"),
			param("technician", "string", true, "技師"), lines,
			param("evidence_ids", "array<string>", true, "證據編號，至少一筆"), reason),
		action("decide", "覆核", "核准者不得為提案者；proposal_hash 不符即拒絕", false,
			param("decision", "string", true, "approve 或 reject"), reason,
			param("proposal_hash", "string", true, "提案雜湊")),
		action("reconcile", "查單", "只查詢，不送過帳", false, reason),
	}
}
