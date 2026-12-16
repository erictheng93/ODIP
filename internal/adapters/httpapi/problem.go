// Package httpapi 是 /ops/v1 的 HTTP 轉接層：認證、錯誤格式、路由與 SSE。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	api "pltr/contracts"
	"pltr/internal/app"
)

type ctxKey int

const (
	traceKey ctxKey = iota
	identityKey
)

func traceID(ctx context.Context) string {
	id, _ := ctx.Value(traceKey).(string)
	return id
}

func newTraceID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// problem 寫出 application/problem+json。title 與 code 是固定字串，
// 絕不帶入底層錯誤、SQL、憑證或來源原文。
func problem(w http.ResponseWriter, r *http.Request, status int, code, title string, retryable bool) {
	body := api.Problem{
		Type: "urn:pltr:problem:" + code, Title: title, Status: status, Code: code,
		TraceId: traceID(r.Context()), Retryable: retryable,
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// fail 把應用層錯誤對應成 problem。未預期的錯誤只記錄在伺服器端日誌，回應一律是通用的 500。
func fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, app.ErrNotFound):
		problem(w, r, http.StatusNotFound, "not_found", "找不到資源", false)
	case errors.Is(err, app.ErrForbidden):
		problem(w, r, http.StatusForbidden, "forbidden", "沒有權限執行此操作", false)
	case errors.Is(err, app.ErrGone):
		problem(w, r, http.StatusGone, "snapshot_expired", "快照已到期，請重新載入總覽", false)
	case errors.Is(err, app.ErrInvalid):
		problem(w, r, http.StatusBadRequest, "invalid_request", "請求參數無效", false)
	case errors.Is(err, app.ErrUnavailable):
		problem(w, r, http.StatusServiceUnavailable, "authz_unavailable", "授權服務暫時無法使用，已拒絕請求", true)
	case errors.Is(err, context.Canceled):
		// 用戶端已離開，沒有人可以回應。
	case errors.Is(err, context.DeadlineExceeded):
		problem(w, r, http.StatusServiceUnavailable, "timeout", "請求逾時", true)
	default:
		slog.ErrorContext(r.Context(), "request failed", "trace_id", traceID(r.Context()), "err", err)
		problem(w, r, http.StatusInternalServerError, "internal", "伺服器發生錯誤", true)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
