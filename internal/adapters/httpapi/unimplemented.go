package httpapi

import (
	"net/http"

	api "pltr/contracts"
)

// unimplemented 讓尚未實作的操作回 501 problem+json。它們屬於後續批次，這一批不做任何寫入。
type unimplemented struct{}

func notImplemented(w http.ResponseWriter, r *http.Request) {
	problem(w, r, http.StatusNotImplemented, "not_implemented", "此操作尚未實作", false)
}

func (unimplemented) ListActions(w http.ResponseWriter, r *http.Request, _ api.ListActionsParams) {
	notImplemented(w, r)
}
func (unimplemented) GetAction(w http.ResponseWriter, r *http.Request, _ api.Id) {
	notImplemented(w, r)
}
func (unimplemented) DecideAction(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.DecideActionParams) {
	notImplemented(w, r)
}
func (unimplemented) ReconcileAction(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.ReconcileActionParams) {
	notImplemented(w, r)
}
func (unimplemented) ListAlerts(w http.ResponseWriter, r *http.Request, _ api.ListAlertsParams) {
	notImplemented(w, r)
}
func (unimplemented) ClaimAlert(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.ClaimAlertParams) {
	notImplemented(w, r)
}
func (unimplemented) AddAlertNote(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.AddAlertNoteParams) {
	notImplemented(w, r)
}
func (unimplemented) SnoozeAlert(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.SnoozeAlertParams) {
	notImplemented(w, r)
}
func (unimplemented) TransferAlert(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.TransferAlertParams) {
	notImplemented(w, r)
}
func (unimplemented) UploadAttachment(w http.ResponseWriter, r *http.Request, _ api.UploadAttachmentParams) {
	notImplemented(w, r)
}
func (unimplemented) DownloadAttachment(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.DownloadAttachmentParams) {
	notImplemented(w, r)
}
func (unimplemented) ListConflicts(w http.ResponseWriter, r *http.Request, _ api.ListConflictsParams) {
	notImplemented(w, r)
}
func (unimplemented) ResolveConflict(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.ResolveConflictParams) {
	notImplemented(w, r)
}
func (unimplemented) CreateScenario(w http.ResponseWriter, r *http.Request) {
	notImplemented(w, r)
}
func (unimplemented) StartRun(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.StartRunParams) {
	notImplemented(w, r)
}
func (unimplemented) AssignWorkOrder(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.AssignWorkOrderParams) {
	notImplemented(w, r)
}
func (unimplemented) ProposeCompletion(w http.ResponseWriter, r *http.Request, _ api.Id, _ api.ProposeCompletionParams) {
	notImplemented(w, r)
}
