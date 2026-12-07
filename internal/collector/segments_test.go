package collector

import (
	"testing"

	"github.com/riccardoalv/omini/internal/topology"
)

// segmentNet: a switch "sw" with a segment on port8 holding the given
// children, each with the given type.
func segmentNet(types map[string]string) topology.Topology {
	seg := "seg:sw:port8"
	topo := topology.Topology{
		Nodes: []topology.Node{
			{ID: "sw", Kind: topology.KindDevice},
			{ID: seg, Kind: topology.KindSegment, Label: "Unmanaged segment", ParentID: "sw", Port: "port8", MACCount: len(types)},
		},
		Edges: []topology.Edge{{ID: "e:sw|" + seg, Source: "sw", Target: seg, SourcePort: "port8", Kind: topology.EdgeFDB, SpeedMbps: 1000}},
	}
	for id, typ := range types {
		topo.Nodes = append(topo.Nodes, topology.Node{ID: id, Kind: topology.KindClient, Type: typ, ParentID: seg})
		topo.Edges = append(topo.Edges, topology.Edge{ID: "e:" + seg + "|" + id, Source: seg, Target: id, Kind: topology.EdgeInferred})
	}
	return topo
}

func findNode(topo topology.Topology, id string) *topology.Node {
	for i := range topo.Nodes {
		if topo.Nodes[i].ID == id {
			return &topo.Nodes[i]
		}
	}
	return nil
}

// One switch among a segment's devices is the segment: it takes the
// segment's place and the others hang below it.
func TestSegmentBecomesItsSwitch(t *testing.T) {
	topo := segmentNet(map[string]string{"tplink": "switch", "printer": "printer", "ha": "server"})
	absorbSegments(&topo)

	if findNode(topo, "seg:sw:port8") != nil {
		t.Fatal("the segment is still on the map")
	}
	tp := findNode(topo, "tplink")
	if tp == nil || tp.ParentID != "sw" || tp.Port != "port8" || tp.Kind != topology.KindUnmanaged {
		t.Fatalf("switch: %+v, want under sw on port8, unmanaged", tp)
	}
	for _, id := range []string{"printer", "ha"} {
		if n := findNode(topo, id); n.ParentID != "tplink" {
			t.Errorf("%s parent = %q, want tplink", id, n.ParentID)
		}
		if got := parentEdges(topo, id); len(got) != 1 || got[0] != "tplink" {
			t.Errorf("%s edges from %v, want [tplink]", id, got)
		}
	}
	up := parentEdges(topo, "tplink")
	if len(up) != 1 || up[0] != "sw" {
		t.Fatalf("switch edges from %v, want [sw]", up)
	}
	for _, e := range topo.Edges {
		if e.Target == "tplink" && (e.SourcePort != "port8" || e.SpeedMbps != 1000 || e.Kind != topology.EdgeFDB) {
			t.Errorf("uplink %+v lost the port's data", e)
		}
		if e.Source == "seg:sw:port8" || e.Target == "seg:sw:port8" {
			t.Errorf("edge %s still points at the segment", e.ID)
		}
	}
}

// No switch, or two of them (which one is the segment?): the segment stays.
func TestSegmentKeptWithoutOneSwitch(t *testing.T) {
	for name, types := range map[string]map[string]string{
		"none": {"printer": "printer", "ha": "server"},
		"two":  {"a": "switch", "b": "switch", "printer": "printer"},
	} {
		topo := segmentNet(types)
		absorbSegments(&topo)
		if findNode(topo, "seg:sw:port8") == nil {
			t.Errorf("%s: the segment was removed", name)
		}
	}
}
