package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/store"
)

func TestMuteAndUnmuteADevice(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	ctx := context.Background()
	if err := h.store.MarkSeen(ctx, []store.InventoryEntry{{ID: "dev:nas", Kind: "device", Label: "NAS"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var list []store.Mute
	if code := h.do("GET", "/api/mutes", nil, &list); code != http.StatusOK || list == nil || len(list) != 0 {
		t.Fatalf("none: %d %+v", code, list)
	}
	for _, c := range []struct {
		node string
		body any
		code int
	}{
		{"dev:nas", map[string]string{"duration": "2h"}, http.StatusBadRequest},
		{"dev:nas", map[string]string{}, http.StatusBadRequest},
		{"dev:nas", map[string]int{"duration": 60}, http.StatusBadRequest},
		{"dev:nope", map[string]string{"duration": "1h"}, http.StatusNotFound},
	} {
		if code := h.do("PUT", "/api/nodes/"+c.node+"/mute", c.body, nil); code != c.code {
			t.Errorf("%s %v: %d", c.node, c.body, code)
		}
	}

	var m store.Mute
	before := time.Now()
	if code := h.do("PUT", "/api/nodes/dev:nas/mute", map[string]string{"duration": "8h"}, &m); code != http.StatusOK ||
		m.NodeID != "dev:nas" || m.Until == nil || m.Until.Before(before.Add(8*time.Hour-time.Second)) || m.Until.After(time.Now().Add(8*time.Hour+time.Second)) {
		t.Fatalf("8h: %d %+v", code, m)
	}
	var forever store.Mute
	if code := h.do("PUT", "/api/nodes/dev:nas/mute", map[string]string{"duration": "forever"}, &forever); code != http.StatusOK || forever.Until != nil {
		t.Fatalf("forever: %d %+v", code, forever)
	}
	if h.do("GET", "/api/mutes", nil, &list); len(list) != 1 || list[0].NodeID != "dev:nas" || list[0].Until != nil {
		t.Fatalf("list: %+v", list)
	}
	// The map gets them with the topology.
	var topo struct {
		Mutes []store.Mute `json:"mutes"`
	}
	if h.do("GET", "/api/topology", nil, &topo); len(topo.Mutes) != 1 || topo.Mutes[0].NodeID != "dev:nas" {
		t.Fatalf("topology: %+v", topo)
	}

	if code := h.do("DELETE", "/api/nodes/dev:nas/mute", nil, nil); code != http.StatusNoContent {
		t.Fatalf("unmute: %d", code)
	}
	if code := h.do("DELETE", "/api/nodes/dev:nas/mute", nil, nil); code != http.StatusNotFound {
		t.Fatalf("unmute twice: %d", code)
	}
	if h.do("GET", "/api/mutes", nil, &list); len(list) != 0 {
		t.Fatalf("after unmuting: %+v", list)
	}
}
