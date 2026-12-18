package audit

import (
	"sync"
	"sync/atomic"
	"time"
)

type Entry struct {
	ID         int64  `json:"id"`
	Timestamp  string `json:"timestamp"`
	Channel    string `json:"channel"` // "mcp" | "ui"
	Tool       string `json:"tool"`
	SourceID   string `json:"sourceId"`
	SQL        string `json:"sql,omitempty"`
	DurationMs int64  `json:"durationMs"`
	RowCount   int    `json:"rowCount"`
	Status     string `json:"status"` // "ok" | "blocked" | "error"
	Error      string `json:"error,omitempty"`
}

type Logger struct {
	mu      sync.RWMutex
	maxSize int
	entries []Entry
	seq     atomic.Int64
}

func NewLogger(maxSize int) *Logger {
	if maxSize <= 0 {
		maxSize = 500
	}
	return &Logger{
		maxSize: maxSize,
		entries: make([]Entry, 0, maxSize),
	}
}

func (l *Logger) Record(e Entry) Entry {
	e.ID = l.seq.Add(1)
	if e.Timestamp == "" {
		e.Timestamp = time.Now().Format("2006-01-02 15:04:05.000")
	}
	if len(e.SQL) > 4000 {
		e.SQL = e.SQL[:4000] + "... [truncated]"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) >= l.maxSize {
		copy(l.entries, l.entries[1:])
		l.entries[len(l.entries)-1] = e
	} else {
		l.entries = append(l.entries, e)
	}
	return e
}

// List returns recent audit entries in reverse chronological order (newest first).
func (l *Logger) List(limit int) []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()

	total := len(l.entries)
	if limit <= 0 || limit > total {
		limit = total
	}
	out := make([]Entry, 0, limit)
	for i := total - 1; i >= total-limit; i-- {
		out = append(out, l.entries[i])
	}
	return out
}

func (l *Logger) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = l.entries[:0]
}
