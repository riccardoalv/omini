package insights

import (
	"errors"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// errorsTopology is an access point with two radios and a wired uplink, and
// the errors each counted in a round of interval seconds.
func errorsTopology(interval float64, wifi24, wifi5, ether uint64) topology.Topology {
	wireless := iface(model.InterfaceTypeWireless)
	ap := topology.Node{
		ID: "dev:ap", Kind: topology.KindDevice, Role: "ap", Label: "Office", Online: true,
		Device: &model.Device{Interfaces: []model.Interface{
			{Name: "2.4 Ghz", Type: wireless},
			{Name: "5 Ghz", Type: wireless},
			{Name: "ether1", Type: iface(model.InterfaceTypeEthernet)},
		}},
		Traffic: map[string]topology.Rate{
			"2.4 Ghz": {RxErrors: wifi24, IntervalS: interval},
			"5 Ghz":   {RxErrors: wifi5, IntervalS: interval},
			"ether1":  {RxErrors: ether, TxErrors: 0, IntervalS: interval},
		},
	}
	return topology.Topology{Nodes: []topology.Node{ap}}
}

func erroring(in Input) map[string]Insight {
	out := map[string]Insight{}
	for _, f := range byRule(Evaluate(in))["interface_errors"] {
		out[f.Params["iface"].(string)] = f
	}
	return out
}

func TestInterfaceErrorsIgnoreRoutineWifiNoise(t *testing.T) {
	// What a busy home radio counts every round (the old rule alerted on each),
	// and one stray error on the cable: no alert.
	got := erroring(Input{Topology: errorsTopology(60, 5, 2, 1)})
	if len(got) != 0 {
		t.Fatalf("routine errors alerted: %+v", got)
	}
}

func TestInterfaceErrorsTellABurst(t *testing.T) {
	// A bad cable (0.4 errors a second) and a radio in trouble (5 a second),
	// over a 2-minute round.
	got := erroring(Input{Topology: errorsTopology(120, 600, 4, 48)})
	if len(got) != 2 {
		t.Fatalf("want ether1 and 2.4 Ghz, got %+v", got)
	}
	e := got["ether1"]
	if e.Severity != Warning || e.Params["per_min"] != 24.0 || e.Params["limit"] != WiredErrorsPerMin || e.Params["rx_errors"] != uint64(48) {
		t.Fatalf("ether1: %+v", e)
	}
	if e.Params["radio"] != false {
		t.Fatalf("ether1 is no radio: %+v", e)
	}
	if w := got["2.4 Ghz"]; w.Params["per_min"] != 300.0 || w.Params["limit"] != WifiErrorsPerMin || w.Params["radio"] != true {
		t.Fatalf("2.4 Ghz: %+v", w)
	}
}

func TestInterfaceErrorsFollowTheUserThresholds(t *testing.T) {
	th := DefaultThresholds()
	th.WiredErrorsPerMin = 1 // every error on a cable
	th.WifiErrorsPerMin = 0  // never on a radio
	got := erroring(Input{Topology: errorsTopology(60, 100_000, 100_000, 1), Thresholds: &th})
	if len(got) != 1 || got["ether1"].Params["per_min"] != 1.0 {
		t.Fatalf("got %+v", got)
	}
	// A rate measured without its interval counts as one minute's.
	if got := erroring(Input{Topology: errorsTopology(0, 0, 0, 11)}); len(got) != 1 {
		t.Fatalf("no interval: %+v", got)
	}
	// A tiny interval (the collector judges none shorter than half a round):
	// one error in a second is no 60 a minute.
	if got := erroring(Input{Topology: errorsTopology(1, 0, 0, 1)}); len(got) != 0 {
		t.Fatalf("tiny interval: %+v", got)
	}
}

func TestInterfaceErrorsAtShortRounds(t *testing.T) {
	// 15 s rounds: 6 errors on the cable in a round are 24 a minute, not 6.
	got := erroring(Input{Topology: errorsTopology(15, 0, 0, 6)})
	if len(got) != 1 || got["ether1"].Params["per_min"] != 24.0 {
		t.Fatalf("15 s round: %+v", got)
	}
	// And 2 errors in a 15 s round are 8 a minute: below the default 10.
	if got := erroring(Input{Topology: errorsTopology(15, 0, 0, 2)}); len(got) != 0 {
		t.Fatalf("2 in 15 s: %+v", got)
	}
}

func TestThresholdsMoveTheOtherRules(t *testing.T) {
	dev := topology.Node{
		ID: "dev:nas", Kind: topology.KindDevice, Label: "NAS", Online: true,
		Device: &model.Device{
			CPUPct:       model.Ptr(70.0),
			Storage:      []model.Storage{{Mount: "/", TotalBytes: model.Ptr(uint64(100)), UsedBytes: model.Ptr(uint64(75))}},
			Temperatures: []model.Temperature{{Sensor: "CPU", Celsius: 65, Kind: kind(model.TemperatureKindCPU)}},
		},
	}
	sw := topology.Node{ID: "dev:sw", Kind: topology.KindDevice, Role: "switch", Label: "SW", Online: true, Device: &model.Device{}}
	ap := topology.Node{ID: "dev:ap", Kind: topology.KindDevice, Role: "ap", Label: "AP", Online: true, Device: &model.Device{}}
	phone := topology.Node{ID: "mac:01", Kind: topology.KindClient, Label: "Phone", Online: true, ParentID: "dev:ap", SignalDBM: model.Ptr(int64(-72))}
	topo := topology.Topology{
		Nodes: []topology.Node{dev, sw, ap, phone},
		Edges: []topology.Edge{{ID: "e", Source: "dev:sw", Target: "dev:ap", SourcePort: "1", SpeedMbps: 1000, Kind: topology.EdgeLLDP}},
	}
	rules := []string{"disk_full", "high_cpu", "hot_cpu", "weak_wifi", "slow_uplink"}
	got := byRule(Evaluate(Input{Topology: topo}))
	for _, r := range rules {
		if len(got[r]) != 0 {
			t.Fatalf("defaults: %s fired: %+v", r, got[r])
		}
	}
	th := Thresholds{
		WiredErrorsPerMin: 10, WifiErrorsPerMin: 120, WeakSignalDBM: -70,
		DiskWarnPct: 70, DiskCritPct: 75, CPUWarnPct: 60, CPUCritPct: 90,
		CPUTempWarnC: 50, CPUTempCritC: 60, SlowUplinkMbps: 2500,
	}
	now := time.Now()
	busy := History{HighCPU: map[string]time.Time{"dev:nas": now.Add(-CPUHighFor)}}
	got = byRule(Evaluate(Input{Topology: topo, Thresholds: &th, Now: now, History: busy}))
	for _, r := range rules {
		if len(got[r]) != 1 {
			t.Fatalf("lowered: %s: %+v", r, got[r])
		}
	}
	if got["disk_full"][0].Severity != Critical || got["hot_cpu"][0].Severity != Critical || got["high_cpu"][0].Severity != Warning {
		t.Fatalf("severities: %+v", got)
	}
}

func TestThresholdsValidate(t *testing.T) {
	if err := DefaultThresholds().Validate(); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	// Each refusal names its field and what is wrong, for the UI to word it.
	for name, c := range map[string]struct {
		change      func(*Thresholds)
		field, code string
	}{
		"negative errors":   {func(t *Thresholds) { t.WiredErrorsPerMin = -1 }, "wired_errors_per_min", "range"},
		"huge errors":       {func(t *Thresholds) { t.WifiErrorsPerMin = MaxErrorsPerMin + 1 }, "wifi_errors_per_min", "range"},
		"signal too strong": {func(t *Thresholds) { t.WeakSignalDBM = -40 }, "weak_signal_dbm", "range"},
		"signal too weak":   {func(t *Thresholds) { t.WeakSignalDBM = -100 }, "weak_signal_dbm", "range"},
		"disk over 100":     {func(t *Thresholds) { t.DiskCritPct = 101 }, "disk_crit_pct", "range"},
		"disk warn > crit":  {func(t *Thresholds) { t.DiskWarnPct, t.DiskCritPct = 95, 90 }, "disk_warn_pct", "order"},
		"cpu warn = crit":   {func(t *Thresholds) { t.CPUWarnPct = t.CPUCritPct }, "cpu_warn_pct", "order"},
		"temp warn > crit":  {func(t *Thresholds) { t.CPUTempWarnC = 90 }, "cpu_temp_warn_c", "order"},
		"temp too cold":     {func(t *Thresholds) { t.CPUTempWarnC = 10 }, "cpu_temp_warn_c", "range"},
		"uplink odd speed":  {func(t *Thresholds) { t.SlowUplinkMbps = 999 }, "slow_uplink_mbps", "choice"},
		"zero value":        {func(t *Thresholds) { *t = Thresholds{} }, "weak_signal_dbm", "range"},
	} {
		th := DefaultThresholds()
		c.change(&th)
		err := th.Validate()
		var te *ThresholdError
		if !errors.Is(err, ErrInvalidThresholds) || !errors.As(err, &te) || te.Field != c.field || te.Code != c.code {
			t.Errorf("%s: %v (%+v)", name, err, te)
		}
	}
	off := DefaultThresholds()
	off.WiredErrorsPerMin, off.WifiErrorsPerMin = 0, 0
	if err := off.Validate(); err != nil {
		t.Fatalf("errors off: %v", err)
	}
}
