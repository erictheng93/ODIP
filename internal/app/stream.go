package app

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "pltr/contracts"
	"pltr/internal/ports"
)

// OutboxEvent 是 outbox 的一列。只含識別與版本，沒有欄位值。
type OutboxEvent struct {
	Seq       int64
	EventID   string
	Kind      string
	ObjectID  *string
	Revision  *int64
	ReleaseID *int64
}

// StreamStart 解析續傳位置，回傳下一個要讀的序號之前的水位。
// reset 為真表示游標無法續傳（過期、不存在、屬於別的租戶或亂碼），呼叫端必須送 reset 並關閉連線。
// 沒有游標時從現在開始。Last-Event-ID 是 event_id（UUID）；dashboard 的 stream_cursor 是序號。
func (s *Service) StreamStart(ctx context.Context, id ports.Identity, raw string) (seq int64, reset bool, err error) {
	retention := s.EventRetention.Seconds()
	err = s.DB.Read(ctx, id.Tenant, func(tx pgx.Tx) error {
		if raw == "" {
			return tx.QueryRow(ctx, `select coalesce(max(seq),0) from outbox`).Scan(&seq)
		}
		var expired bool
		if _, perr := uuid.Parse(raw); perr == nil {
			err := tx.QueryRow(ctx, `select seq,created_at < now()-make_interval(secs => $2) from outbox where event_id=$1::uuid`, raw, retention).Scan(&seq, &expired)
			if errors.Is(err, pgx.ErrNoRows) {
				reset = true
				return nil
			}
			reset = expired
			return err
		}
		n, perr := strconv.ParseInt(raw, 10, 64)
		if perr != nil || n < 0 {
			reset = true
			return nil
		}
		var newest, oldest int64
		if err := tx.QueryRow(ctx, `select coalesce(max(seq),0),coalesce(min(seq),0) from outbox`).Scan(&newest, &oldest); err != nil {
			return err
		}
		seq = n
		switch {
		case n > newest:
			reset = true // 游標超前於目前水位，不是我們發過的值
		case n == 0:
			reset = oldest > 1 // 序號 1 已被清掉，無法保證從頭補齊
		default:
			err := tx.QueryRow(ctx, `select created_at < now()-make_interval(secs => $2) from outbox where seq=$1`, n, retention).Scan(&expired)
			if errors.Is(err, pgx.ErrNoRows) {
				reset = true
				return nil
			}
			if err != nil {
				return err
			}
			reset = expired
		}
		return nil
	})
	return seq, reset, err
}

// StreamPoll 讀取 seq 之後最多 limit 筆事件，並回傳目前最大序號（用來判斷落後多少）。
// 單一唯讀交易，回傳後交易已關閉；授權在交易之外逐筆做。
func (s *Service) StreamPoll(ctx context.Context, id ports.Identity, seq int64, limit int) (events []OutboxEvent, newest int64, err error) {
	err = s.DB.Read(ctx, id.Tenant, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select coalesce(max(seq),0) from outbox`).Scan(&newest); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `select seq,event_id::text,kind,object_id::text,revision,release_id from outbox
 where seq>$1 order by seq limit $2`, seq, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e OutboxEvent
			if err = rows.Scan(&e.Seq, &e.EventID, &e.Kind, &e.ObjectID, &e.Revision, &e.ReleaseID); err != nil {
				return err
			}
			events = append(events, e)
		}
		return rows.Err()
	})
	return events, newest, err
}

// Deliver 決定一則事件是否可以送給這位呼叫者，並轉成對外的 StreamEvent。
// 每一則事件都重新詢問 OpenFGA，不沿用前一則的允許結果，所以撤權後下一則事件就不會送出。
// 授權服務失聯時回傳錯誤，呼叫端必須中止串流，不得略過或放行。
func (s *Service) Deliver(ctx context.Context, id ports.Identity, e OutboxEvent) (api.StreamEvent, bool, error) {
	kind, known := EventKind(e.Kind)
	if !known {
		return api.StreamEvent{}, false, nil
	}
	out := api.StreamEvent{EventId: e.EventID, Kind: kind}
	if e.ReleaseID != nil {
		r := strconv.FormatInt(*e.ReleaseID, 10)
		out.ReleaseId = &r
	}
	switch kind {
	case api.ObjectChanged:
		if e.ObjectID == nil || e.Revision == nil {
			return out, false, nil
		}
		ok, err := s.checkAll(ctx, id, []check{{"can_view", orderRef(*e.ObjectID)}})
		if err != nil || !ok[0] {
			return out, false, err
		}
		rev := int(*e.Revision)
		out.ObjectId, out.Revision = e.ObjectID, &rev
		return out, true, nil
	case api.MetricsChanged:
		// 指標事件給任何至少能看一個本租戶據點總覽的人（含大螢幕）。
		allowed, err := s.listObjects(ctx, id, "can_view_dashboard", "site")
		if err != nil {
			return out, false, err
		}
		var visible bool
		if len(allowed) > 0 {
			err = s.DB.Read(ctx, id.Tenant, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, `select exists(select 1 from object_current where site_id=any($1::uuid[]))`, validUUIDs(allowed)).Scan(&visible)
			})
			if err != nil || visible {
				return out, visible, err
			}
		}
		// 平台維運可看資料健康，沒有據點總覽權。只通知重讀，不附版本或物件。
		sources, err := s.viewableSources(ctx, id)
		return api.StreamEvent{EventId: e.EventID, Kind: api.SourceChanged}, len(sources) > 0, err
	}
	return out, false, nil
}
