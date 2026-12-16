// Package devauth 是本機開發用的認證轉接器：把靜態 bearer token 對應到固定身分。
// 它不是正式認證，只供本機與測試使用，伺服器啟動時會明確記錄。
package devauth

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/google/uuid"

	"pltr/internal/ports"
)

type entry struct {
	Token  string `json:"token"`
	Tenant string `json:"tenant"`
	User   string `json:"user"`
}

type Static struct {
	tokens []struct {
		token    []byte
		identity ports.Identity
	}
}

// Load 讀取 {"tokens":[{"token","tenant","user"}]}。檔案缺失、空白或任何一筆不合法都視為錯誤。
func Load(path string) (*Static, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read dev tokens: %w", err)
	}
	var file struct {
		Tokens []entry `json:"tokens"`
	}
	if err = json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("parse dev tokens: %w", err)
	}
	if len(file.Tokens) == 0 {
		return nil, errors.New("dev tokens file has no tokens")
	}
	s := &Static{}
	seen := map[string]bool{}
	for i, e := range file.Tokens {
		tenant, err := uuid.Parse(e.Tenant)
		if err != nil || tenant == uuid.Nil || e.User == "" || len(e.Token) < 8 || seen[e.Token] {
			return nil, fmt.Errorf("dev tokens entry %d is invalid", i)
		}
		seen[e.Token] = true
		s.tokens = append(s.tokens, struct {
			token    []byte
			identity ports.Identity
		}{[]byte(e.Token), ports.Identity{Tenant: tenant, User: e.User}})
	}
	return s, nil
}

func (s *Static) Authenticate(r *http.Request) (ports.Identity, error) {
	header := r.Header.Get("Authorization")
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return ports.Identity{}, ports.ErrUnauthenticated
	}
	var found ports.Identity
	var match bool
	for _, t := range s.tokens {
		// 逐筆比較，不因第一筆命中而提早結束。
		if subtle.ConstantTimeCompare(t.token, []byte(token)) == 1 {
			found, match = t.identity, true
		}
	}
	if !match {
		return ports.Identity{}, ports.ErrUnauthenticated
	}
	return found, nil
}
