package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(k string) string { return values[k] }
}

// 沒有設定認證器時必須拒絕啟動，而且在碰資料庫之前就拒絕。
func TestRefusesToStartWithoutAuthenticator(t *testing.T) {
	err := run(context.Background(), env(map[string]string{"OPS_DB_URL": "postgres://unused"}))
	if err == nil || !strings.Contains(err.Error(), "no authenticator configured") {
		t.Fatalf("want refusal, got %v", err)
	}
}

func TestDevAuthOnlyOnLoopback(t *testing.T) {
	tokens := filepath.Join("..", "..", "tests", "fixtures", "dev-tokens.json")
	err := run(context.Background(), env(map[string]string{"OPS_DEV_TOKENS": tokens, "OPS_ADDR": "0.0.0.0:28100", "OPS_DB_URL": "postgres://unused"}))
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("want loopback refusal, got %v", err)
	}
}

func TestBadTokenFileRefused(t *testing.T) {
	err := run(context.Background(), env(map[string]string{"OPS_DEV_TOKENS": filepath.Join(t.TempDir(), "missing.json"), "OPS_DB_URL": "postgres://unused"}))
	if err == nil {
		t.Fatal("missing token file must refuse to start")
	}
}
