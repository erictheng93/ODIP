// Package db 是 API 的資料庫存取層：連線池、租戶交易與角色安全檢查。
package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store 包住 pgxpool。所有查詢都必須經由 Read／Consistent／Write，
// 這三個入口在交易內第一件事就是 set local app.tenant_id，連線還回池時租戶隨交易結束消失。
type Store struct{ pool *pgxpool.Pool }

// Open 建立連線池並檢查連線角色。角色是超級使用者、可略過 RLS 或擁有資料表時拒絕啟動。
func Open(ctx context.Context, url string, maxConns int32) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid database url")
	}
	cfg.MaxConns = maxConns
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.ConnConfig.RuntimeParams["application_name"] = "pltr-api"
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "10000"
	cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "15000"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	s := &Store{pool: pool}
	if err = s.verifyRole(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() { s.pool.Close() }

// Pool 供測試取得連線池。正式程式碼不應繞過租戶交易。
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

func (s *Store) verifyRole(ctx context.Context) error {
	var unsafe bool
	err := s.pool.QueryRow(ctx, `select r.rolsuper or r.rolbypassrls
  or exists (select 1 from pg_class c where c.relname='object_current' and c.relowner=r.oid)
 from pg_roles r where r.rolname=current_user`).Scan(&unsafe)
	if err != nil {
		return fmt.Errorf("verify database role: %w", err)
	}
	if unsafe {
		return errors.New("database role must be a non-owner without superuser or BYPASSRLS")
	}
	return nil
}

func (s *Store) run(ctx context.Context, tenant uuid.UUID, opts pgx.TxOptions, fn func(pgx.Tx) error) error {
	if tenant == uuid.Nil {
		return errors.New("missing tenant")
	}
	return pgx.BeginTxFunc(ctx, s.pool, opts, func(tx pgx.Tx) error {
		// uuid.UUID.String() 只會產生十六進位與連字號，不會有引號，可安全內嵌。
		if _, err := tx.Exec(ctx, "set local app.tenant_id = '"+tenant.String()+"'"); err != nil {
			return err
		}
		return fn(tx)
	})
}

// Read 是唯讀、READ COMMITTED 的租戶交易。
func (s *Store) Read(ctx context.Context, tenant uuid.UUID, fn func(pgx.Tx) error) error {
	return s.run(ctx, tenant, pgx.TxOptions{AccessMode: pgx.ReadOnly}, fn)
}

// Consistent 是唯讀、REPEATABLE READ：同一交易內的多次查詢看到同一個快照。
func (s *Store) Consistent(ctx context.Context, tenant uuid.UUID, fn func(pgx.Tx) error) error {
	return s.run(ctx, tenant, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

// Snapshotting 是可寫的 REPEATABLE READ，只給需要寫入快照的總覽使用。
func (s *Store) Snapshotting(ctx context.Context, tenant uuid.UUID, fn func(pgx.Tx) error) error {
	return s.run(ctx, tenant, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, fn)
}
