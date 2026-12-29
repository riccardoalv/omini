package api_test

import (
	"log/slog"
	"net/http"
	"testing"

	"github.com/riccardoalv/omini/internal/logbuf"
)

func TestTheLogScreenShowsRecentLines(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.do("GET", "/api/logs", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("the log needs a login: %d", code)
	}
	h.login()
	var empty []logbuf.Entry
	if code := h.do("GET", "/api/logs", nil, &empty); code != http.StatusOK || empty == nil || len(empty) != 0 {
		t.Fatalf("nothing logged yet: %d %v", code, empty)
	}

	slog.New(h.api.Logs.Handler(slog.DiscardHandler, slog.LevelInfo)).Warn("plugin gave an invalid answer", "plugin", "omada")
	var got []logbuf.Entry
	if code := h.do("GET", "/api/logs", nil, &got); code != http.StatusOK {
		t.Fatalf("logs: %d", code)
	}
	if len(got) != 1 || got[0].Message != "plugin gave an invalid answer" || got[0].Level != "WARN" {
		t.Fatalf("logs = %+v", got)
	}
}
