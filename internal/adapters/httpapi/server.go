package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	api "pltr/contracts"
	"pltr/internal/app"
	"pltr/internal/ports"
)

// Config 是 HTTP 層與 SSE 的可調參數。零值會換成預設。
type Config struct {
	Heartbeat      time.Duration // SSE 心跳間隔，預設 15 秒
	Poll           time.Duration // 讀取新事件的間隔，預設 1 秒
	WriteTimeout   time.Duration // 單次寫給用戶端的期限，超過即視為慢速訂閱者並斷線，預設 10 秒
	BatchSize      int           // 每次讀取的事件上限。這也是每條連線在記憶體內的緩衝上限，預設 100
	MaxLag         int64         // 落後水位超過此值就送 reset 並斷線，預設 5000
	RequestTimeout time.Duration // 一般請求的期限，預設 15 秒
}

func (c Config) withDefaults() Config {
	if c.Heartbeat <= 0 {
		c.Heartbeat = 15 * time.Second
	}
	if c.Poll <= 0 {
		c.Poll = time.Second
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 10 * time.Second
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 100
	}
	if c.MaxLag <= 0 {
		c.MaxLag = 5000
	}
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = 15 * time.Second
	}
	return c
}

type Server struct {
	unimplemented
	svc *app.Service
	cfg Config
}

const prefix = "/ops/v1"

// NewHandler 組出完整的 HTTP 處理鏈：追蹤編號、復原、認證，然後是由 OpenAPI 產生的路由。
func NewHandler(svc *app.Service, auth ports.Authenticator, cfg Config) http.Handler {
	s := &Server{svc: svc, cfg: cfg.withDefaults()}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		problem(w, r, http.StatusNotFound, "not_found", "找不到資源", false)
	})
	api.HandlerWithOptions(s, api.StdHTTPServerOptions{
		BaseURL: prefix, BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			// 寫入類操作在後續批次實作；在那之前不論參數是否齊全一律回 501，避免洩漏契約細節以外的行為。
			if r.Method != http.MethodGet {
				problem(w, r, http.StatusNotImplemented, "not_implemented", "此操作尚未實作", false)
				return
			}
			problem(w, r, http.StatusBadRequest, "invalid_request", "請求參數無效", false)
		},
	})
	root := chi.NewRouter()
	root.Use(tracing, recoverer)
	root.NotFound(func(w http.ResponseWriter, r *http.Request) {
		problem(w, r, http.StatusNotFound, "not_found", "找不到資源", false)
	})
	root.Group(func(r chi.Router) {
		r.Use(authenticate(auth), deadline(s.cfg.RequestTimeout))
		r.Handle(prefix+"/*", mux)
	})
	return root
}

func tracing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newTraceID()
		w.Header().Set("X-Trace-Id", id)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), traceKey, id)))
	})
}

func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				slog.ErrorContext(r.Context(), "panic", "trace_id", traceID(r.Context()), "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
				problem(w, r, http.StatusInternalServerError, "internal", "伺服器發生錯誤", true)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func authenticate(auth ports.Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, err := auth.Authenticate(r)
			if err != nil {
				w.Header().Set("WWW-Authenticate", "Bearer")
				problem(w, r, http.StatusUnauthorized, "unauthenticated", "未登入或憑證無效", false)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey, id)))
		})
	}
}

// deadline 給一般請求期限。事件串流是長連線，不套用。
func deadline(d time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/events") {
				next.ServeHTTP(w, r)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func identity(r *http.Request) ports.Identity {
	id, _ := r.Context().Value(identityKey).(ports.Identity)
	return id
}

func (s *Server) GetMe(w http.ResponseWriter, r *http.Request) {
	me, err := s.svc.Me(r.Context(), identity(r))
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, me)
}

func (s *Server) GetDashboard(w http.ResponseWriter, r *http.Request, p api.GetDashboardParams) {
	d, err := s.svc.Dashboard(r.Context(), identity(r), p.Site, p.AsOf)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) ListWorkOrders(w http.ResponseWriter, r *http.Request, p api.ListWorkOrdersParams) {
	items, next, err := s.svc.ListWorkOrders(r.Context(), identity(r), p.SnapshotId, p.Filter, p.Cursor, p.Limit)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items      []api.WorkOrderSummary `json:"items"`
		NextCursor *string                `json:"next_cursor"`
	}{items, next})
}

func (s *Server) GetWorkOrder(w http.ResponseWriter, r *http.Request, id api.Id, p api.GetWorkOrderParams) {
	var include []api.GetWorkOrderParamsInclude
	if p.Include != nil {
		include = *p.Include
	}
	d, err := s.svc.GetWorkOrder(r.Context(), identity(r), id, include)
	if err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("ETag", `"`+strconv.Itoa(d.Revision)+`"`)
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) ListSources(w http.ResponseWriter, r *http.Request) {
	items, err := s.svc.Sources(r.Context(), identity(r))
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items []api.SourceHealth `json:"items"`
	}{items})
}

func (s *Server) GetRun(w http.ResponseWriter, r *http.Request, id api.Id, p api.GetRunParams) {
	run, err := s.svc.GetRun(r.Context(), identity(r), id, p.SourceId)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) GetOntology(w http.ResponseWriter, r *http.Request) {
	o, err := s.svc.Ontology(r.Context(), identity(r))
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (s *Server) ListObjects(w http.ResponseWriter, r *http.Request, p api.ListObjectsParams) {
	items, next, err := s.svc.ListObjects(r.Context(), identity(r), p.Type, p.Site, p.Cursor, p.Limit)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items      []api.ObjectSummary `json:"items"`
		NextCursor *string             `json:"next_cursor"`
	}{items, next})
}

func (s *Server) GetObject(w http.ResponseWriter, r *http.Request, pType string, id api.Id) {
	d, err := s.svc.GetObject(r.Context(), identity(r), pType, id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}
