package api_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/store"
)

func TestDismissAllAlerts(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	ctx := context.Background()
	now := time.Now()
	if _, err := h.store.SyncAlerts(ctx, []store.Alert{
		{Key: "weak_wifi|a", Rule: "weak_wifi", Severity: "warning", Params: map[string]any{}},
		{Key: "weak_wifi|b", Rule: "weak_wifi", Severity: "warning", Params: map[string]any{}},
		{Key: "fast_ethernet|c", Rule: "fast_ethernet", Severity: "info", Params: map[string]any{}},
		{Key: "device_offline|d", Rule: "device_offline", Severity: "critical", Params: map[string]any{}},
		{Key: "gone|e", Rule: "update_pending", Severity: "info", Params: map[string]any{}},
	}, now); err != nil {
		t.Fatal(err)
	}
	// One is resolved: it stays as it was.
	if _, err := h.store.SyncAlerts(ctx, []store.Alert{
		{Key: "weak_wifi|a", Rule: "weak_wifi", Severity: "warning", Params: map[string]any{}},
		{Key: "weak_wifi|b", Rule: "weak_wifi", Severity: "warning", Params: map[string]any{}},
		{Key: "fast_ethernet|c", Rule: "fast_ethernet", Severity: "info", Params: map[string]any{}},
		{Key: "device_offline|d", Rule: "device_offline", Severity: "critical", Params: map[string]any{}},
	}, now); err != nil {
		t.Fatal(err)
	}
	dismissed := func() map[string]bool {
		var list []store.Alert
		h.do("GET", "/api/alerts?resolved_hours=1", nil, &list)
		out := map[string]bool{}
		for _, a := range list {
			out[a.Key] = a.Dismissed
		}
		return out
	}
	var n struct{ Dismissed int }
	// The list filtered to warnings: only those.
	if code := h.do("POST", "/api/alerts/dismiss", map[string]string{"severity": "warning"}, &n); code != http.StatusOK || n.Dismissed != 2 {
		t.Fatalf("warnings: %d %+v", code, n)
	}
	if d := dismissed(); !d["weak_wifi|a"] || !d["weak_wifi|b"] || d["fast_ethernet|c"] || d["device_offline|d"] {
		t.Fatalf("after warnings: %+v", d)
	}
	// No filter: every open alert not dismissed yet.
	if code := h.do("POST", "/api/alerts/dismiss", map[string]string{}, &n); code != http.StatusOK || n.Dismissed != 2 {
		t.Fatalf("all: %d %+v", code, n)
	}
	if d := dismissed(); !d["fast_ethernet|c"] || !d["device_offline|d"] || d["gone|e"] {
		t.Fatalf("after all: %+v", d)
	}
	if code := h.do("POST", "/api/alerts/dismiss", map[string]string{"severity": "urgent"}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad severity: %d", code)
	}
	// Reversible one by one, as before.
	var list []store.Alert
	h.do("GET", "/api/alerts", nil, &list)
	if code := h.do("POST", fmt.Sprintf("/api/alerts/%d/dismiss", list[0].ID), map[string]bool{"dismissed": false}, nil); code != http.StatusNoContent {
		t.Fatalf("undismiss: %d", code)
	}
}

func TestAlertsPresenceAndHistory(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	ctx := context.Background()
	now := time.Now()

	if _, err := h.store.SyncAlerts(ctx, []store.Alert{
		{Key: "high_cpu|dev:fw", Rule: "high_cpu", Severity: "warning", NodeID: "dev:fw", Params: map[string]any{"pct": 91.0}},
	}, now); err != nil {
		t.Fatal(err)
	}
	var alerts []store.Alert
	if code := h.do("GET", "/api/alerts", nil, &alerts); code != 200 || len(alerts) != 1 || alerts[0].Params["pct"] != 91.0 {
		t.Fatalf("alerts: %d %+v", code, alerts)
	}
	if code := h.do("POST", fmt.Sprintf("/api/alerts/%d/dismiss", alerts[0].ID), map[string]bool{"dismissed": true}, nil); code != http.StatusNoContent {
		t.Fatalf("dismiss: %d", code)
	}
	if code := h.do("POST", "/api/alerts/999/dismiss", map[string]bool{"dismissed": true}, nil); code != http.StatusNotFound {
		t.Fatalf("dismiss missing: %d", code)
	}
	_, _ = h.store.SyncAlerts(ctx, nil, now) // resolved
	if h.do("GET", "/api/alerts", nil, &alerts); len(alerts) != 0 {
		t.Fatalf("open alerts after resolve: %+v", alerts)
	}
	if h.do("GET", "/api/alerts?resolved_hours=24", nil, &alerts); len(alerts) != 1 || alerts[0].ResolvedAt == nil || !alerts[0].Dismissed {
		t.Fatalf("resolved alerts: %+v", alerts)
	}
	if code := h.do("GET", "/api/alerts?resolved_hours=0", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("bad hours: %d", code)
	}

	_ = h.store.AddPresence(ctx, []store.PresenceEvent{
		{NodeID: "mac:aa", Kind: "join", At: now.Add(-time.Hour), First: true},
		{NodeID: "mac:bb", Kind: "join", At: now},
	}, now)
	var events []store.PresenceEvent
	if code := h.do("GET", "/api/presence?node=mac:aa", nil, &events); code != 200 || len(events) != 1 || !events[0].First {
		t.Fatalf("presence: %d %+v", code, events)
	}
	if h.do("GET", "/api/presence?limit=1", nil, &events); len(events) != 1 || events[0].NodeID != "mac:bb" {
		t.Fatalf("presence page: %+v", events)
	}
	if code := h.do("GET", "/api/presence?limit=9999", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("bad limit: %d", code)
	}

	_ = h.store.RecordTraffic(ctx, []store.TrafficSample{{NodeID: "dev:fw", Iface: "igc0", RxBps: 5, TxBps: 7}}, now)
	var points []store.TrafficPoint
	if code := h.do("GET", "/api/history?node=dev:fw&iface=igc0", nil, &points); code != 200 || len(points) != 1 || points[0].TxBps != 7 {
		t.Fatalf("history: %d %+v", code, points)
	}
	if code := h.do("GET", "/api/history?iface=igc0", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("history without node: %d", code)
	}
	if code := h.do("GET", "/api/history?node=dev:fw&hours=99999", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("history hours: %d", code)
	}
}

func TestFlowsView(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	if err := h.store.SaveFlows(context.Background(), time.Now(), []store.FlowRow{
		{A: "192.168.1.10", B: "192.168.1.20", Proto: 6, Port: 445, BytesAB: 100, BytesBA: 900, Packets: 5},
	}); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Conversations []struct {
			A, B    string
			BytesBA uint64 `json:"bytes_ba"`
		} `json:"conversations"`
		Listening bool `json:"listening"`
	}
	if code := h.do("GET", "/api/flows?minutes=30", nil, &res); code != 200 || len(res.Conversations) != 1 || res.Conversations[0].BytesBA != 900 || res.Listening {
		t.Fatalf("flows: %d %+v", code, res)
	}
	if h.do("GET", "/api/flows?ip=10.0.0.1", nil, &res); len(res.Conversations) != 0 {
		t.Fatalf("other ip: %+v", res)
	}
	if code := h.do("GET", "/api/flows?minutes=0", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("bad minutes: %d", code)
	}
}
