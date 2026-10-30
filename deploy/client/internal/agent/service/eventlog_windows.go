// SPDX-License-Identifier: Apache-2.0

//go:build windows

package service

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"

	"golang.org/x/sys/windows/svc/eventlog"
)

// eventHandler writes slog records to the Windows Event Log (Application, source agenthall),
// formatted as text.
type eventHandler struct {
	el  *eventlog.Log
	h   slog.Handler // formats into buf
	buf *bytes.Buffer
	mu  *sync.Mutex
}

func newEventHandler(el *eventlog.Log) eventHandler {
	buf := &bytes.Buffer{}
	return eventHandler{el: el, buf: buf, mu: &sync.Mutex{},
		h: slog.NewTextHandler(buf, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && (a.Key == slog.TimeKey || a.Key == slog.LevelKey) {
				return slog.Attr{} // the Event Log records both
			}
			return a
		}})}
}

func (e eventHandler) Enabled(ctx context.Context, l slog.Level) bool { return e.h.Enabled(ctx, l) }

func (e eventHandler) Handle(ctx context.Context, r slog.Record) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.buf.Reset()
	if err := e.h.Handle(ctx, r); err != nil {
		return err
	}
	msg := strings.TrimSpace(e.buf.String())
	switch {
	case r.Level >= slog.LevelError:
		return e.el.Error(1, msg)
	case r.Level >= slog.LevelWarn:
		return e.el.Warning(1, msg)
	}
	return e.el.Info(1, msg)
}

func (e eventHandler) WithAttrs(as []slog.Attr) slog.Handler {
	e.h = e.h.WithAttrs(as)
	return e
}

func (e eventHandler) WithGroup(name string) slog.Handler {
	e.h = e.h.WithGroup(name)
	return e
}
