package topology_test

import (
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

const (
	ghostFW     = "24:8a:07:f7:bb:2a"
	ghostSwitch = "1c:2a:a3:00:00:09"
	ghostVM     = "bc:24:11:a5:5a:a6" // a VM that is shut down
)

// ghostNetwork is the maintainer's network: OPNsense, whose LAN mlxen0 is
// cabled only to a switch's Port 9, remembers a VM that is shut down (an NDP
// entry without a state, a lease still bound), and the network scan, inside
// 192.168.1.0/24, swept that subnet and did not see it.
func ghostNetwork(now time.Time, scanOnline bool, swept ...string) []topology.Source {
	reachable := model.ArpEntryStateReachable
	mlxen0 := model.Ptr("mlxen0")
	fw := model.Device{
		Key: ghostFW, Name: "OPNsense", Host: model.Ptr("192.168.1.1"), Role: model.Ptr(model.DeviceRoleFirewall),
		MACs: []model.MACAddress{ghostFW},
		Arp: []model.ArpEntry{
			{IP: "192.168.1.2", MAC: ghostSwitch, Interface: mlxen0},
			{IP: "192.168.1.50", MAC: "aa:00:00:00:00:50", Interface: mlxen0, State: &reachable}, // left, the scan says
			{IP: "192.168.1.60", MAC: "aa:00:00:00:00:60", Interface: mlxen0},                    // the scan saw it
			{IP: "10.0.20.5", MAC: "aa:00:00:00:00:05", Interface: model.Ptr("vlan20")},          // not swept
			{IP: "192.168.1.70", MAC: "aa:00:00:00:00:70", Interface: mlxen0},                    // on a switch port
			{IP: "192.168.1.80", MAC: "aa:00:00:00:00:80", Interface: mlxen0},                    // on Wi-Fi
		},
		Ndp: []model.ArpEntry{
			{IP: "fe80::be24:11ff:fea5:5aa6%mlxen0", MAC: ghostVM, Interface: mlxen0},
			{IP: "fe80::90", MAC: "aa:00:00:00:00:90", Interface: mlxen0}, // IPv6 only: as before
		},
		DhcpLeases: []model.DhcpLease{
			{IP: "192.168.1.182", MAC: ghostVM, Hostname: model.Ptr("games"), ExpiresAt: model.Ptr(now.Add(20 * time.Hour))},
		},
	}
	sw := model.Device{
		Key: ghostSwitch, Name: "HC-SWTGW218AS", Role: model.Ptr(model.DeviceRoleSwitch),
		MACs: []model.MACAddress{ghostSwitch},
		Fdb: []model.FdbEntry{
			{MAC: ghostFW, Port: "Port 9"},
			{MAC: "aa:00:00:00:00:70", Port: "Port 3"},
		},
	}
	ap := model.Device{
		Key: "30:16:9d:00:00:01", Name: "ap", Role: model.Ptr(model.DeviceRoleAp),
		MACs:            []model.MACAddress{"30:16:9d:00:00:01"},
		WirelessClients: []model.WirelessClient{{MAC: "aa:00:00:00:00:80"}},
	}
	scan := model.Device{
		Key: "net:192.168.1.0/24", Name: "Network 192.168.1.0/24", Role: model.Ptr(model.DeviceRoleUnknown),
		Hosts:        []model.Host{{IP: "192.168.1.60", MAC: model.Ptr(model.MACAddress("aa:00:00:00:00:60"))}},
		SweptSubnets: swept,
	}
	return []topology.Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{fw}},
		{IntegrationID: 2, Online: true, Devices: []model.Device{sw}},
		{IntegrationID: 3, Online: true, Devices: []model.Device{ap}},
		{IntegrationID: 4, Online: scanOnline, Devices: []model.Device{scan}},
	}
}

func clientsOn(topo topology.Topology) map[string]bool {
	on := map[string]bool{}
	for _, n := range topo.Nodes {
		if n.Kind == topology.KindClient {
			on[n.MAC] = true
		}
	}
	return on
}

// The scan's silence outweighs a router's memory: in a subnet the scan swept
// whole this round, a client it did not see is not present on the strength
// of a router's ARP or NDP entry (with or without a state, with or without a
// bound lease). An access point's list or a MAC table still counts, and so
// does a neighbor entry for an address outside the swept subnet, or for a
// client with no IPv4 address at all.
func TestTheScansSilenceOutweighsTheRoutersMemory(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	on := clientsOn(topology.BuildWith(ghostNetwork(now, true, "192.168.1.0/24"), topology.Options{Now: now}))
	for mac, want := range map[string]bool{
		ghostVM:             false, // NDP without a state + a bound lease, not seen by the sweep
		"aa:00:00:00:00:50": false, // a reachable ARP entry, not seen by the sweep
		"aa:00:00:00:00:60": true,  // the scan saw it
		"aa:00:00:00:00:05": true,  // another VLAN: the sweep says nothing about it
		"aa:00:00:00:00:70": true,  // a switch's MAC table
		"aa:00:00:00:00:80": true,  // an access point's list
		"aa:00:00:00:00:90": true,  // no IPv4 address: as before
	} {
		if on[mac] != want {
			t.Errorf("%s on the map = %v, want %v", mac, on[mac], want)
		}
	}

	// No sweep (a scan cut short reports none), or a scan that failed this
	// round (its last sweep is old): the router's word counts as before.
	for name, sources := range map[string][]topology.Source{
		"not swept":   ghostNetwork(now, true),
		"scan failed": ghostNetwork(now, false, "192.168.1.0/24"),
	} {
		on := clientsOn(topology.BuildWith(sources, topology.Options{Now: now}))
		if !on[ghostVM] || !on["aa:00:00:00:00:50"] {
			t.Errorf("%s: the router's neighbors should count, on = %v", name, on)
		}
	}
}

// A client the router sees only in ARP or NDP, on an interface cabled to a
// switch, is physically beyond that switch: it hangs below it, on a port
// nobody reports, not on the router.
func TestARPClientOnAnUplinkHangsBehindTheSwitch(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	topo := topology.BuildWith(ghostNetwork(now, true), topology.Options{Now: now})
	nodes := map[string]topology.Node{}
	for _, n := range topo.Nodes {
		nodes[n.ID] = n
	}
	for _, mac := range []string{ghostVM, "aa:00:00:00:00:50"} {
		n := nodes["mac:"+mac]
		if n.ParentID != "dev:"+ghostSwitch || n.Port != "" {
			t.Errorf("%s: parent %q port %q, want behind the switch", mac, n.ParentID, n.Port)
		}
	}
	// Another interface, with nothing cabled to it that is known: on the router.
	if n := nodes["mac:aa:00:00:00:00:05"]; n.ParentID != "dev:"+ghostFW || n.Port != "vlan20" {
		t.Errorf("vlan20 client: parent %q port %q", n.ParentID, n.Port)
	}
	for _, e := range topo.Edges {
		if (e.Source == "mac:"+ghostVM || e.Target == "mac:"+ghostVM) && e.Kind != topology.EdgeInferred {
			t.Errorf("the VM's link is %s, want inferred", e.Kind)
		}
	}
}

// A bridge interface is several ports in one: a switch on one of them says
// nothing about the others, so a client seen there stays on the router.
func TestARPClientOnABridgeStaysOnTheRouter(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	sources := ghostNetwork(now, true)
	sources[0].Devices[0].Interfaces = []model.Interface{
		{Name: "mlxen0", Type: model.Ptr(model.InterfaceTypeBridge)},
	}
	for _, n := range topology.BuildWith(sources, topology.Options{Now: now}).Nodes {
		if n.ID == "mac:aa:00:00:00:00:50" && (n.ParentID != "dev:"+ghostFW || n.Port != "mlxen0") {
			t.Errorf("parent %q port %q, want the router's bridge", n.ParentID, n.Port)
		}
	}
}

// stoppedGuest is the "games" VM as Proxmox reports it once it is shut down:
// its configuration (the NIC's MAC, its vCPUs and memory), no live reading,
// and its link to the node that runs it.
func stoppedGuest() []topology.Source {
	const hostMAC = "58:47:ca:00:00:01"
	host := model.Device{
		Key: hostMAC, Name: "proxmox", Host: model.Ptr("192.168.1.5"), Role: model.Ptr(model.DeviceRoleServer),
		Vendor: model.Ptr("Proxmox"), MACs: []model.MACAddress{hostMAC},
	}
	vm := model.Device{
		Key: ghostVM, Name: "games", Role: model.Ptr(model.DeviceRoleServer), Model: model.Ptr("QEMU/KVM virtual machine"),
		MACs:       []model.MACAddress{ghostVM},
		Interfaces: []model.Interface{{Name: "net0", MAC: model.Ptr(model.MACAddress(ghostVM))}},
		Neighbors: []model.Neighbor{{
			LocalPort: "net0", Protocol: model.Ptr(model.NeighborProtocolOther), RemoteName: model.Ptr("proxmox"),
			RemotePort: model.Ptr("vmbr0"), RemoteMAC: model.Ptr(model.MACAddress(hostMAC)), RemotePlatform: model.Ptr("Proxmox VE"),
		}},
		CPUCount: model.Ptr(uint64(4)), MemTotalBytes: model.Ptr(uint64(8 << 30)),
		Stopped: model.Ptr(true),
	}
	return []topology.Source{{IntegrationID: 5, Online: true, Devices: []model.Device{host, vm}}}
}

// A guest its hypervisor reports stopped is one node, under its host and
// offline, whatever the router remembers of it (an NDP entry, a lease still
// bound) or the scan says: not a lone client elsewhere.
func TestStoppedGuestIsOfflineUnderItsHost(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	for name, network := range map[string][]topology.Source{
		"router's memory counts": ghostNetwork(now, true),
		"swept":                  ghostNetwork(now, true, "192.168.1.0/24"),
	} {
		topo := topology.BuildWith(append(network, stoppedGuest()...), topology.Options{Now: now})
		var vm *topology.Node
		for i, n := range topo.Nodes {
			if n.MAC == ghostVM {
				if vm != nil {
					t.Fatalf("%s: two nodes for the VM: %s and %s", name, vm.ID, n.ID)
				}
				vm = &topo.Nodes[i]
			}
		}
		if vm == nil || vm.ID != "dev:"+ghostVM || vm.Kind != topology.KindDevice {
			t.Fatalf("%s: VM node %+v", name, vm)
		}
		if vm.Online || !vm.Stopped {
			t.Errorf("%s: online %v stopped %v, want offline and stopped", name, vm.Online, vm.Stopped)
		}
		if vm.IP != "192.168.1.182" {
			t.Errorf("%s: IP %q, want its lease's", name, vm.IP)
		}
		var up []string
		for _, e := range topo.Edges {
			if e.Target == vm.ID {
				up = append(up, e.Source)
			}
		}
		if len(up) != 1 || up[0] != "dev:58:47:ca:00:00:01" {
			t.Errorf("%s: hangs from %v, want only its host", name, up)
		}
	}
}

// Another integration that answers for the same machine does not make a
// stopped guest online; a stopped report from a hypervisor that failed is old
// (the guest may have been started since) and changes nothing.
func TestStoppedOnlyFromAnAnsweringIntegration(t *testing.T) {
	own := model.Device{Key: ghostVM, Name: "games", MACs: []model.MACAddress{ghostVM}}
	for _, tc := range []struct {
		name                 string
		hypervisorOnline     bool
		wantOnline, wantStop bool
	}{
		{"hypervisor answers", true, false, true},
		{"hypervisor failed", false, true, false},
	} {
		sources := stoppedGuest()
		sources[0].Online = tc.hypervisorOnline
		sources = append(sources, topology.Source{IntegrationID: 6, Online: true, Devices: []model.Device{own}})
		for _, n := range topology.Build(sources).Nodes {
			if n.ID == "dev:"+ghostVM && (n.Online != tc.wantOnline || n.Stopped != tc.wantStop) {
				t.Errorf("%s: online %v stopped %v, want %v %v", tc.name, n.Online, n.Stopped, tc.wantOnline, tc.wantStop)
			}
		}
	}
}
