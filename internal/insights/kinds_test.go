package insights

import (
	"errors"
	"slices"
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

func TestDisabledRulesAreNeverRaised(t *testing.T) {
	ap := topology.Node{ID: "dev:ap", Kind: topology.KindDevice, Role: "ap", Label: "AP", Online: true, Device: &model.Device{}}
	sw := topology.Node{ID: "dev:sw", Kind: topology.KindDevice, Role: "switch", Label: "SW", Online: true, Device: &model.Device{}}
	phone := topology.Node{ID: "mac:01", Kind: topology.KindClient, Label: "Phone", Online: true, ParentID: "dev:ap", SignalDBM: model.Ptr(int64(-85))}
	topo := topology.Topology{
		Nodes: []topology.Node{sw, ap, phone},
		Edges: []topology.Edge{{ID: "e", Source: "dev:sw", Target: "dev:ap", SourcePort: "1", SpeedMbps: 100, Kind: topology.EdgeLLDP}},
	}
	got := byRule(Evaluate(Input{Topology: topo}))
	if len(got["weak_wifi"]) != 1 || len(got["slow_uplink"]) != 1 {
		t.Fatalf("enabled: %+v", got)
	}
	th := DefaultThresholds()
	th.DisabledRules = []string{"weak_wifi"}
	got = byRule(Evaluate(Input{Topology: topo, Thresholds: &th}))
	if len(got["weak_wifi"]) != 0 || len(got["slow_uplink"]) != 1 {
		t.Fatalf("weak_wifi off: %+v", got)
	}
}

func TestKinds(t *testing.T) {
	kinds := Kinds()
	if !slices.IsSorted(kinds) || len(slices.Compact(slices.Clone(kinds))) != len(kinds) {
		t.Fatalf("not sorted or repeated: %v", kinds)
	}
	// A rule that raises other types is listed by them, not by its name.
	for _, k := range []string{"wan_down", "wan_degraded", "port_forward", "upnp_forward", "weak_wifi", "fast_ethernet", "loop"} {
		if !IsKind(k) {
			t.Errorf("%s missing from %v", k, kinds)
		}
	}
	if IsKind("wan_status") || IsKind("nope") {
		t.Errorf("wan_status or nope listed: %v", kinds)
	}
	// Every other rule is a type of its own.
	for name := range Rules {
		if _, ok := raises[name]; !ok && !IsKind(name) {
			t.Errorf("rule %s missing", name)
		}
	}
}

func TestDisabledRulesValidateAndClean(t *testing.T) {
	th := DefaultThresholds()
	th.DisabledRules = []string{"weak_wifi", "nope"}
	var te *ThresholdError
	if err := th.Validate(); !errors.As(err, &te) || te.Field != "disabled_rules" || te.Code != "choice" {
		t.Fatalf("unknown type: %v", err)
	}
	th.DisabledRules = []string{"weak_wifi", "fast_ethernet", "nope", "weak_wifi"}
	th.CleanDisabled()
	if !slices.Equal(th.DisabledRules, []string{"fast_ethernet", "weak_wifi"}) {
		t.Fatalf("cleaned: %v", th.DisabledRules)
	}
	if err := th.Validate(); err != nil {
		t.Fatalf("known types: %v", err)
	}
	if !th.Disabled("weak_wifi") || th.Disabled("slow_uplink") {
		t.Fatalf("disabled: %v", th.DisabledRules)
	}
	th.DisabledRules = nil
	if th.CleanDisabled(); th.DisabledRules == nil {
		t.Fatal("an empty list must be [] in JSON, not null")
	}
}
