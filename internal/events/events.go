// Package events records notable events to the database (shown in the
// admin console) and to the process log.
package events

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"burrow/internal/store"
)

// Log writes events.
type Log struct {
	st *store.Store
	ch chan *store.Event
}

// New starts the event writer.
func New(st *store.Store) *Log {
	l := &Log{st: st, ch: make(chan *store.Event, 1024)}
	go l.run()
	return l
}

func (l *Log) run() {
	for e := range l.ch {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := l.st.AddEvent(ctx, e); err != nil {
			slog.Error("store event", "err", err)
		}
		cancel()
	}
}

func (l *Log) add(level, cat, msg, detail string) {
	attrs := []any{"category", cat}
	if detail != "" {
		attrs = append(attrs, "detail", detail)
	}
	switch level {
	case "error":
		slog.Error(msg, attrs...)
	case "warn":
		slog.Warn(msg, attrs...)
	default:
		slog.Info(msg, attrs...)
	}
	e := &store.Event{TS: time.Now().Unix(), Level: level, Category: cat, Message: msg, Detail: detail}
	select {
	case l.ch <- e:
	default: // drop when the database cannot keep up
	}
}

// Info records an informational event.
func (l *Log) Info(cat, msg string, args ...any) { l.add("info", cat, fmt.Sprintf(msg, args...), "") }

// Warn records a warning.
func (l *Log) Warn(cat, msg string, args ...any) { l.add("warn", cat, fmt.Sprintf(msg, args...), "") }

// Error records an error.
func (l *Log) Error(cat, msg string, args ...any) { l.add("error", cat, fmt.Sprintf(msg, args...), "") }

// Detail records an event with extra detail text.
func (l *Log) Detail(level, cat, msg, detail string) { l.add(level, cat, msg, detail) }
