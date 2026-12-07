package collector

import "github.com/riccardoalv/omini/internal/topology"

// absorbSegments draws an unmanaged segment as its switch when the switch is
// known: when exactly one of the devices behind the port is classified (or set
// by the user) as a switch, that device takes the segment's place on its
// parent's port and the others hang below it. With no switch, or with several
// (which one is the segment?), the segment stays. Runs after the inventory is
// applied, so the user's type wins over the classifier's.
func absorbSegments(topo *topology.Topology) {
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
		return
	}
	rewireSegmentEdges(topo, gone)
	nodes := topo.Nodes[:0]
	for _, n := range topo.Nodes {
		if _, ok := gone[n.ID]; !ok {
			nodes = append(nodes, n)
		}
	}
	topo.Nodes = nodes
}

// segmentSwitch returns the index of the one switch among a segment's
// devices, or -1 when there is none or more than one.
func segmentSwitch(topo *topology.Topology, members []int) int {
	found := -1
	for _, i := range members {
		if topo.Nodes[i].Type != "switch" {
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
// segment's other devices below it.
func takeSegmentPlace(topo *topology.Topology, seg, sw *topology.Node, members []int) {
	sw.ParentID, sw.Port = seg.ParentID, seg.Port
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
