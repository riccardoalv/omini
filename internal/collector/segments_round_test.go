package collector_test

import (
	"context"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/store"
	"github.com/riccardoalv/omini/internal/topology"
)

// The user says one of a segment's devices is a switch: on the next round
// the map draws the segment as that switch, and the inventory records the
// same (the switch on the segment's port, the others below it, the segment
// no longer seen).
func TestSegmentDrawnAsItsSwitchInTheInventory(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.addIntegration(t, "demo", integration.Config{})
	s := e.collect(t)

	var seg topology.Node
	var members []string
	for _, n := range s.Topology.Nodes {
		if n.Kind == topology.KindSegment && seg.ID == "" {
			seg = n
		}
	}
	for _, n := range s.Topology.Nodes {
		if seg.ID != "" && n.ParentID == seg.ID {
			members = append(members, n.ID)
		}
	}
	if len(members) < 2 {
		t.Fatalf("the demo has no segment with devices: %+v", seg)
	}
	sw := members[0]
	if _, err := e.st.UpdateInventory(ctx, sw, store.InventoryUpdate{DeviceType: model.Ptr("switch")}); err != nil {
		t.Fatal(err)
	}
	e.clock = e.clock.Add(time.Minute)
	s = e.collect(t)

	if _, ok := node(s, seg.ID); ok {
		t.Fatal("the segment is still on the map")
	}
	if n, _ := node(s, sw); n.Kind != topology.KindUnmanaged || n.ParentID != seg.ParentID || n.Port != seg.Port {
		t.Fatalf("switch on the map: %+v", n)
	}
	inv, err := e.st.ListInventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]store.InventoryEntry{}
	for _, x := range inv {
		byID[x.ID] = x
	}
	if x := byID[sw]; x.Kind != string(topology.KindUnmanaged) || x.ParentID != seg.ParentID || x.Port != seg.Port {
		t.Fatalf("switch in the inventory: %+v", x)
	}
	for _, id := range members[1:] {
		if x := byID[id]; x.ParentID != sw {
			t.Fatalf("%s in the inventory hangs from %q, want %q", id, x.ParentID, sw)
		}
	}
	if x := byID[seg.ID]; !x.LastSeen.Before(e.clock) {
		t.Fatalf("the segment was recorded as seen this round: %+v", x)
	}
}
