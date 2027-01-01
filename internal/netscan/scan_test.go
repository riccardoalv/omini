package netscan

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/snmp"
	"github.com/riccardoalv/omini/internal/snmp/snmptest"
)

// TestCollectOnLoopback runs the whole scan on 127.0.0.0/30 with fixture ARP
// and route tables: 127.0.0.1 is the gateway (alive over TCP), 127.0.0.2 is a
// Raspberry Pi known only from ARP.
func TestCollectOnLoopback(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	s := &Integration{
		ARPPath: "testdata/arp", RoutePath: "testdata/route",
		Ports: []int{port}, PortTimeout: 500 * time.Millisecond, SettleTime: 10 * time.Millisecond,
		NoMulticast: true, NoPing: true, SNMPTimeout: 100 * time.Millisecond,
		Locals: func() []localNet { return nil },
	}
	devices, err := s.Collect(context.Background(), integration.Config{"subnets": "127.0.0.0/30"})
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 {
		t.Fatalf("devices = %+v", devices)
	}
	gw := devices[0]
	if gw.Key != "gw:127.0.0.1" || *gw.Role != "router" || *gw.Host != "127.0.0.1" {
		t.Fatalf("gateway device = %+v", gw)
	}
	if len(gw.Hosts) != 2 {
		t.Fatalf("hosts = %+v", gw.Hosts)
	}
	self, pi := gw.Hosts[0], gw.Hosts[1]
	if self.IP != "127.0.0.1" || len(self.OpenPorts) != 1 || int(self.OpenPorts[0]) != port {
		t.Errorf("gateway host = %+v (want open port %d)", self, port)
	}
	if pi.IP != "127.0.0.2" || pi.MAC == nil || *pi.MAC != "b8:27:eb:12:34:56" ||
		pi.Vendor == nil || *pi.Vendor != "Raspberry Pi Foundation" || pi.Sources[0] != "arp" {
		t.Errorf("ARP host = %+v", pi)
	}
}

// TestTheServerItselfIsScanned: the machine Omini runs on (127.0.0.4 here)
// gets the deep scan like any other host (its open ports and web pages), and
// what it announces over SSDP, while keeping the "self" source, its OS and
// the omini service; it is one host, not two.
func TestTheServerItselfIsScanned(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.4:0")
	if err != nil {
		t.Skip("no 127.0.0.4 on this loopback:", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><head><title>Omini</title></head></html>"))
	}), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	osRelease := filepath.Join(t.TempDir(), "os-release")
	if err := os.WriteFile(osRelease, []byte("NAME=\"Debian GNU/Linux\"\nID=debian\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	selfIP := netip.MustParseAddr("127.0.0.4")
	s := &Integration{
		ARPPath: "testdata/arp", RoutePath: "testdata/route", OSRelease: osRelease,
		Ports: []int{port}, PortTimeout: 500 * time.Millisecond, SettleTime: 10 * time.Millisecond,
		NoPing: true, SNMPTimeout: 100 * time.Millisecond,
		Locals: func() []localNet {
			return []localNet{{Prefix: netip.MustParsePrefix("127.0.0.0/29"), Self: selfIP, MAC: "02:00:00:00:00:04", Iface: "lo"}}
		},
		ssdp: func(context.Context, time.Duration, func(netip.Addr) bool) map[netip.Addr]announce {
			return map[netip.Addr]announce{selfIP: {Services: []string{"upnp:MediaServer"}, Name: "k3s media"}}
		},
	}
	devices, err := s.Collect(context.Background(), integration.Config{
		"subnets": "127.0.0.0/29", "mdns": false, "dhcp": false, "dhcp_check": false, "dns_check": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	var found []model.Host
	for _, d := range devices {
		for _, h := range d.Hosts {
			if h.IP == selfIP.String() {
				found = append(found, h)
			}
		}
	}
	if len(found) != 1 {
		t.Fatalf("the server is %d hosts, want 1: %+v", len(found), found)
	}
	h := found[0]
	for _, src := range []string{"self", "tcp", "ssdp"} {
		if !slices.Contains(h.Sources, src) {
			t.Errorf("sources %v, want %s", h.Sources, src)
		}
	}
	if model.Deref(h.OS) != "debian" || !slices.Contains(h.Services, "omini") || !slices.Contains(h.Services, "upnp:MediaServer") {
		t.Errorf("os %q, services %v", model.Deref(h.OS), h.Services)
	}
	if h.MAC == nil || *h.MAC != "02:00:00:00:00:04" || !slices.Contains(h.Hostnames, "k3s media") {
		t.Errorf("mac %v, hostnames %v", h.MAC, h.Hostnames)
	}
	if !slices.Equal(h.OpenPorts, []uint16{uint16(port)}) {
		t.Errorf("open ports %v, want [%d]", h.OpenPorts, port)
	}
	if len(h.Web) != 1 || int(h.Web[0].Port) != port || model.Deref(h.Web[0].Title) != "Omini" ||
		!slices.Equal(h.Titles, []string{"Omini"}) {
		t.Errorf("web %+v, titles %v", h.Web, h.Titles)
	}
}

func TestDeepScanIsCached(t *testing.T) {
	clock := time.Unix(1_790_000_000, 0)
	s := &Integration{DeepEvery: time.Hour, Ports: []int{}}
	s.defaults()
	s.now = func() time.Time { return clock }
	h := &hostAcc{ip: netip.MustParseAddr("127.0.0.1")}
	opts := options{ports: true, deepEvery: time.Hour}

	first := s.deepScan(context.Background(), h, netip.Addr{}, opts)
	s.deep[h.ip.String()] = deepInfo{ports: []int{22}, at: first.at}
	if got := s.deepScan(context.Background(), h, netip.Addr{}, opts); len(got.ports) != 1 {
		t.Fatal("fresh results must come from the cache")
	}
	clock = clock.Add(2 * time.Hour)
	if got := s.deepScan(context.Background(), h, netip.Addr{}, opts); len(got.ports) != 0 {
		t.Fatal("stale results must be refreshed")
	}
}

func TestTestReportsSubnets(t *testing.T) {
	s := &Integration{Locals: func() []localNet {
		return []localNet{{Prefix: netip.MustParsePrefix("192.168.1.0/24"), Self: netip.MustParseAddr("192.168.1.5")}}
	}}
	msg, err := s.Test(context.Background(), integration.Config{"subnets": "auto"})
	if err != nil || msg != "Will scan 192.168.1.0/24" {
		t.Fatalf("Test = %q, %v", msg, err)
	}
	s.Locals = func() []localNet { return nil }
	if _, err := s.Test(context.Background(), integration.Config{}); err == nil {
		t.Fatal("no local network and no subnets should fail")
	}
}

func TestOptions(t *testing.T) {
	s := &Integration{}
	o, err := s.options(integration.Config{
		"ping": false, "mdns": false, "ports": "22, 80,8000-8002", "deep_interval": float64(12),
	})
	if err != nil {
		t.Fatal(err)
	}
	if o.ping || o.mdns || !o.arp || !o.ssdp || !o.dns {
		t.Errorf("method flags = %+v", o)
	}
	if want := []int{22, 80, 8000, 8001, 8002}; !slices.Equal(o.portList, want) {
		t.Errorf("ports = %v, want %v", o.portList, want)
	}
	if o.deepEvery != 12*time.Hour {
		t.Errorf("deepEvery = %v", o.deepEvery)
	}
	if o, _ := s.options(integration.Config{}); !slices.Equal(o.portList, CommonPorts) || o.deepEvery != 6*time.Hour {
		t.Errorf("defaults = %+v", o)
	}
	for _, bad := range []integration.Config{
		{"ports": "0"},
		{"ports": "80-70"},
		{"ports": "http"},
		{"ports": "1-2000"},
		{"deep_interval": float64(10000)},
		{"subnets": "192.168.1.0"},
	} {
		if err := s.Validate(bad); err == nil {
			t.Errorf("Validate(%v) should fail", bad)
		}
	}
}

func TestDisabledMethodsAreNotUsed(t *testing.T) {
	s := &Integration{
		ARPPath: "testdata/arp", RoutePath: "testdata/route", Ports: []int{1}, SettleTime: time.Millisecond,
		NoMulticast: true, NoPing: true, Locals: func() []localNet { return nil },
	}
	devices, err := s.Collect(context.Background(), integration.Config{"subnets": "127.0.0.0/30", "arp": false})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range devices[0].Hosts {
		if slices.Contains(h.Sources, "arp") {
			t.Fatalf("ARP disabled but used: %+v", h)
		}
	}
}

// TestSNMPDevicesAreRead runs the scan with a fake SNMP agent on 127.0.0.1:
// the agent answers the second community, and its device is returned in full.
func TestSNMPDevicesAreRead(t *testing.T) {
	sw := model.Device{Key: "x", Name: "sw-core", Model: model.Ptr("Managed switch")}
	agent := snmptest.Start(t, "homelab", snmptest.FromDevice(sw, snmptest.Options{}))

	s := &Integration{
		ARPPath: "testdata/arp", RoutePath: "testdata/route", Ports: []int{},
		SettleTime: 10 * time.Millisecond, NoMulticast: true, NoPing: true, NoWebTitles: true,
		SNMPPort: agent.Port, SNMPTimeout: 300 * time.Millisecond,
		Locals: func() []localNet { return nil },
	}
	devices, err := s.Collect(context.Background(), integration.Config{
		"subnets": "127.0.0.0/30", "snmp_communities": "public, homelab",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 || devices[1].Name != "sw-core" || model.Deref(devices[1].Host) != "127.0.0.1" {
		t.Fatalf("devices = %+v", devices)
	}
	if gw := devices[0].Hosts[0]; gw.IP != "127.0.0.1" || !slices.Contains(gw.Sources, "snmp") {
		t.Fatalf("the host should be marked as found by SNMP: %+v", gw)
	}

	// Turned off: no SNMP reads.
	devices, err = s.Collect(context.Background(), integration.Config{
		"subnets": "127.0.0.0/30", "snmp_communities": "homelab", "snmp": false,
	})
	if err != nil || len(devices) != 1 {
		t.Fatalf("with SNMP off: %d devices, %v", len(devices), err)
	}
}

func TestAutoAddsTheRoutersSubnets(t *testing.T) {
	s := &Integration{Locals: func() []localNet {
		return []localNet{{Prefix: netip.MustParsePrefix("192.168.1.0/24"), Self: netip.MustParseAddr("192.168.1.5")}}
	}}
	ctx := integration.WithKnownSubnets(context.Background(), []netip.Prefix{
		netip.MustParsePrefix("192.168.1.0/25"), // inside the local network: already scanned
		netip.MustParsePrefix("192.168.20.0/24"),
		netip.MustParsePrefix("10.0.30.0/24"),
	})
	msg, err := s.Test(ctx, integration.Config{"subnets": "auto"})
	if err != nil || msg != "Will scan 192.168.1.0/24, 192.168.20.0/24, 10.0.30.0/24" {
		t.Fatalf("Test = %q, %v", msg, err)
	}
	// Turned off, or subnets listed by hand: only those.
	if msg, _ := s.Test(ctx, integration.Config{"subnets": "auto", "learned_subnets": false}); msg != "Will scan 192.168.1.0/24" {
		t.Fatalf("off: %q", msg)
	}
	if msg, _ := s.Test(ctx, integration.Config{"subnets": "10.9.9.0/24"}); msg != "Will scan 10.9.9.0/24" {
		t.Fatalf("listed: %q", msg)
	}
}

// A probe that fails (the agent did not answer this time) keeps the
// credential the host answered to before: the switch is read again as soon
// as it answers, not after the next deep scan.
func TestAFailedProbeKeepsTheCredential(t *testing.T) {
	sw := model.Device{Key: "x", Name: "sw-core", Model: model.Ptr("Managed switch")}
	agent := snmptest.Start(t, "homelab", snmptest.FromDevice(sw, snmptest.Options{}))
	clock := time.Unix(1_790_000_000, 0)
	s := &Integration{
		ARPPath: "testdata/arp", RoutePath: "testdata/route", Ports: []int{},
		SettleTime: 10 * time.Millisecond, NoMulticast: true, NoPing: true, NoWebTitles: true,
		SNMPPort: agent.Port, SNMPTimeout: 200 * time.Millisecond,
		Locals: func() []localNet { return nil },
	}
	s.now = func() time.Time { return clock }
	cfg := integration.Config{"subnets": "127.0.0.0/30", "snmp_communities": "homelab"}
	read := func() bool {
		t.Helper()
		devices, err := s.Collect(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(devices, func(d model.Device) bool { return d.Name == "sw-core" })
	}
	if !read() {
		t.Fatal("the switch was not read")
	}
	// The next deep scan finds the agent silent: its last read stands in...
	agent.Drop(-1)
	clock = clock.Add(7 * time.Hour)
	if !read() {
		t.Fatal("a missed read dropped the switch at once")
	}
	// ...and it answers again on the round after.
	agent.Drop(0)
	clock = clock.Add(time.Minute)
	if !read() {
		t.Fatal("the switch was forgotten until the next deep scan")
	}
}

// The SNMP fields say what writing does (ports and VLANs), and offer every
// v3 privacy protocol the client accepts.
func TestSNMPFieldsMatchWhatItDoes(t *testing.T) {
	for _, f := range fields() {
		switch f.Key {
		case "snmp", "snmp_write_community":
			if !strings.Contains(model.Deref(f.Help), "VLANs") {
				t.Errorf("%s does not say it changes VLANs: %s", f.Key, model.Deref(f.Help))
			}
		case "snmp_v3_priv":
			for _, o := range []string{"none", "des", "aes", "aes192", "aes256", "aes192c", "aes256c"} {
				if !slices.Contains(f.Options, o) {
					t.Errorf("privacy %s is not offered", o)
				}
			}
			for _, o := range f.Options {
				if err := (&snmp.V3{User: "u", Auth: "sha", Priv: o}).Check(); err != nil {
					t.Errorf("privacy %s is offered but refused: %v", o, err)
				}
			}
		}
	}
}
