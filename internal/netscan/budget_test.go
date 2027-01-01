package netscan

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/snmp"
)

// budgetScan is a scan of the local 127.0.0.0/30 (127.0.0.2 answers ARP,
// from the fixture) with routed subnets checked by the given alive.
func budgetScan(alive func(ctx context.Context, ip netip.Addr) bool) *Integration {
	s := &Integration{
		ARPPath: "testdata/arp", RoutePath: "testdata/route", Ports: []int{},
		SettleTime: 10 * time.Millisecond, NoMulticast: true, NoPing: true, NoWebTitles: true,
		Locals: func() []localNet {
			return []localNet{{Prefix: netip.MustParsePrefix("127.0.0.0/30"), Self: netip.MustParseAddr("127.0.0.1")}}
		},
	}
	s.alive = alive
	return s
}

// quiet turns off the methods that would reach the real network.
var quiet = integration.Config{
	"subnets": "auto", "dns": false, "netbios": false, "snmp": false, "dhcp": false,
	"dhcp_check": false, "dns_check": false,
}

// routedCtx is a round's context: the routers' subnets, and the collector's limit.
func routedCtx(t *testing.T, limit time.Duration, subnets ...string) context.Context {
	var list []netip.Prefix
	for _, s := range subnets {
		list = append(list, netip.MustParsePrefix(s))
	}
	ctx, cancel := context.WithTimeout(integration.WithKnownSubnets(context.Background(), list), limit)
	t.Cleanup(cancel)
	return ctx
}

func reported(devices []model.Device) map[string]bool {
	out := map[string]bool{}
	for _, d := range devices {
		for _, h := range d.Hosts {
			out[h.IP] = true
		}
	}
	return out
}

// Firewalled routed subnets (every address silent until the limit) no longer
// fail the scan: it ends before the collector's limit with the local hosts
// found by ARP (#59).
func TestFilteredRoutedSubnetsDoNotFailTheScan(t *testing.T) {
	s := budgetScan(func(ctx context.Context, ip netip.Addr) bool {
		<-ctx.Done() // dropped by the firewall
		return false
	})
	const limit = 3 * time.Second // room for the first OUI lookup under -race
	ctx := routedCtx(t, limit, "127.1.0.0/24", "127.2.0.0/24", "127.3.0.0/24")
	start := time.Now()
	devices, err := s.Collect(ctx, quiet)
	if err != nil {
		t.Fatalf("the scan failed: %v", err)
	}
	if took := time.Since(start); took >= limit {
		t.Fatalf("the scan took %v, past the collector's limit", took)
	}
	if !reported(devices)["127.0.0.2"] {
		t.Fatalf("the local host found by ARP is missing: %+v", devices)
	}
	if s.routed.next != netip.MustParseAddr("127.1.0.1") {
		t.Fatalf("nothing was checked: the next round must start over, at %v", s.routed.next)
	}
}

// Routed subnets too big for one round are checked in rotation: every
// address is checked over the next rounds, and hosts found stay reported in
// the rounds that do not reach their address again.
func TestRoutedSubnetsAreCheckedInRotation(t *testing.T) {
	var (
		mu      sync.Mutex
		checked = map[netip.Addr]bool{}
		dead    = map[netip.Addr]bool{}
	)
	s := budgetScan(func(ctx context.Context, ip netip.Addr) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(50 * time.Millisecond): // a filtered address, scaled down
		}
		mu.Lock()
		defer mu.Unlock()
		checked[ip] = true
		return ip.As4()[3] == 5 && !dead[ip]
	})
	subnets := []string{"127.1.0.0/24", "127.2.0.0/24", "127.3.0.0/24"}
	all := 3 * 254
	found := map[string]bool{}
	round := func() map[string]bool {
		t.Helper()
		devices, err := s.Collect(routedCtx(t, 600*time.Millisecond, subnets...), quiet)
		if err != nil {
			t.Fatal(err)
		}
		got := reported(devices)
		if !got["127.0.0.2"] {
			t.Fatal("the local host is missing")
		}
		for ip := range found {
			if !got[ip] {
				t.Fatalf("%s was found before and vanished in a round that did not check it", ip)
			}
		}
		for ip := range got {
			found[ip] = true
		}
		return got
	}
	round()
	mu.Lock()
	first := len(checked)
	mu.Unlock()
	if first == 0 || first >= all {
		t.Fatalf("first round checked %d of %d addresses: no rotation to test", first, all)
	}
	for i := 0; i < 8; i++ {
		mu.Lock()
		n := len(checked)
		mu.Unlock()
		if n == all {
			break
		}
		round()
	}
	mu.Lock()
	n := len(checked)
	mu.Unlock()
	if n != all {
		t.Fatalf("after 9 rounds, %d of %d routed addresses were checked", n, all)
	}
	for _, ip := range []string{"127.1.0.5", "127.2.0.5", "127.3.0.5"} {
		if !found[ip] {
			t.Errorf("%s was never found", ip)
		}
	}

	// A known host that stopped answering is forgotten once it is checked
	// again (known hosts are checked first every round).
	mu.Lock()
	dead[netip.MustParseAddr("127.2.0.5")] = true
	mu.Unlock()
	found = map[string]bool{}
	if round()["127.2.0.5"] {
		t.Fatal("a host that stopped answering is still reported")
	}
}

func TestRoutedOrderResumesWhereItStopped(t *testing.T) {
	a := netip.MustParseAddr
	r := routedState{next: a("10.0.2.1"), known: map[netip.Addr]hostAcc{a("10.0.3.9"): {}}}
	order, nKnown := r.routedOrder([]netip.Addr{a("10.0.1.1"), a("10.0.3.9"), a("10.0.2.1"), a("10.0.2.2")})
	want := []netip.Addr{a("10.0.3.9"), a("10.0.2.1"), a("10.0.2.2"), a("10.0.1.1")}
	if nKnown != 1 || !slices.Equal(order, want) {
		t.Fatalf("order = %v (%d known), want %v", order, nKnown, want)
	}
	// The known host was checked and silent; the budget ended at 10.0.2.2.
	r.advance(order, nKnown, []bool{true, true, false, false}, func(netip.Addr) bool { return false })
	if len(r.known) != 0 || r.next != a("10.0.2.2") {
		t.Fatalf("after: known %v, next %v", r.known, r.next)
	}
	// Everything checked: the next round starts over.
	r.advance(order, 0, []bool{true, true, true, true}, nil)
	if r.next.IsValid() {
		t.Fatalf("next = %v, want the start", r.next)
	}
}

func TestScanDeadlineKeepsAMargin(t *testing.T) {
	now := time.Unix(1_790_000_000, 0)
	for limit, margin := range map[time.Duration]time.Duration{
		45 * time.Second: MaxMargin, 8 * time.Second: time.Second,
	} {
		ctx, cancel := context.WithDeadline(context.Background(), now.Add(limit))
		end, ok := scanDeadline(ctx, now)
		cancel()
		if !ok || end != now.Add(limit-margin) {
			t.Errorf("limit %v: end %v, want %v before it", limit, end.Sub(now), margin)
		}
	}
	if _, ok := scanDeadline(context.Background(), now); ok {
		t.Error("no limit, no deadline")
	}
}

// One SNMP agent that answers the probe and then never answers a table
// (#82) does not hold up the others: each read has its own limit.
func TestASlowSNMPAgentDoesNotBlockTheOthers(t *testing.T) {
	s := &Integration{SNMPHostLimit: 200 * time.Millisecond}
	s.defaults()
	var hosts []*hostAcc
	for i := 10; i < 20; i++ { // more slow agents than SNMP workers
		hosts = append(hosts, &hostAcc{ip: netip.MustParseAddr(fmt.Sprintf("127.0.0.%d", i))})
	}
	fast := &hostAcc{ip: netip.MustParseAddr("127.0.0.99")}
	hosts = append(hosts, fast)
	for _, h := range hosts {
		s.deep[h.ip.String()] = deepInfo{snmp: "public"}
	}
	s.readSNMP = func(ctx context.Context, t snmp.Target) (model.Device, error) {
		if t.Host != fast.ip.String() {
			<-ctx.Done()
			return model.Device{}, ctx.Err()
		}
		return model.Device{Key: "sw-fast", Name: "sw-fast"}, nil
	}
	start := time.Now()
	out := s.collectSNMP(context.Background(), hosts, nil)
	if len(out) != 1 || out[0].Key != "sw-fast" {
		t.Fatalf("devices = %+v", out)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the SNMP reads took %v: slow agents were not stopped at their limit", took)
	}
}

// A phase still running at the scan's own deadline (here an SNMP read with
// a long limit of its own) is stopped, and the hosts found are reported.
func TestThePhaseRunningAtTheDeadlineIsStopped(t *testing.T) {
	s := budgetScan(func(context.Context, netip.Addr) bool { return false })
	s.SNMPHostLimit = time.Minute
	s.defaults()
	s.deep["b8:27:eb:12:34:56"] = deepInfo{snmp: "public", at: time.Now()} // 127.0.0.2, read over SNMP
	s.readSNMP = func(ctx context.Context, _ snmp.Target) (model.Device, error) {
		<-ctx.Done()
		return model.Device{}, ctx.Err()
	}
	cfg := integration.Config{}
	for k, v := range quiet {
		cfg[k] = v
	}
	cfg["snmp"] = true
	const limit = 3 * time.Second // room for the first OUI lookup under -race
	start := time.Now()
	devices, err := s.Collect(routedCtx(t, limit), cfg)
	if err != nil {
		t.Fatalf("the scan failed: %v", err)
	}
	if took := time.Since(start); took >= limit {
		t.Fatalf("the scan took %v, past the collector's limit", took)
	}
	if !reported(devices)["127.0.0.2"] {
		t.Fatalf("the host found by ARP is missing: %+v", devices)
	}
}

// A directly connected subnet swept whole over ARP is listed as swept, so
// the topology may trust that an address missing from it did not answer; a
// routed subnet (checked over TCP, in rotation) is not.
func TestSweptSubnetsAreTheLocalOnes(t *testing.T) {
	s := budgetScan(func(context.Context, netip.Addr) bool { return false })
	devices, err := s.Collect(routedCtx(t, 20*time.Second, "10.9.0.0/30"), quiet)
	if err != nil {
		t.Fatal(err)
	}
	swept := map[string][]string{}
	for _, d := range devices {
		swept[d.Key] = d.SweptSubnets
	}
	// The fixture's default route makes 127.0.0.1 the gateway: its device
	// holds the local subnet's hosts.
	if got := swept["gw:127.0.0.1"]; !slices.Equal(got, []string{"127.0.0.0/30"}) {
		t.Errorf("local subnet swept = %v, want [127.0.0.0/30] (devices %v)", got, swept)
	}
	if got, ok := swept["net:10.9.0.0/30"]; !ok || len(got) != 0 {
		t.Errorf("routed subnet: present %v, swept %v (want present, not swept)", ok, got)
	}
}

// A scan cut short before its ARP sweep settled, or without ARP, claims no
// sweep: the silence of an address it may not have asked proves nothing.
func TestACutShortOrARPlessScanSweptNothing(t *testing.T) {
	s := budgetScan(func(context.Context, netip.Addr) bool { return false })
	s.SettleTime = time.Minute // the scan's deadline falls while ARP answers settle
	devices, err := s.Collect(routedCtx(t, time.Second), quiet)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		if len(d.SweptSubnets) > 0 {
			t.Errorf("cut short: %s swept %v", d.Key, d.SweptSubnets)
		}
	}

	cfg := integration.Config{"arp": false}
	for k, v := range quiet {
		cfg[k] = v
	}
	devices, err = budgetScan(func(context.Context, netip.Addr) bool { return false }).
		Collect(routedCtx(t, 20*time.Second), cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		if len(d.SweptSubnets) > 0 {
			t.Errorf("without ARP: %s swept %v", d.Key, d.SweptSubnets)
		}
	}
}

// A busy agent (an access point running its controller) times out on one
// round: its last good read is told instead, without traffic counters, so
// its alerts (a full disk) neither resolve nor open again. After
// keepSNMPRounds misses in a row it is not told any more (issue #128).
func TestAMissedSNMPReadKeepsTheLastOne(t *testing.T) {
	s := &Integration{SNMPHostLimit: time.Second}
	s.defaults()
	h := &hostAcc{ip: netip.MustParseAddr("127.0.0.10")}
	s.deep[h.ip.String()] = deepInfo{snmp: "public"}
	answer := true
	s.readSNMP = func(context.Context, snmp.Target) (model.Device, error) {
		if !answer {
			return model.Device{}, snmp.ErrNotAnswering
		}
		return model.Device{
			Key: "ap", Name: "ap",
			Storage:    []model.Storage{{Mount: "/data", TotalBytes: model.Ptr(uint64(100)), UsedBytes: model.Ptr(uint64(95))}},
			Interfaces: []model.Interface{{Name: "eth0", RxBytes: model.Ptr(uint64(1000)), TxBytes: model.Ptr(uint64(2000))}},
		}, nil
	}
	if out := s.collectSNMP(context.Background(), []*hostAcc{h}, nil); len(out) != 1 {
		t.Fatalf("first read: %+v", out)
	}
	answer = false
	for round := 1; round <= keepSNMPRounds; round++ {
		out := s.collectSNMP(context.Background(), []*hostAcc{h}, nil)
		if len(out) != 1 || len(out[0].Storage) != 1 {
			t.Fatalf("missed read %d: the last one is not told: %+v", round, out)
		}
		if i := out[0].Interfaces[0]; i.RxBytes != nil || i.TxBytes != nil {
			t.Fatalf("missed read %d: old counters told again: %+v", round, i)
		}
	}
	if out := s.collectSNMP(context.Background(), []*hostAcc{h}, nil); len(out) != 0 {
		t.Fatalf("after %d missed reads the last one is still told: %+v", keepSNMPRounds, out)
	}
	// It answers again: read as usual, with its counters.
	answer = true
	out := s.collectSNMP(context.Background(), []*hostAcc{h}, nil)
	if len(out) != 1 || out[0].Interfaces[0].RxBytes == nil {
		t.Fatalf("read again: %+v", out)
	}
}
