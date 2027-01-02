package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type SSEEvent struct {
	Event string
	Data  json.RawMessage
}
type EventHub struct {
	mu          sync.RWMutex
	subscribers map[chan SSEEvent]struct{}
}

func NewEventHub() *EventHub { return &EventHub{subscribers: make(map[chan SSEEvent]struct{})} }
func (h *EventHub) Subscribe() chan SSEEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	ch := make(chan SSEEvent, 256)
	h.subscribers[ch] = struct{}{}
	return ch
}
func (h *EventHub) Unsubscribe(ch chan SSEEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subscribers[ch]; ok {
		delete(h.subscribers, ch)
		close(ch)
	}
}
func (h *EventHub) Publish(event string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.subscribers {
		select {
		case ch <- SSEEvent{event, b}:
		default:
		}
	}
}
func notifyWebhook(ctx context.Context, webhookURL, event string, payload any) {
	u, err := url.Parse(webhookURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		b, err := json.Marshal(map[string]any{"event": event, "payload": payload})
		if err != nil {
			return
		}
		req, err := http.NewRequestWithContext(ctx, "POST", webhookURL, bytes.NewReader(b))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Title", "Taog "+event)
		req.Header.Set("Tags", "taog")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			slog.Warn("webhook delivery failed", "event", event, "err", err)
			return
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			slog.Warn("webhook returned non-2xx", "event", event, "status", resp.StatusCode)
		}
	}()
}
func (s *Server) alert(ctx context.Context, event string, payload any) {
	s.hub.Publish(event, payload)
	notifyWebhook(ctx, s.cfg.WebhookURL, event, payload)
}
