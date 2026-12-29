package logbuf

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestTheBufferKeepsTheLastLinesNewestFirst(t *testing.T) {
	b := New()
	var out bytes.Buffer
	log := slog.New(b.Handler(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn}), slog.LevelInfo))

	log.Debug("not kept")
	log.Info("kept, not on stderr")
	log.With("plugin", "omada").WithGroup("req").Warn("plugin gave an invalid answer",
		"err", errors.New("invalid character 'N'"), slog.Group("at", "field", "cpu_pct"))

	got := b.Entries()
	if len(got) != 2 {
		t.Fatalf("entries = %d, want 2 (debug is below the buffer's level)", len(got))
	}
	w := got[0]
	if w.Level != "WARN" || w.Message != "plugin gave an invalid answer" || w.Component != "logbuf" {
		t.Fatalf("newest = %+v", w)
	}
	want := []Attr{{"plugin", "omada"}, {"req.err", "invalid character 'N'"}, {"req.at.field", "cpu_pct"}}
	if fmt.Sprint(w.Attrs) != fmt.Sprint(want) {
		t.Fatalf("attrs = %v, want %v", w.Attrs, want)
	}
	if s := out.String(); strings.Contains(s, "kept, not on stderr") || !strings.Contains(s, "invalid answer") {
		t.Fatalf("stderr keeps its own level: %q", s)
	}

	for i := range Size + 10 {
		log.Info("line", "n", i)
	}
	all := b.Entries()
	if len(all) != Size || all[0].Attrs[0].Value != fmt.Sprint(Size+9) || all[Size-1].Attrs[0].Value != "10" {
		t.Fatalf("ring: %d entries, newest %v, oldest %v", len(all), all[0].Attrs, all[Size-1].Attrs)
	}
}

func TestLongValuesAreCut(t *testing.T) {
	b := New()
	log := slog.New(b.Handler(slog.DiscardHandler, slog.LevelInfo))
	log.Info("plugin log", "stderr", strings.Repeat("x", 3*maxValue))
	if v := b.Entries()[0].Attrs[0].Value; len(v) > maxValue+4 {
		t.Fatalf("value of %d bytes", len(v))
	}
	var nilBuf *Buffer
	if nilBuf.Entries() == nil {
		t.Fatal("a missing buffer lists nothing, not null")
	}
}
