// Package logbuf keeps Omini's last log lines in memory, for the log screen
// and the diagnostics file. Nothing is written to disk: the lines are gone
// on restart, and stderr keeps receiving everything as before.
package logbuf

import (
	"context"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Size is how many lines are kept.
const Size = 2000

// maxValue cuts long attribute values (a plugin's stderr at debug level).
const maxValue = 2000

// Entry is one log line.
type Entry struct {
	Time      time.Time `json:"time"`
	Level     string    `json:"level"`     // DEBUG | INFO | WARN | ERROR
	Component string    `json:"component"` // the package that logged it: collector, plugins, api...
	Message   string    `json:"message"`
	Attrs     []Attr    `json:"attrs,omitempty"`
}

// Attr is one key=value of a line, groups flattened into the key (a.b).
type Attr struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Buffer is a ring of the last Size lines.
type Buffer struct {
	mu      sync.Mutex
	entries []Entry
	next    int
	full    bool
}

// New returns an empty buffer.
func New() *Buffer { return &Buffer{entries: make([]Entry, Size)} }

func (b *Buffer) add(e Entry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries[b.next] = e
	b.next = (b.next + 1) % len(b.entries)
	b.full = b.full || b.next == 0
}

// Entries returns the kept lines, newest first.
func (b *Buffer) Entries() []Entry {
	if b == nil {
		return []Entry{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	n := b.next
	if b.full {
		n = len(b.entries)
	}
	out := make([]Entry, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, b.entries[(b.next-i+len(b.entries))%len(b.entries)])
	}
	return out
}

// Handler sends every record to next as before and keeps those at keep or
// above in the buffer.
func (b *Buffer) Handler(next slog.Handler, keep slog.Leveler) slog.Handler {
	return &handler{buf: b, next: next, keep: keep}
}

type handler struct {
	buf    *Buffer
	next   slog.Handler
	keep   slog.Leveler
	attrs  []Attr
	prefix string // the open groups, "a.b."
}

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= h.keep.Level() || h.next.Enabled(ctx, l)
}

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	var err error
	if h.next.Enabled(ctx, r.Level) {
		err = h.next.Handle(ctx, r)
	}
	if r.Level < h.keep.Level() {
		return err
	}
	e := Entry{Time: r.Time, Level: r.Level.String(), Component: component(r.PC), Message: r.Message}
	e.Attrs = append(e.Attrs, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		e.Attrs = flatten(e.Attrs, h.prefix, a)
		return true
	})
	h.buf.add(e)
	return err
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.next = h.next.WithAttrs(attrs)
	c.attrs = append([]Attr(nil), h.attrs...)
	for _, a := range attrs {
		c.attrs = flatten(c.attrs, h.prefix, a)
	}
	return &c
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.next = h.next.WithGroup(name)
	c.prefix = h.prefix + name + "."
	return &c
}

func flatten(out []Attr, prefix string, a slog.Attr) []Attr {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		p := prefix
		if a.Key != "" {
			p += a.Key + "."
		}
		for _, g := range v.Group() {
			out = flatten(out, p, g)
		}
		return out
	}
	if a.Key == "" {
		return out
	}
	s := v.String()
	if len(s) > maxValue {
		s = s[:maxValue] + "…"
	}
	return append(out, Attr{Key: prefix + a.Key, Value: s})
}

// component names the package of the function that logged:
// ".../internal/collector.(*Collector).collectOne" is "collector", the
// main package "omini".
func component(pc uintptr) string {
	if pc == 0 {
		return ""
	}
	f, _ := runtime.CallersFrames([]uintptr{pc}).Next()
	name := f.Function
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.IndexByte(name, '.'); i >= 0 {
		name = name[:i]
	}
	if name == "main" {
		return "omini"
	}
	return name
}
