package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	api "pltr/contracts"
	"pltr/internal/ports"
)

// frame 是一則 SSE 訊息。名稱就是事件種類，瀏覽器 EventSource 才能用 addEventListener 收到。
func frame(event, id string, data any) []byte {
	body, _ := json.Marshal(data)
	if id == "" {
		return []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", event, body))
	}
	return []byte(fmt.Sprintf("event: %s\nid: %s\ndata: %s\n\n", event, id, body))
}

// StreamEvents 是 SSE 端點。整條連線只有這個 handler 的 goroutine：
// 讀事件、逐筆授權、寫出都在同一個迴圈，沒有另起 goroutine，也沒有任何交易跨越寫出。
// 每個輪詢週期只讀一批（BatchSize），這就是每條連線的有界緩衝；寫出有期限，
// 寫不出去的慢速訂閱者會被斷線，落後太多的會收到 reset 後斷線，伺服器不會因此阻塞或累積記憶體。
func (s *Server) StreamEvents(w http.ResponseWriter, r *http.Request, p api.StreamEventsParams) {
	ctx := r.Context()
	id := identity(r)
	raw := ""
	if p.Cursor != nil {
		raw = *p.Cursor
	}
	// 重連時瀏覽器帶的 Last-Event-ID 比網址上的初始 cursor 新，以它為準。
	if p.LastEventID != nil && *p.LastEventID != "" {
		raw = *p.LastEventID
	}
	seq, reset, err := s.svc.StreamStart(ctx, id, raw)
	if err != nil {
		fail(w, r, err)
		return
	}
	rc := http.NewResponseController(w)
	write := func(b []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
		if _, err := w.Write(b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if !write([]byte("retry: 3000\n\n")) {
		return
	}
	if reset {
		write(frame("reset", "", map[string]string{"reason": "cursor_expired"}))
		return
	}

	heartbeat := time.NewTicker(s.cfg.Heartbeat)
	poll := time.NewTicker(s.cfg.Poll)
	defer heartbeat.Stop()
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if !write(frame("heartbeat", "", map[string]string{"at": time.Now().UTC().Format(time.RFC3339)})) {
				return
			}
		case <-poll.C:
			if !s.drain(ctx, id, &seq, write) {
				return
			}
		}
	}
}

// drain 送出目前所有可送的事件。回傳 false 表示連線應結束。
func (s *Server) drain(ctx context.Context, id ports.Identity, seq *int64, write func([]byte) bool) bool {
	for {
		events, newest, err := s.svc.StreamPoll(ctx, id, *seq, s.cfg.BatchSize)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("stream poll failed", "err", err)
			}
			return false
		}
		if newest-*seq > s.cfg.MaxLag {
			write(frame("reset", "", map[string]string{"reason": "too_far_behind"}))
			return false
		}
		for _, e := range events {
			ev, ok, err := s.svc.Deliver(ctx, id, e)
			if err != nil {
				// 授權無法確認：不送、不略過、不推進游標，直接結束，讓用戶端以 Last-Event-ID 重連。
				if ctx.Err() == nil {
					slog.Warn("stream authorization failed", "err", err)
				}
				return false
			}
			*seq = e.Seq
			if ok && !write(frame(string(ev.Kind), ev.EventId, ev)) {
				return false
			}
		}
		if len(events) < s.cfg.BatchSize {
			return true
		}
	}
}
