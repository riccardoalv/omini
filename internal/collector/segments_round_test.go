package collector_test

import (
	"context"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/collector"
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

// The inventory is recorded late in the round (once segments are drawn as
// their switch): a client back after longer than the forget period is not
// taken for one still gone, forgotten and recorded again as new.
func TestClientBackAfterLongIsNotForgotten(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.addIntegration(t, "fake", integration.Config{})
	const phone = model.MACAddress("da:a1:19:00:00:01") // private: forgettable
	sw := model.Device{Key: "aa:00:00:00:00:01", Name: "sw", Fdb: []model.FdbEntry{{MAC: phone, Port: "ge1"}}}
	e.fake.set([]model.Device{sw}, nil)
	e.collect(t)
	first := inventoryEntry(t, e.st, "mac:"+string(phone)).FirstSeen
	if _, err := e.coll.SetRetention(ctx, collector.RetentionUpdate{ForgetAfterDays: intp(1)}); err != nil {
		t.Fatal(err)
	}

	gone := sw
	gone.Fdb = nil
	e.fake.set([]model.Device{gone}, nil)
	e.clock = e.clock.Add(23 * time.Hour)
	e.collect(t)
	e.fake.set([]model.Device{sw}, nil) // back, 25 hours after it was last seen
	e.clock = e.clock.Add(2 * time.Hour)
	e.collect(t)
	if got := inventoryEntry(t, e.st, "mac:"+string(phone)); !got.FirstSeen.Equal(first) || !got.LastSeen.Equal(e.clock) {
		t.Fatalf("the client back was forgotten and recorded again: %+v (first seen %v)", got, first)
	}
}

func inventoryEntry(t *testing.T, st *store.Store, id string) store.InventoryEntry {
	t.Helper()
	inv, err := st.ListInventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range inv {
		if x.ID == id {
			return x
		}
	}
	t.Fatalf("%s is not in the inventory", id)
	return store.InventoryEntry{}
}
