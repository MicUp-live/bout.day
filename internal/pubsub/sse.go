package pubsub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// SSEHub is an in-process Broadcaster and HTTP Server-Sent Events handler for single-node local mode.
// Only /public/* channels are exposed over SSE; private NSO/HNSO channels are never streamed without auth.
type SSEHub struct {
	mu   sync.RWMutex
	subs map[string]map[chan []byte]struct{}
}

func NewSSEHub() *SSEHub {
	return &SSEHub{subs: map[string]map[chan []byte]struct{}{}}
}

func (h *SSEHub) Publish(_ context.Context, channel string, delta any) error {
	if !strings.HasPrefix(channel, "/public/") {
		return nil
	}
	raw, err := json.Marshal(delta)
	if err != nil {
		return err
	}
	h.mu.RLock()
	clients := h.subs[channel]
	for ch := range clients {
		// Slow clients drop an event rather than stalling the writer; catch-up reads close any gap.
		select {
		case ch <- raw:
		default:
		}
	}
	h.mu.RUnlock()
	return nil
}

func (h *SSEHub) subscribe(channel string) (chan []byte, func()) {
	ch := make(chan []byte, 32)
	h.mu.Lock()
	if h.subs[channel] == nil {
		h.subs[channel] = map[chan []byte]struct{}{}
	}
	h.subs[channel][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if m := h.subs[channel]; m != nil {
			delete(m, ch)
			if len(m) == 0 {
				delete(h.subs, channel)
			}
		}
		h.mu.Unlock()
	}
}

func (h *SSEHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	channel := r.URL.Query().Get("channel")
	parts := strings.Split(channel, "/")
	if !strings.HasPrefix(channel, "/public/") || len(parts) != 3 || parts[2] == "" {
		http.Error(w, "invalid channel", http.StatusBadRequest)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ch, unsub := h.subscribe(channel)
	defer unsub()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			if _, err := fmt.Fprintf(w, "data: %s\n\n", msg); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
