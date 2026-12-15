package projection

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Pipeline 由已驗證的工作階段建立。來源事件不得指定租戶。
type Pipeline struct {
	DSN         string
	Tenant      uuid.UUID
	Bucket      Bucket
	ModelCommit string
}

type Batch struct {
	Run, Source, Mode string
	After, Through    int64
	CoveredAt         time.Time
	Pages             int
	Fetch             func(context.Context, int) ([]byte, error)
}

var ErrBusy = errors.New("source lease already held")
var identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

func (p Pipeline) transaction(ctx context.Context, c *pgx.Conn, fn func(pgx.Tx) error) error {
	return p.scoped(ctx, c, pgx.ReadCommitted, fn)
}

func (p Pipeline) scoped(ctx context.Context, c *pgx.Conn, level pgx.TxIsoLevel, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, c, pgx.TxOptions{IsoLevel: level}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select set_config('app.tenant_id',$1,true)", p.Tenant.String()); err != nil {
			return err
		}
		return fn(tx)
	})
}

func (p Pipeline) Run(ctx context.Context, b Batch) (Stats, error) {
	var stats Stats
	b.CoveredAt = b.CoveredAt.UTC().Truncate(time.Microsecond)
	if p.Tenant == uuid.Nil || p.ModelCommit == "" || !identifier.MatchString(b.Run) || (b.Source != "erp" && b.Source != "shift") ||
		(b.Mode != "delta" && b.Mode != "full") || b.CoveredAt.IsZero() || b.After < 0 || b.Through < b.After || b.Pages < 1 || b.Fetch == nil {
		return stats, errors.New("invalid source batch")
	}
	c, err := pgx.Connect(ctx, p.DSN)
	if err != nil {
		return stats, err
	}
	// 租約綁定專用連線，跨越落地與發佈，關閉時釋放。
	defer c.Close(context.Background())
	var held bool
	if err = c.QueryRow(ctx, "select pg_try_advisory_lock(hashtextextended($1,0))", p.Tenant.String()+":"+b.Source).Scan(&held); err != nil {
		return stats, err
	}
	if !held {
		return stats, ErrBusy
	}
	m := Manifest{Tenant: p.Tenant.String(), Dataset: "work_orders", Mode: b.Mode, Run: b.Run, Version: b.Run, Schema: 1, Mapping: 1, Model: p.ModelCommit, After: b.After, Through: b.Through, CoveredAt: b.CoveredAt.UTC()}
	if b.Source == "shift" {
		m.Dataset = "shift"
	}
	var release, cursor int64
	var previous time.Time
	var replay bool
	err = p.transaction(ctx, c, func(tx pgx.Tx) error {
		var state, mode string
		var after, through int64
		var covered time.Time
		var pages int
		err := tx.QueryRow(ctx, `select state,mode,cursor_after::bigint,cursor_through::bigint,requested_coverage,page_count
 from source_run where tenant_id=$1 and source_id=$2 and run_id=$3`, p.Tenant, b.Source, b.Run).Scan(&state, &mode, &after, &through, &covered, &pages)
		if err == nil {
			if pages != b.Pages || mode != b.Mode || after != b.After || through != b.Through || !covered.Equal(m.CoveredAt) {
				return errors.New("run metadata mismatch")
			}
			if state == "published" {
				replay = true
				return nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		_, err = tx.Exec(ctx, `insert into source_run(tenant_id,source_id,run_id,mode,state,cursor_after,cursor_through,requested_coverage,page_count)
 values($1,$2,$3,$4,'running',$5,$6,$7,$8) on conflict(tenant_id,source_id,run_id) do update set state='running',error=null,started_at=now(),finished_at=null`,
			p.Tenant, b.Source, b.Run, b.Mode, fmt.Sprint(b.After), fmt.Sprint(b.Through), m.CoveredAt, b.Pages)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `select a.release_id,a.version,r.cursor_through::bigint,r.covered_at
 from active_release a join dataset_version d using(tenant_id,dataset,version)
 join source_run r using(tenant_id,source_id,run_id) where a.tenant_id=$1 and a.dataset=$2`, p.Tenant, m.Dataset).Scan(&release, &m.Parent, &cursor, &previous)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil || replay {
		return stats, err
	}
	if m.Mode == "full" {
		m.Parent = ""
	}
	prefix := m.Tenant + "/" + b.Source + "/" + b.Run
	process := func() error {
		if cursor != b.After || previous.After(m.CoveredAt) {
			return invalid{"cursor or coverage regression/gap"}
		}
		if release == 0 && b.Source == "erp" && b.Mode != "full" {
			return invalid{"missing full baseline"}
		}
		events, err := p.land(ctx, c, b, prefix, &m)
		if err != nil {
			return err
		}
		if b.Source == "shift" && len(events) > 0 {
			return invalid{"shift supports coverage only"}
		}
		if b.Mode == "full" && len(events) == 0 {
			return invalid{"empty full snapshot"}
		}
		prior, err := p.previous(ctx, c, events, &m)
		if err != nil {
			return err
		}
		rows, err := clean(events, prior, &m)
		if err != nil {
			return err
		}
		manifest, staged, err := p.Bucket.build(ctx, prefix, m, rows)
		if err != nil {
			return fmt.Errorf("manifest build: %w", err)
		}
		return p.transaction(ctx, c, func(tx pgx.Tx) error {
			if err := publish(ctx, tx, b.Source, m, manifest, staged, release+1); err != nil {
				return err
			}
			return finish(ctx, tx, b.Source, m, "published", "")
		})
	}
	err = process()
	stats = m.Counts
	if err == nil {
		stats.Published = true
		return stats, nil
	}
	state := "failed"
	var bad invalid
	if errors.As(err, &bad) {
		state = "quarantined"
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	auditErr := p.transaction(auditCtx, c, func(tx pgx.Tx) error { return finish(auditCtx, tx, b.Source, m, state, err.Error()) })
	return stats, errors.Join(err, auditErr)
}

func finish(ctx context.Context, tx pgx.Tx, source string, m Manifest, state, detail string) error {
	_, err := tx.Exec(ctx, `update source_run set state=$4,received=$5,duplicates=$6,error=nullif($7,''),
 finished_at=now(),covered_at=case when $4='published' then requested_coverage end,
 quarantined=case when $4='quarantined' then 1 else 0 end,
 quarantine_reasons=case when $4='quarantined' then jsonb_build_array($7::text) else '[]'::jsonb end
 where tenant_id=$1 and source_id=$2 and run_id=$3`, m.Tenant, source, m.Run, state, m.Counts.Received, m.Counts.Duplicates, detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `insert into source_attempt(tenant_id,source_id,run_id,state,detail,inputs) values($1,$2,$3,$4,$5,coalesce($6,'[]'::jsonb))`, m.Tenant, source, m.Run, state, detail, m.Inputs)
	return err
}

func (p Pipeline) land(ctx context.Context, c *pgx.Conn, b Batch, prefix string, m *Manifest) ([]Event, error) {
	var saved []Part
	err := p.transaction(ctx, c, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select landed_inputs from source_run where tenant_id=$1 and source_id=$2 and run_id=$3`, p.Tenant, b.Source, b.Run).Scan(&saved)
	})
	if err != nil {
		return nil, err
	}
	if len(saved) > b.Pages {
		return nil, invalid{"page count changed"}
	}
	var events []Event
	for i := 1; i <= b.Pages; i++ {
		var raw []byte
		var part Part
		if i <= len(saved) {
			part = saved[i-1]
			raw, err = p.Bucket.read(ctx, part)
		} else {
			raw, err = b.Fetch(ctx, i)
			if err == nil {
				part, err = p.Bucket.put(ctx, prefix, ".jsonl", raw, 0)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", i, err)
		}
		m.Inputs = append(m.Inputs, part)
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		count := 0
		for scanner.Scan() {
			var e Event
			d := json.NewDecoder(bytes.NewReader(scanner.Bytes()))
			d.DisallowUnknownFields()
			if !json.Valid(scanner.Bytes()) || d.Decode(&e) != nil || !identifier.MatchString(e.Key) || !identifier.MatchString(e.Site) || e.Version <= 0 {
				return nil, invalid{fmt.Sprintf("invalid row on page %d line %d", i, count+1)}
			}
			events = append(events, e)
			count++
			m.Counts.Received++
		}
		if err = scanner.Err(); err != nil {
			return nil, err
		}
		m.Inputs[i-1].Rows = count
		if i > len(saved) || i == b.Pages {
			err = p.transaction(ctx, c, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `update source_run set landed_inputs=$4,state=case when page_count=$5 then 'landed' else 'running' end
 where tenant_id=$1 and source_id=$2 and run_id=$3`, p.Tenant, b.Source, b.Run, m.Inputs, i)
				return err
			})
			if err != nil {
				return nil, err
			}
		}
	}
	return events, nil
}

func (p Pipeline) previous(ctx context.Context, c *pgx.Conn, events []Event, m *Manifest) (map[string]record, error) {
	prior := map[string]record{}
	if m.Dataset != "work_orders" {
		return prior, nil
	}
	keys := map[string]bool{}
	var ids []string
	for _, e := range events {
		if !keys[e.id()] {
			keys[e.id()] = true
			ids = append(ids, e.id())
		}
	}
	m.Counts.Scanned = len(ids)
	err := p.transaction(ctx, c, func(tx pgx.Tx) error {
		query := `select h.payload from unnest($2::text[]) k(id) cross join lateral (
 select payload from base_history where tenant_id=$1 and source_ns='erp:work_order' and external_key=k.id
 order by source_version::bigint desc limit 1) h`
		args := []any{p.Tenant, ids}
		if m.Mode == "full" {
			query = `select distinct on (external_key) payload from base_history where tenant_id=$1 and source_ns='erp:work_order'
 order by external_key,source_version::bigint desc`
			args = args[:1]
		}
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r record
			if err = rows.Scan(&r); err != nil {
				return err
			}
			if !r.Deleted && !keys[r.id()] {
				return invalid{"incomplete full snapshot: " + r.id()}
			}
			prior[r.id()] = r
		}
		return rows.Err()
	})
	return prior, err
}
