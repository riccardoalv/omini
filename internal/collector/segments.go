package collector

import (
	"slices"
	"time"

	"github.com/riccardoalv/omini/internal/store"
	"github.com/riccardoalv/omini/internal/topology"
)

// absorbSegments draws an unmanaged segment as its switch when the switch is
// known: when exactly one of the online devices behind the port is classified
// (or set by the user) as a switch, that device takes the segment's place on
// its parent's port and the others hang below it. With no switch, or with
// several (which one is the segment?), the segment stays. Runs after the
// inventory is applied, so the user's type wins over the classifier's; an
// offline device the inventory put back never takes a segment's place. It
// returns the segments it removed, each with the switch that replaced it.
func absorbSegments(topo *topology.Topology) map[string]string {
	children := map[string][]int{}
	for i := range topo.Nodes {
		if p := topo.Nodes[i].ParentID; p != "" {
			children[p] = append(children[p], i)
		}
	}
	gone := map[string]string{} // segment id -> the switch that replaced it
	for i := range topo.Nodes {
		seg := &topo.Nodes[i]
		if seg.Kind != topology.KindSegment {
			continue
		}
		if sw := segmentSwitch(topo, children[seg.ID]); sw >= 0 {
			takeSegmentPlace(topo, seg, &topo.Nodes[sw], children[seg.ID])
			gone[seg.ID] = topo.Nodes[sw].ID
		}
	}
	if len(gone) == 0 {
		return nil
	}
	rewireSegmentEdges(topo, gone)
	nodes := topo.Nodes[:0]
	for _, n := range topo.Nodes {
		if _, ok := gone[n.ID]; !ok {
			nodes = append(nodes, n)
		}
	}
	topo.Nodes = nodes
	return gone
}

// segmentSwitch returns the index of the one online switch among a segment's
// devices, or -1 when there is none or more than one.
func segmentSwitch(topo *topology.Topology, members []int) int {
	found := -1
	for _, i := range members {
		if n := &topo.Nodes[i]; n.Type != "switch" || !n.Online {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = i
	}
	return found
}

// takeSegmentPlace moves the switch onto the segment's port and hangs the
// segment's other devices below it. The switch keeps the count of MACs seen
// behind the port.
func takeSegmentPlace(topo *topology.Topology, seg, sw *topology.Node, members []int) {
	sw.ParentID, sw.Port, sw.MACCount = seg.ParentID, seg.Port, seg.MACCount
	if sw.Kind == topology.KindClient {
		sw.Kind = topology.KindUnmanaged
	}
	for _, i := range members {
		if n := &topo.Nodes[i]; n.ID != sw.ID {
			n.ParentID, n.Port = sw.ID, ""
		}
	}
}

// rewireSegmentEdges points the edges of absorbed segments at their switch:
// the parent's link keeps its port, kind and speed; the link between the
// segment and the switch goes.
func rewireSegmentEdges(topo *topology.Topology, gone map[string]string) {
	edges := topo.Edges[:0]
	for _, e := range topo.Edges {
		sw, fromSeg := gone[e.Source]
		if fromSeg && e.Target == sw {
			continue
		}
		s, toSeg := gone[e.Target]
		if fromSeg {
			e.Source = sw
		}
		if toSeg {
			e.Target = s
		}
		if fromSeg || toSeg {
			e.ID = "e:" + e.Source + "|" + e.Target
		}
		edges = append(edges, e)
	}
	topo.Edges = edges
}

// absorbedInventory records absorbed segments as the map draws them: the
// segment is not seen, its switch is an unmanaged device on the segment's
// port, and the segment's devices hang below the switch.
func absorbedInventory(seen []store.InventoryEntry, topo topology.Topology, gone map[string]string) []store.InventoryEntry {
	if len(gone) == 0 {
		return seen
	}
	switches := map[string]bool{}
	for _, sw := range gone {
		switches[sw] = true
	}
	byID := make(map[string]*topology.Node, len(topo.Nodes))
	for i := range topo.Nodes {
		byID[topo.Nodes[i].ID] = &topo.Nodes[i]
	}
	out := seen[:0]
	for _, e := range seen {
		if _, seg := gone[e.ID]; seg {
			continue
		}
		_, member := gone[e.ParentID]
		if n := byID[e.ID]; n != nil && (switches[e.ID] || member) {
			e.Kind, e.ParentID, e.Port = string(n.Kind), n.ParentID, n.Port
		}
		out = append(out, e)
	}
	return out
}

// seenNow is the last round's inventory with the entries present now seen
// now, as recording them will leave them: what reads it before they are
// recorded (forgetting clients gone for long, offline clients) must not take
// a device that is back for one still gone.
func seenNow(inventory, seen []store.InventoryEntry, now time.Time) []store.InventoryEntry {
	here := make(map[string]bool, len(seen))
	for _, e := range seen {
		here[e.ID] = true
	}
	out := slices.Clone(inventory)
	for i := range out {
		if here[out[i].ID] {
			out[i].LastSeen = now
		}
	}
	return out
}
