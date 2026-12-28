package insights

import (
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// A switch with a slow link to an access point, an app on a NAS whose disk
// is full, and a phone with a weak signal on the access point.
func muteTopology() topology.Topology {
	full := []model.Storage{{Mount: "/", TotalBytes: model.Ptr(uint64(100)), UsedBytes: model.Ptr(uint64(95))}}
	return topology.Topology{
		Nodes: []topology.Node{
			{ID: "dev:sw", Kind: topology.KindDevice, Role: "switch", Label: "SW", Online: true, Device: &model.Device{}},
			{ID: "dev:ap", Kind: topology.KindDevice, Role: "ap", Label: "AP", Online: true, Device: &model.Device{}},
			{ID: "dev:nas", Kind: topology.KindDevice, Label: "NAS", Online: true, Device: &model.Device{Storage: full}},
			{ID: "app:jelly", Kind: topology.KindApp, Label: "Jellyfin", ParentID: "dev:nas", Online: true},
			{ID: "mac:01", Kind: topology.KindClient, Label: "Phone", Online: true, ParentID: "dev:ap", SignalDBM: model.Ptr(int64(-85))},
		},
		Edges: []topology.Edge{{ID: "e", Source: "dev:sw", Target: "dev:ap", SourcePort: "p1", SpeedMbps: 100, Kind: topology.EdgeLLDP}},
	}
}

func TestMutedDevicesAreSilenced(t *testing.T) {
	topo := muteTopology()
	all := byRule(Evaluate(Input{Topology: topo}))
	if len(all["slow_uplink"]) != 1 || all["slow_uplink"][0].NodeID != "dev:ap" || len(all["weak_wifi"]) != 1 || len(all["disk_full"]) != 1 {
		t.Fatalf("unmuted: %+v", all)
	}

	// The access point: its own alerts go, its clients' stay (they are
	// devices of their own).
	raised, silenced := EvaluateSplit(Input{Topology: topo, Muted: map[string]bool{"dev:ap": true}})
	got := byRule(raised)
	if len(got["slow_uplink"]) != 0 || len(got["weak_wifi"]) != 1 || len(got["disk_full"]) != 1 {
		t.Fatalf("AP muted: %+v", got)
	}
	if len(silenced) != 1 || silenced[0].Rule != "slow_uplink" {
		t.Fatalf("silenced: %+v", silenced)
	}

	// The switch: the slow link is on its port, so it goes too.
	got = byRule(Evaluate(Input{Topology: topo, Muted: map[string]bool{"dev:sw": true}}))
	if len(got["slow_uplink"]) != 0 || len(got["disk_full"]) != 1 {
		t.Fatalf("switch muted: %+v", got)
	}

	in := Input{Topology: topo, Muted: map[string]bool{"dev:nas": true}}
	if got := byRule(Evaluate(in)); len(got["disk_full"]) != 0 || len(got["slow_uplink"]) != 1 {
		t.Fatalf("NAS muted: %+v", got)
	}
	// An app is part of the device it runs on; another device is not.
	if !in.Silenced("insecure_service", "app:jelly") || !in.Silenced("device_offline", "dev:nas") ||
		in.Silenced("device_offline", "dev:sw") || in.Silenced("integration_failed", "") {
		t.Fatal("Silenced")
	}
	th := DefaultThresholds()
	th.DisabledRules = []string{"device_offline"}
	if !(Input{Topology: topo, Thresholds: &th}).Silenced("device_offline", "dev:sw") {
		t.Fatal("a type turned off is silenced")
	}
}
