package api_test

import (
	"net/http"
	"testing"
)

func TestMapSettingsRoundTrip(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	var got map[string]any
	if code := h.do("GET", "/api/map-settings", nil, &got); code != http.StatusOK ||
		got["offline_visible_hours"] != 1.0 || got["forget_after_days"] != 0.0 || got["forget_random_only"] != true {
		t.Fatalf("defaults: %d %v", code, got)
	}
	if code := h.do("PUT", "/api/map-settings", map[string]any{"offline_visible_hours": 24, "forget_after_days": 30}, &got); code != http.StatusOK ||
		got["offline_visible_hours"] != 24.0 || got["forget_after_days"] != 30.0 || got["forget_random_only"] != true {
		t.Fatalf("set: %d %v", code, got)
	}
	for _, bad := range []map[string]any{
		{"offline_visible_hours": 5},
		{"forget_after_days": 366},
		{"forget_after_days": -1},
		{"offline_visible_hours": 168, "forget_after_days": 1000},
	} {
		if code := h.do("PUT", "/api/map-settings", bad, nil); code != http.StatusBadRequest {
			t.Fatalf("%v: %d", bad, code)
		}
	}
	if h.do("PUT", "/api/map-settings", map[string]any{"forget_random_only": false}, &got); got["forget_random_only"] != false ||
		got["offline_visible_hours"] != 24.0 || got["forget_after_days"] != 30.0 {
		t.Fatalf("partial, after refused ones: %v", got)
	}
}
