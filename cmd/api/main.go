// 命令 api 啟動唯讀營運 API（/ops/v1）。設定全部來自環境變數，見 README。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"pltr/internal/adapters/devauth"
	"pltr/internal/adapters/httpapi"
	"pltr/internal/adapters/openfga"
	"pltr/internal/app"
	"pltr/internal/db"
	"pltr/internal/domain"
	"pltr/internal/ports"
)

type systemClock struct{ loc *time.Location }

func (c systemClock) Now() time.Time { return time.Now().In(c.loc) }

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv); err != nil {
		slog.Error("api stopped", "err", err)
		os.Exit(1)
	}
}

func duration(getenv func(string) string, key string, fallback time.Duration) (time.Duration, error) {
	raw := getenv(key)
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", key)
	}
	return d, nil
}

// authenticator 選擇認證方式。目前只有本機開發用的靜態 token；沒有設定就拒絕啟動，
// 不存在「預設放行」。真正的 OIDC 待資安簽核後再接上同一個介面。
func authenticator(getenv func(string) string, addr string) (ports.Authenticator, error) {
	path := getenv("OPS_DEV_TOKENS")
	if path == "" {
		return nil, errors.New("no authenticator configured: set OPS_DEV_TOKENS to a dev token file (local development only)")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid OPS_ADDR: %w", err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("dev token authentication may only listen on a loopback address")
	}
	auth, err := devauth.Load(path)
	if err != nil {
		return nil, err
	}
	slog.Warn("DEV AUTHENTICATION IS ENABLED: requests are authenticated by static bearer tokens from " + path +
		". This is for local development only and must never be used in production.")
	return auth, nil
}

func run(ctx context.Context, getenv func(string) string) error {
	addr := getenv("OPS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:28100"
	}
	auth, err := authenticator(getenv, addr)
	if err != nil {
		return err
	}
	dsn := getenv("OPS_DB_URL")
	if dsn == "" {
		return errors.New("OPS_DB_URL is required (use the ops_api role, never the owner)")
	}
	loc, err := time.LoadLocation(firstNonEmpty(getenv("OPS_TZ"), "Asia/Taipei"))
	if err != nil {
		return fmt.Errorf("OPS_TZ: %w", err)
	}
	var clock domain.Clock = systemClock{loc}
	if raw := getenv("OPS_NOW"); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return errors.New("OPS_NOW must be an RFC 3339 time")
		}
		clock = fixedClock{t}
		slog.Warn("FIXED CLOCK: all time-based metrics are computed at " + raw)
	}
	cfg := httpapi.Config{}
	if cfg.Heartbeat, err = duration(getenv, "OPS_SSE_HEARTBEAT", 15*time.Second); err != nil {
		return err
	}
	if cfg.Poll, err = duration(getenv, "OPS_SSE_POLL", time.Second); err != nil {
		return err
	}
	ttl, err := duration(getenv, "OPS_SNAPSHOT_TTL", 30*time.Minute)
	if err != nil {
		return err
	}
	retention, err := duration(getenv, "OPS_EVENT_RETENTION", 24*time.Hour)
	if err != nil {
		return err
	}

	fga, err := openfga.FromStoreFile(firstNonEmpty(getenv("OPS_FGA_URL"), "http://127.0.0.1:28080"),
		firstNonEmpty(getenv("OPS_FGA_STORE_FILE"), ".local/store.json"))
	if err != nil {
		return err
	}
	store, err := db.Open(ctx, dsn, 10)
	if err != nil {
		return err
	}
	defer store.Close()

	svc := &app.Service{DB: store, Authz: fga, Clock: clock, SnapshotTTL: ttl, EventRetention: retention}
	// 串流連線在關機時要能結束，所以請求的 context 衍生自 ctx。
	srv := &http.Server{
		Addr: addr, Handler: httpapi.NewHandler(svc, auth, cfg),
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("api listening", "addr", addr)
	select {
	case err = <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
