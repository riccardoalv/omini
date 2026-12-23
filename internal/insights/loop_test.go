package insights

import (
	"reflect"
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

func ethPort(name string) model.Interface {
	return model.Interface{Name: name, Up: model.Ptr(true), Type: model.Ptr(model.InterfaceTypeEthernet)}
}

func withVlan(i model.Interface, untagged uint16) model.Interface {
	i.Vlans = &model.PortVlans{Untagged: model.Ptr(untagged)}
	return i
}

func inLag(i model.Interface, lag string) model.Interface {
	i.Lag = model.Ptr(lag)
	return i
}

func stp(i model.Interface, state model.PortStpState) model.Interface {
	i.Stp = &model.PortStp{State: model.Ptr(state)}
	return i
}

// bridgeNode is a managed network device with these ports.
func bridgeNode(id, role, mac string, ifs ...model.Interface) topology.Node {
	return topology.Node{
		ID: "dev:" + id, Kind: topology.KindDevice, Role: role, Label: id, Online: true, MAC: mac,
		Device: &model.Device{Name: id, Interfaces: ifs},
	}
}

func lldpEdge(a, ap, b, bp string) topology.Edge {
	return topology.Edge{ID: "e:" + a + "|" + b, Source: "dev:" + a, SourcePort: ap, Target: "dev:" + b, TargetPort: bp, Kind: topology.EdgeLLDP}
}

func heard(local, name, remote string) model.Neighbor {
	return model.Neighbor{
		LocalPort: local, RemoteName: model.Ptr(name), RemotePort: model.Ptr(remote),
		Protocol: model.Ptr(model.NeighborProtocolLldp),
	}
}

func loops(in Input) []Insight { return byRule(Evaluate(in))["loop"] }

func TestLoopRing(t *testing.T) {
	triangle := func() []topology.Node {
		return []topology.Node{
			bridgeNode("s1", "switch", "", ethPort("p1"), ethPort("p2")),
			bridgeNode("s2", "switch", "", ethPort("p1"), ethPort("p2")),
			bridgeNode("s3", "switch", "", ethPort("p1"), ethPort("p2")),
		}
	}
	triangleEdges := func() []topology.Edge {
		return []topology.Edge{lldpEdge("s1", "p1", "s2", "p1"), lldpEdge("s1", "p2", "s3", "p1"), lldpEdge("s2", "p2", "s3", "p2")}
	}
	cases := []struct {
		name  string
		nodes func() []topology.Node
		edges func() []topology.Edge
		want  []map[string]any // params of each alert; nil: none
		key   string
	}{
		{
			name: "three switches in a ring", nodes: triangle, edges: triangleEdges,
			key: "loop|dev:s1,dev:s2,dev:s3",
			want: []map[string]any{{
				"signal": "ring", "node": "s2", "port": "p2", "peer": "s3", "peer_port": "p2",
				"nodes": []string{"dev:s2", "dev:s1", "dev:s3"}, "switches": "s2, s1, s3",
			}},
		},
		{
			name: "spanning tree blocks a port", edges: triangleEdges,
			nodes: func() []topology.Node {
				ns := triangle()
				ns[2].Device.Interfaces[1] = stp(ethPort("p2"), model.PortStpStateBlocking)
				return ns
			},
		},
		{
			name: "a port of the ring is down", edges: triangleEdges,
			nodes: func() []topology.Node {
				ns := triangle()
				ns[1].Device.Interfaces[1].Up = model.Ptr(false)
				return ns
			},
		},
		{
			name: "a link of the ring is only inferred", nodes: triangle,
			edges: func() []topology.Edge {
				es := triangleEdges()
				es[2].Kind = topology.EdgeInferred
				return es
			},
		},
		{
			name: "the VLANs of the ring do not meet", edges: triangleEdges,
			nodes: func() []topology.Node {
				ns := triangle()
				ns[1].Device.Interfaces[1] = withVlan(ethPort("p2"), 20)
				ns[2].Device.Interfaces[1] = withVlan(ethPort("p2"), 20)
				for _, n := range ns {
					n.Device.Interfaces[0] = withVlan(n.Device.Interfaces[0], 10)
				}
				ns[0].Device.Interfaces[1] = withVlan(ethPort("p2"), 10)
				return ns
			},
		},
		{
			name: "two cables between two switches",
			nodes: func() []topology.Node {
				s1 := bridgeNode("s1", "switch", "", ethPort("p1"), ethPort("p2"))
				s1.Device.Neighbors = []model.Neighbor{heard("p1", "s2", "p1"), heard("p2", "s2", "p2")}
				return []topology.Node{s1, bridgeNode("s2", "switch", "", ethPort("p1"), ethPort("p2"))}
			},
			// The map draws them as one link.
			edges: func() []topology.Edge { return []topology.Edge{lldpEdge("s1", "p1", "s2", "p1")} },
			key:   "loop|dev:s1,dev:s2",
			want: []map[string]any{{
				"signal": "ring", "node": "s2", "port": "p2", "peer": "s1", "peer_port": "p2",
				"nodes": []string{"dev:s1", "dev:s2"}, "switches": "s1, s2",
			}},
		},
		{
			name: "two cables of a LAG between two switches",
			nodes: func() []topology.Node {
				s1 := bridgeNode("s1", "switch", "", inLag(ethPort("p1"), "lag1"), inLag(ethPort("p2"), "lag1"))
				s1.Device.Neighbors = []model.Neighbor{heard("p1", "s2", "p1"), heard("p2", "s2", "p2")}
				s2 := bridgeNode("s2", "switch", "", inLag(ethPort("p1"), "ae0"), inLag(ethPort("p2"), "ae0"))
				s2.Device.Neighbors = []model.Neighbor{heard("p1", "s1", "p1"), heard("p2", "s1", "p2")}
				return []topology.Node{s1, s2}
			},
			edges: func() []topology.Edge { return []topology.Edge{lldpEdge("s1", "lag1", "s2", "ae0")} },
		},
		{
			name: "two cables in different VLANs",
			nodes: func() []topology.Node {
				s1 := bridgeNode("s1", "switch", "", withVlan(ethPort("p1"), 10), withVlan(ethPort("p2"), 20))
				s1.Device.Neighbors = []model.Neighbor{heard("p1", "s2", "p1"), heard("p2", "s2", "p2")}
				return []topology.Node{s1, bridgeNode("s2", "switch", "", withVlan(ethPort("p1"), 10), withVlan(ethPort("p2"), 20))}
			},
			edges: func() []topology.Edge { return []topology.Edge{lldpEdge("s1", "p1", "s2", "p1")} },
		},
		{
			name: "a router whose ports are routed",
			nodes: func() []topology.Node {
				return append(triangle()[1:], bridgeNode("fw", "firewall", "", ethPort("igc1"), ethPort("igc2")))
			},
			edges: func() []topology.Edge {
				return []topology.Edge{lldpEdge("fw", "igc1", "s2", "p1"), lldpEdge("fw", "igc2", "s3", "p1"), lldpEdge("s2", "p2", "s3", "p2")}
			},
		},
		{
			name: "a router bridging its ports",
			nodes: func() []topology.Node {
				fw := bridgeNode("fw", "firewall", "", ethPort("igc1"), ethPort("igc2"),
					model.Interface{Name: "br0", Type: model.Ptr(model.InterfaceTypeBridge), Members: []string{"igc1", "igc2"}})
				return append(triangle()[1:], fw)
			},
			edges: func() []topology.Edge {
				return []topology.Edge{lldpEdge("fw", "igc1", "s2", "p1"), lldpEdge("fw", "igc2", "s3", "p1"), lldpEdge("s2", "p2", "s3", "p2")}
			},
			// Walked from the router: the cable between the two switches is the one to unplug.
			key: "loop|dev:fw,dev:s2,dev:s3",
			want: []map[string]any{{
				"signal": "ring", "node": "s2", "port": "p2", "peer": "s3", "peer_port": "p2",
				"nodes": []string{"dev:s2", "dev:fw", "dev:s3"}, "switches": "s2, fw, s3",
			}},
		},
		{
			name: "an unmanaged switch that forwards LLDP",
			nodes: func() []topology.Node {
				ns := triangle()
				ns[0].Device.Neighbors = []model.Neighbor{heard("p1", "s2", "p1"), heard("p1", "s3", "p1")}
				ns[1].Device.Neighbors = []model.Neighbor{heard("p1", "s1", "p1"), heard("p1", "s3", "p1")}
				ns[2].Device.Neighbors = []model.Neighbor{heard("p1", "s1", "p1"), heard("p1", "s2", "p1")}
				return ns
			},
			edges: func() []topology.Edge {
				return []topology.Edge{lldpEdge("s1", "p1", "s2", "p1"), lldpEdge("s1", "p1", "s3", "p1"), lldpEdge("s2", "p1", "s3", "p1")}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := loops(Input{Topology: topology.Topology{Nodes: c.nodes(), Edges: c.edges()}})
			if len(got) != len(c.want) {
				t.Fatalf("%d loops, want %d: %+v", len(got), len(c.want), got)
			}
			for i, w := range c.want {
				if got[i].Key != c.key || got[i].Severity != Critical || !reflect.DeepEqual(got[i].Params, w) {
					t.Fatalf("got %s %s %v, want %s %v", got[i].Key, got[i].Severity, got[i].Params, c.key, w)
				}
			}
		})
	}
}

func TestLoopMACTable(t *testing.T) {
	const (
		own    = model.MACAddress("02:00:00:00:00:01")
		client = model.MACAddress("aa:bb:cc:00:00:01")
		vrrp   = model.MACAddress("00:00:5e:00:01:01")
	)
	fdb := func(mac model.MACAddress, port string, vlan uint16) model.FdbEntry {
		return model.FdbEntry{MAC: mac, Port: port, Vlan: model.Ptr(vlan)}
	}
	sw := func(entries ...model.FdbEntry) topology.Node {
		n := bridgeNode("s1", "switch", string(own), ethPort("p1"), ethPort("p3"), ethPort("p4"),
			model.Interface{Name: "wlan0", Type: model.Ptr(model.InterfaceTypeWireless)},
			model.Interface{Name: "wlan1", Type: model.Ptr(model.InterfaceTypeWireless)})
		n.Device.Fdb = entries
		return n
	}
	ap := bridgeNode("ap", "ap", "", ethPort("eth0"))
	uplink := lldpEdge("s1", "p1", "ap", "eth0")
	clientKey := "dev:s1|10|" + string(client) + "|p3,p4"
	cases := []struct {
		name   string
		node   topology.Node
		rounds int // History.Loops of the candidate
		signal string
		ports  string
		port   string
	}{
		{name: "the switch learns its own address on an edge port", node: sw(fdb(own, "p3", 1)), signal: "own_mac", ports: "p3", port: "p3"},
		{name: "a port's own address on that port (a Linux bridge)", node: func() topology.Node {
			n := sw(fdb("02:00:00:00:00:03", "p3", 1))
			n.Device.Interfaces[1].MAC = model.Ptr(model.MACAddress("02:00:00:00:00:03"))
			return n
		}()},
		{name: "its own address on the uplink (the loop is beyond)", node: sw(fdb(own, "p1", 1))},
		{name: "a client on two edge ports, two rounds in a row", node: sw(fdb(client, "p3", 10), fdb(client, "p4", 10)), rounds: 2, signal: "client_mac", ports: "p3, p4", port: "p4"},
		{name: "a client on two edge ports for one round (roaming)", node: sw(fdb(client, "p3", 10), fdb(client, "p4", 10)), rounds: 1},
		{name: "a client in two VLANs", node: sw(fdb(client, "p3", 10), fdb(client, "p4", 20)), rounds: 2},
		{name: "a client on an edge port and the uplink", node: sw(fdb(client, "p3", 10), fdb(client, "p1", 10)), rounds: 2},
		{name: "a virtual router address on two ports", node: sw(fdb(vrrp, "p3", 10), fdb(vrrp, "p4", 10)), rounds: 2},
		{name: "a client on two radios", node: sw(fdb(client, "wlan0", 10), fdb(client, "wlan1", 10)), rounds: 2},
		{name: "a hypervisor and its VMs on one port", node: sw(fdb(client, "p3", 10), fdb("aa:bb:cc:00:00:02", "p3", 10), fdb("aa:bb:cc:00:00:03", "p3", 10)), rounds: 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			topo := topology.Topology{Nodes: []topology.Node{c.node, ap}, Edges: []topology.Edge{uplink}}
			got := loops(Input{Topology: topo, History: History{Loops: map[string]int{clientKey: c.rounds}}})
			if c.signal == "" {
				if len(got) != 0 {
					t.Fatalf("want no loop, got %+v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("%d loops, want 1: %+v", len(got), got)
			}
			p := got[0].Params
			if got[0].Key != "loop|dev:s1" || got[0].NodeID != "dev:s1" || got[0].Severity != Critical ||
				p["signal"] != c.signal || p["ports"] != c.ports || p["port"] != c.port || p["node"] != "s1" {
				t.Fatalf("got %+v", got[0])
			}
		})
	}
}

func TestClientLoops(t *testing.T) {
	n := bridgeNode("s1", "switch", "", ethPort("p3"), ethPort("p4"), ethPort("p5"))
	n.Device.Fdb = []model.FdbEntry{
		{MAC: "aa:bb:cc:00:00:01", Port: "p4", Vlan: model.Ptr(uint16(10))},
		{MAC: "aa:bb:cc:00:00:01", Port: "p3", Vlan: model.Ptr(uint16(10))},
		{MAC: "aa:bb:cc:00:00:02", Port: "p5", Vlan: model.Ptr(uint16(10))},
		{MAC: "aa:bb:cc:00:00:03", Port: "p3", Vlan: model.Ptr(uint16(10))},
		{MAC: "aa:bb:cc:00:00:03", Port: "p5", Vlan: model.Ptr(uint16(20))},
	}
	got := ClientLoops(topology.Topology{Nodes: []topology.Node{n}})
	want := map[string]string{"dev:s1|10|aa:bb:cc:00:00:01|p3,p4": "dev:s1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A switch on a ring raises no alert of its own: the ring's speaks for it.
func TestLoopOneAlertPerLoop(t *testing.T) {
	s1 := bridgeNode("s1", "switch", "02:00:00:00:00:01", ethPort("p1"), ethPort("p2"), ethPort("p3"))
	s1.Device.Neighbors = []model.Neighbor{heard("p1", "s2", "p1"), heard("p2", "s2", "p2")}
	s1.Device.Fdb = []model.FdbEntry{{MAC: "02:00:00:00:00:01", Port: "p3"}}
	topo := topology.Topology{
		Nodes: []topology.Node{s1, bridgeNode("s2", "switch", "", ethPort("p1"), ethPort("p2"))},
		Edges: []topology.Edge{lldpEdge("s1", "p1", "s2", "p1")},
	}
	got := loops(Input{Topology: topo})
	if len(got) != 1 || got[0].Params["signal"] != "ring" {
		t.Fatalf("got %+v", got)
	}
}
