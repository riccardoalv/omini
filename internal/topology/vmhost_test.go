package topology_test

import (
	"slices"
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// The maintainer's network: OPNsense is a VM on the Proxmox host "router".
// Its LAN is a Mellanox card passed through to it (mlxen0), cabled to the
// switch's Port 9; its WAN is a virtio NIC (vtnet0) on vmbr1, the bridge of
// the host's nic1, cabled to the ONT's LAN4. The host's own nic0 (vmbr0, its
// management address) is cabled to the switch's Port 8, where haos, a plain
// VM on vmbr0, is learned too. The Proxmox API gives no MAC of the host's
// cards: the ONT learns vmbr1's (nic1's) on LAN4, next to the firewall's WAN.
const (
	vmFwLAN    = "24:8a:07:f7:bb:2a" // mlxen0, passed through
	vmFwWAN    = "bc:24:11:4e:3e:4a" // vtnet0, virtio on vmbr1
	vmHostMAC  = "00:e0:4c:f8:02:2e" // nic0 (vmbr0), from ARP
	vmBridge1  = "1c:86:0b:3c:51:c8" // nic1 (vmbr1): nobody reports it
	vmHaos     = "bc:24:11:00:00:54"
	vmHostID   = "dev:12:proxmox:router"
	vmFwID     = "dev:" + vmFwLAN
	vmHaosID   = "dev:" + vmHaos
	vmBridgeID = "mac:" + vmBridge1
)

func routerVMSources(switchMAC, ontMAC model.MACAddress) []topology.Source {
	fw := model.Device{
		Key: vmFwLAN, Name: "OPNsense", Host: model.Ptr("192.168.1.1"),
		MACs: []model.MACAddress{vmFwLAN}, Role: model.Ptr(model.DeviceRoleFirewall),
		Interfaces: []model.Interface{
			{Name: "vtnet0", Wan: model.Ptr(true), MAC: model.Ptr(model.MACAddress(vmFwWAN)), IPs: []string{"192.168.100.3/24"}},
			{Name: "mlxen0", MAC: model.Ptr(model.MACAddress(vmFwLAN)), IPs: []string{"192.168.1.1/24"}},
		},
		Gateways: []model.Gateway{{Name: "WAN_DHCP", Interface: model.Ptr("vtnet0"), Address: model.Ptr("192.168.100.1"), Status: model.GatewayStatusUp}},
		Arp: []model.ArpEntry{
			{IP: "192.168.1.2", MAC: switchMAC, Interface: model.Ptr("mlxen0")},
			{IP: "192.168.1.40", MAC: vmHostMAC, Interface: model.Ptr("mlxen0")},
			{IP: "192.168.1.54", MAC: vmHaos, Interface: model.Ptr("mlxen0")},
			{IP: "192.168.100.1", MAC: ontMAC, Interface: model.Ptr("vtnet0")},
		},
	}
	eth := model.Ptr(model.InterfaceTypeEthernet)
	bridge := model.Ptr(model.InterfaceTypeBridge)
	host := model.Device{
		Key: "proxmox:router", Name: "router", Host: model.Ptr("192.168.1.40"), Role: model.Ptr(model.DeviceRoleServer),
		Interfaces: []model.Interface{
			{Name: "nic0", Type: eth},
			{Name: "nic1", Type: eth},
			{Name: "vmbr0", Type: bridge, Members: []string{"nic0"}, IPs: []string{"192.168.1.40/24"}},
			{Name: "vmbr1", Type: bridge, Members: []string{"nic1"}},
		},
	}
	guest := func(mac model.MACAddress, name, bridge string) model.Device {
		return model.Device{
			Key: string(mac), Name: name, MACs: []model.MACAddress{mac}, Role: model.Ptr(model.DeviceRoleServer),
			Interfaces: []model.Interface{{Name: "net0", Type: model.Ptr(model.InterfaceTypeOther), MAC: &mac}},
			Neighbors: []model.Neighbor{{
				LocalPort: "net0", Protocol: model.Ptr(model.NeighborProtocolOther),
				RemoteName: model.Ptr("router"), RemotePort: model.Ptr(bridge), RemoteIP: model.Ptr("192.168.1.40"),
			}},
		}
	}
	sw := model.Device{
		Key: string(switchMAC), Name: "HC-SWTGW218AS", Host: model.Ptr("192.168.1.2"),
		MACs: []model.MACAddress{switchMAC}, Role: model.Ptr(model.DeviceRoleSwitch),
		Interfaces: []model.Interface{{Name: "Port 8"}, {Name: "Port 9"}},
		Fdb: []model.FdbEntry{
			{MAC: vmHostMAC, Port: "Port 8"},
			{MAC: vmHaos, Port: "Port 8"},
			{MAC: vmFwLAN, Port: "Port 9"},
		},
	}
	ont := model.Device{
		Key: string(ontMAC), Name: "ZTE F670L", Host: model.Ptr("192.168.100.1"),
		MACs: []model.MACAddress{ontMAC}, Role: model.Ptr(model.DeviceRoleRouter),
		Interfaces: []model.Interface{
			{Name: "LAN4", Up: model.Ptr(true)},
			{Name: "LAN", Type: bridge, IPs: []string{"192.168.100.1/24"}, Members: []string{"LAN4"}},
			{Name: "PON"},
			{Name: "pppoe", Wan: model.Ptr(true), Parent: model.Ptr("PON"), Up: model.Ptr(true), IPs: []string{"100.64.0.10/32"}},
		},
		Gateways: []model.Gateway{{Name: "pppoe", Interface: model.Ptr("pppoe"), Address: model.Ptr("100.64.0.1"), Status: model.GatewayStatusUp}},
		Fdb:      []model.FdbEntry{{MAC: vmFwWAN, Port: "LAN4"}, {MAC: vmBridge1, Port: "LAN4"}},
		Arp:      []model.ArpEntry{{IP: "192.168.100.3", MAC: vmFwWAN, Interface: model.Ptr("LAN")}},
	}
	return []topology.Source{
		{IntegrationID: 3, Online: true, Devices: []model.Device{fw}},
		{IntegrationID: 5, Online: true, Devices: []model.Device{sw}},
		{IntegrationID: 11, Online: true, Devices: []model.Device{ont}},
		{IntegrationID: 12, Online: true, Devices: []model.Device{host, guest(vmFwWAN, "OPNsense", "vmbr1"), guest(vmHaos, "haos", "vmbr0")}},
	}
}

// edgeSet names each edge as "source@port>target@port", as oriented.
func edgeSet(topo topology.Topology) map[string]topology.Edge {
	out := map[string]topology.Edge{}
	for _, e := range topo.Edges {
		out[e.Source+"@"+e.SourcePort+">"+e.Target+"@"+e.TargetPort] = e
	}
	return out
}

// A firewall VM whose LAN is a card passed through to it hangs where that
// card is cabled (the switch's Port 9), not below its host: the switch, and
// the host on its Port 8, hang below the firewall. The firewall still names
// its host; a plain VM of that host stays under it. Whatever order the
// devices' ids sort in.
func TestFirewallVMWithAPassedThroughCard(t *testing.T) {
	for _, c := range []struct{ name, sw, ont model.MACAddress }{
		{"switch and ONT sort first", "00:0a:00:00:00:02", "00:0b:00:00:00:46"},
		{"switch and ONT sort last", "f4:28:00:00:00:02", "f8:db:00:00:00:46"},
	} {
		t.Run(string(c.name), func(t *testing.T) {
			topo := topology.Build(routerVMSources(c.sw, c.ont))
			edges := edgeSet(topo)
			swID, ontID := "dev:"+string(c.sw), "dev:"+string(c.ont)
			for _, want := range []string{
				ontID + "@LAN4>" + vmFwID + "@vtnet0",
				vmFwID + "@mlxen0>" + swID + "@Port 9",
				swID + "@Port 8>" + vmHostID + "@",
				vmHostID + "@vmbr0>" + vmHaosID + "@net0",
			} {
				if _, ok := edges[want]; !ok {
					t.Errorf("no link %s in %v", want, keys(edges))
				}
			}
			for _, e := range topo.Edges {
				if (e.Source == vmFwID && e.Target == vmHostID) || (e.Source == vmHostID && e.Target == vmFwID) {
					t.Errorf("the firewall is linked to its host: %+v", e)
				}
			}
			nodes := map[string]topology.Node{}
			for _, n := range topo.Nodes {
				nodes[n.ID] = n
			}
			if got := nodes[vmFwID].RunsOn; got != vmHostID {
				t.Errorf("the firewall runs on %q, want its host", got)
			}
			// vmbr1's MAC, seen next to the firewall's WAN, is the host's.
			if _, ok := nodes[vmBridgeID]; ok {
				t.Errorf("vmbr1's MAC is a client of its own: %+v", nodes[vmBridgeID])
			}
			if h := nodes[vmHostID]; h.Device == nil || !slices.Contains(h.Device.MACs, vmBridge1) {
				t.Errorf("the host does not hold vmbr1's MAC: %+v", h.Device)
			}
		})
	}
}

// A VM's own NIC learned alone on a switch port is not a card passed through
// to it when its hypervisor lists that NIC (a bridged virtio NIC whose host's
// MAC is not learned on that port): it stays under its host.
func TestBridgedVMAloneOnAPortStaysUnderItsHost(t *testing.T) {
	const hostMAC, vmMAC, swMAC = "00:e0:4c:00:00:01", "bc:24:11:00:00:99", "1c:2a:a3:10:00:01"
	sw := model.Device{
		Key: swMAC, Name: "sw", Role: model.Ptr(model.DeviceRoleSwitch), MACs: []model.MACAddress{swMAC},
		Fdb: []model.FdbEntry{{MAC: hostMAC, Port: "Port 1"}, {MAC: vmMAC, Port: "Port 2"}},
	}
	host := model.Device{Key: hostMAC, Name: "pve", Role: model.Ptr(model.DeviceRoleServer), MACs: []model.MACAddress{hostMAC}}
	vm := model.Device{
		Key: vmMAC, Name: "ubuntu", Role: model.Ptr(model.DeviceRoleServer), MACs: []model.MACAddress{vmMAC},
		Interfaces: []model.Interface{{Name: "net0", MAC: model.Ptr(model.MACAddress(vmMAC))}},
		Neighbors: []model.Neighbor{{
			Protocol: model.Ptr(model.NeighborProtocolOther), LocalPort: "net0",
			RemoteMAC: model.Ptr(model.MACAddress(hostMAC)), RemotePort: model.Ptr("vmbr1"),
		}},
	}
	topo := topology.Build([]topology.Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{sw}},
		{IntegrationID: 2, Online: true, Devices: []model.Device{host, vm}},
	})
	edges := edgeSet(topo)
	if _, ok := edges["dev:"+hostMAC+"@vmbr1>dev:"+vmMAC+"@net0"]; !ok {
		t.Fatalf("the VM is not under its host: %v", keys(edges))
	}
	for _, n := range topo.Nodes {
		if n.RunsOn != "" {
			t.Fatalf("%s runs on %s", n.ID, n.RunsOn)
		}
	}
}

// vmbr1's MAC is only inferred when nothing else can be it: with a second
// unknown MAC on the ONT's port (gear between the ONT and the host), neither
// is taken for the bridge's.
func TestBridgeMACNotInferredWhenAmbiguous(t *testing.T) {
	src := routerVMSources("00:0a:00:00:00:02", "00:0b:00:00:00:46")
	ont := &src[2].Devices[0]
	ont.Fdb = append(ont.Fdb, model.FdbEntry{MAC: "3c:7c:3f:00:00:01", Port: "LAN4"})
	topo := topology.Build(src)
	for _, n := range topo.Nodes {
		if n.ID == vmHostID && slices.Contains(n.Device.MACs, vmBridge1) {
			t.Fatalf("vmbr1's MAC taken from an ambiguous port: %v", n.Device.MACs)
		}
	}
}

// A bridge with an address of its own is how the host talks on it: its MAC
// would be in ARP with that address, so nothing is inferred for it.
func TestBridgeMACNotInferredForABridgeWithAnAddress(t *testing.T) {
	src := routerVMSources("00:0a:00:00:00:02", "00:0b:00:00:00:46")
	host := &src[3].Devices[0]
	host.Interfaces[3].IPs = []string{"192.168.100.40/24"}
	topo := topology.Build(src)
	for _, n := range topo.Nodes {
		if n.ID == vmHostID && slices.Contains(n.Device.MACs, vmBridge1) {
			t.Fatalf("vmbr1's MAC inferred though it has an address: %v", n.Device.MACs)
		}
	}
}
