// Package openfga 以 REST 呼叫 OpenFGA。任何錯誤（連線、逾時、非 200）一律回
// ports.ErrAuthzUnavailable，呼叫端必須拒絕；此處不快取任何允許結果。
package openfga

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"pltr/internal/ports"
)

type Client struct {
	base, store, model string
	http               *http.Client
}

// Tuple 是一筆關係。
type Tuple struct {
	User     string `json:"user"`
	Relation string `json:"relation"`
	Object   string `json:"object"`
}

func New(base, store, model string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), store: store, model: model, http: &http.Client{Timeout: 3 * time.Second}}
}

// FromStoreFile 讀取 npm run reset 寫入的 .local/store.json。
func FromStoreFile(base, path string) (*Client, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read openfga store file: %w", err)
	}
	var s struct {
		ID    string `json:"id"`
		Model string `json:"authorization_model_id"`
	}
	if err = json.Unmarshal(raw, &s); err != nil || s.ID == "" || s.Model == "" {
		return nil, fmt.Errorf("invalid openfga store file")
	}
	return New(base, s.ID, s.Model), nil
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/stores/"+c.store+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: request failed", ports.ErrAuthzUnavailable)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", ports.ErrAuthzUnavailable, res.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err = json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("%w: invalid response", ports.ErrAuthzUnavailable)
	}
	return nil
}

// 讀取一律要求較高一致性，撤權後下一次檢查立刻生效，不吃 OpenFGA 的查詢快取。
const consistency = "HIGHER_CONSISTENCY"

func (c *Client) Check(ctx context.Context, user, relation, object string) (bool, error) {
	var out struct {
		Allowed bool `json:"allowed"`
	}
	err := c.post(ctx, "/check", map[string]any{
		"authorization_model_id": c.model,
		"tuple_key":              Tuple{user, relation, object},
		"consistency":            consistency,
	}, &out)
	return out.Allowed && err == nil, err
}

func (c *Client) ListObjects(ctx context.Context, user, relation, objectType string) ([]string, error) {
	var out struct {
		Objects []string `json:"objects"`
	}
	err := c.post(ctx, "/list-objects", map[string]any{
		"authorization_model_id": c.model,
		"type":                   objectType,
		"relation":               relation,
		"user":                   user,
		"consistency":            consistency,
	}, &out)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(out.Objects))
	for _, o := range out.Objects {
		if _, id, ok := strings.Cut(o, ":"); ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// Write 新增與刪除關係。只供授權關係同步與測試使用。
func (c *Client) Write(ctx context.Context, writes, deletes []Tuple) error {
	body := map[string]any{"authorization_model_id": c.model}
	if len(writes) > 0 {
		body["writes"] = map[string]any{"tuple_keys": writes}
	}
	if len(deletes) > 0 {
		body["deletes"] = map[string]any{"tuple_keys": deletes}
	}
	return c.post(ctx, "/write", body, nil)
}
