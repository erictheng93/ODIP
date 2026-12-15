package projection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/parquet-go/parquet-go"
)

// Bucket 是本機隔離的 S3 相容桶。所有路徑由程式生成。
type Bucket string

type Part struct {
	Key   string `json:"key"`
	Rows  int    `json:"rows"`
	Bytes int    `json:"bytes"`
	SHA   string `json:"sha256"`
}

type Manifest struct {
	Tenant    string    `json:"tenant"`
	Dataset   string    `json:"dataset"`
	Version   string    `json:"version"`
	Parent    string    `json:"parent,omitempty"`
	Mode      string    `json:"mode"`
	Run       string    `json:"run_id"`
	After     int64     `json:"after"`
	Through   int64     `json:"through"`
	CoveredAt time.Time `json:"covered_at"`
	Schema    int       `json:"schema"`
	Mapping   int       `json:"mapping"`
	Model     string    `json:"model_commit"`
	Inputs    []Part    `json:"inputs"`
	Parts     []Part    `json:"parts"`
	Counts    Stats     `json:"counts"`
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (b Bucket) request(ctx context.Context, method, key string, data []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, string(b)+"/"+key, bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return nil, res.StatusCode, fmt.Errorf("%s %s: %s", method, key, res.Status)
	}
	body, err := io.ReadAll(res.Body)
	return body, res.StatusCode, err
}

func (b Bucket) read(ctx context.Context, p Part) ([]byte, error) {
	data, _, err := b.request(ctx, "GET", p.Key, nil)
	if err != nil {
		return nil, err
	}
	if len(data) != p.Bytes || digest(data) != p.SHA {
		return nil, fmt.Errorf("invalid size or SHA-256: %s", p.Key)
	}
	return data, nil
}

// 分片內容定址，重試只能復用相同內容，manifest 永遠最後落地。
func (b Bucket) put(ctx context.Context, prefix, suffix string, data []byte, rows int) (Part, error) {
	hash := digest(data)
	p := Part{prefix + "/" + hash + suffix, rows, len(data), hash}
	_, status, err := b.request(ctx, "HEAD", p.Key, nil)
	if status == 404 {
		_, _, err = b.request(ctx, "PUT", p.Key, data)
	}
	if err != nil {
		return p, err
	}
	_, err = b.read(ctx, p)
	return p, err
}

func (b Bucket) build(ctx context.Context, prefix string, m Manifest, rows []record) (Part, []record, error) {
	var buf bytes.Buffer
	if err := parquet.Write(&buf, rows); err != nil {
		return Part{}, nil, err
	}
	part, err := b.put(ctx, prefix, ".parquet", buf.Bytes(), len(rows))
	if err != nil {
		return Part{}, nil, err
	}
	m.Parts = []Part{part}
	data, err := json.Marshal(m)
	if err != nil {
		return Part{}, nil, err
	}
	manifest, err := b.put(ctx, prefix, ".manifest.json", data, 1)
	if err != nil {
		return Part{}, nil, err
	}
	raw, err := b.read(ctx, part)
	if err != nil {
		return Part{}, nil, err
	}
	staged, err := parquet.Read[record](bytes.NewReader(raw), int64(len(raw)))
	if err == nil && len(staged) != part.Rows {
		err = fmt.Errorf("row count mismatch")
	}
	return manifest, staged, err
}
