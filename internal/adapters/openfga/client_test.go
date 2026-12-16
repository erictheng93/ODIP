package openfga

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"pltr/internal/ports"
)

func TestCheckFailsClosed(t *testing.T) {
	var calls atomic.Int64
	var status atomic.Int64
	status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Consistency string `json:"consistency"`
			Model       string `json:"authorization_model_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/stores/S/check" || body.Consistency != "HIGHER_CONSISTENCY" || body.Model != "M" {
			t.Errorf("unexpected request %s %+v", r.URL.Path, body)
		}
		if s := int(status.Load()); s != 200 {
			http.Error(w, "internal secret detail", s)
			return
		}
		_, _ = w.Write([]byte(`{"allowed":true}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "S", "M")
	for i := 0; i < 2; i++ {
		ok, err := c.Check(context.Background(), "user:a", "can_view", "work_order:1")
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("allow decisions must not be cached: %d calls", calls.Load())
	}
	for _, s := range []int64{400, 500, 503} {
		status.Store(s)
		ok, err := c.Check(context.Background(), "user:a", "can_view", "work_order:1")
		if ok || !errors.Is(err, ports.ErrAuthzUnavailable) {
			t.Fatalf("status %d: allowed=%t err=%v", s, ok, err)
		}
		if err.Error() != ports.ErrAuthzUnavailable.Error()+": status "+itoa(int(s)) {
			t.Fatalf("error text must not carry the response body: %v", err)
		}
	}
	srv.Close()
	if ok, err := c.Check(context.Background(), "user:a", "can_view", "work_order:1"); ok || !errors.Is(err, ports.ErrAuthzUnavailable) {
		t.Fatalf("unreachable server must deny: %t %v", ok, err)
	}
	if _, err := c.ListObjects(context.Background(), "user:a", "can_view", "work_order"); !errors.Is(err, ports.ErrAuthzUnavailable) {
		t.Fatalf("list objects must fail closed: %v", err)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestListObjectsStripsTypePrefix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"objects":["site:aaa","site:bbb"]}`))
	}))
	defer srv.Close()
	ids, err := New(srv.URL, "S", "M").ListObjects(context.Background(), "user:a", "can_view_dashboard", "site")
	if err != nil || len(ids) != 2 || ids[0] != "aaa" || ids[1] != "bbb" {
		t.Fatal(ids, err)
	}
}
