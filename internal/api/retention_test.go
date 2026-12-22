package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/store"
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

func TestMapSettingsDryRunListsWhatWouldBeForgottenAndSavesNothing(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	ctx := context.Background()
	now := time.Now()
	if err := h.store.MarkSeen(ctx, []store.InventoryEntry{
		{ID: "mac:da:a1:19:00:00:01", Kind: "client", Label: "phone", MAC: "da:a1:19:00:00:01"},
		{ID: "mac:f0:18:98:00:00:02", Kind: "client", Label: "laptop", MAC: "f0:18:98:00:00:02"},
		{ID: "mac:52:54:00:00:00:03", Kind: "client", Label: "vm", MAC: "52:54:00:00:00:03"},
	}, now.Add(-10*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var got struct {
		ForgetAfterDays  int  `json:"forget_after_days"`
		ForgetRandomOnly bool `json:"forget_random_only"`
		WouldForget      []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"would_forget"`
	}
	if code := h.do("PUT", "/api/map-settings?dry_run=1", map[string]any{"forget_after_days": 7}, &got); code != http.StatusOK ||
		got.ForgetAfterDays != 7 || len(got.WouldForget) != 1 || got.WouldForget[0].Label != "phone" {
		t.Fatalf("dry run, private MACs: %d %+v", code, got)
	}
	if code := h.do("PUT", "/api/map-settings?dry_run=1", map[string]any{"forget_after_days": 7, "forget_random_only": false}, &got); code != http.StatusOK ||
		len(got.WouldForget) != 2 { // never the virtual machine
		t.Fatalf("dry run, any MAC: %d %+v", code, got)
	}
	if code := h.do("PUT", "/api/map-settings?dry_run=1", map[string]any{"forget_after_days": 400}, nil); code != http.StatusBadRequest {
		t.Fatalf("dry run validates: %d", code)
	}
	var saved map[string]any
	if h.do("GET", "/api/map-settings", nil, &saved); saved["forget_after_days"] != 0.0 || saved["forget_random_only"] != true {
		t.Fatalf("a dry run saved: %v", saved)
	}
	inv, _ := h.store.ListInventory(ctx)
	if len(inv) != 3 {
		t.Fatalf("a dry run forgot: %v", inv)
	}
}
