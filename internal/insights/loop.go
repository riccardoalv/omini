package insights

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// LoopRounds is how many rounds in a row a client MAC must be learned on two
// edge ports of a switch before it is told as a loop: a phone roaming
// between access points, or a VM migrating, shows on both for a round at most.
const LoopRounds = 2

func init() { Rules["loop"] = loop }

// Signals of a loop (the "signal" parameter of the alert).
const (
	loopRing      = "ring"       // links cabled in a ring, spanning tree blocking none of them
	loopOwnMAC    = "own_mac"    // a switch learns its own address on one of its ports
	loopClientMAC = "client_mac" // a client learned on two edge ports at once, two rounds in a row
)

// loop: a switching loop, found without relying on spanning tree, from what
// Omini already reads. One alert per loop: a ring of links (keyed by the
// devices on it), else one per switch for what its MAC table shows (its own
// address on one of its ports, or a client on two of its edge ports). A
// switch on a ring raises no alert of its own: the ring's speaks for it.
func loop(in Input, idx index) []Insight {
	out := rings(in.Topology, idx)
	onRing := map[string]bool{}
	for _, r := range out {
		for _, id := range r.Params["nodes"].([]string) {
			onRing[id] = true
		}
	}
	up := uplinkPorts(in.Topology, idx)
	clients := clientLoops(in.Topology, up)
	for _, n := range devices(in) {
		if onRing[n.ID] || !infrastructure(n) {
			continue
		}
		if mac, ports := ownMACLearned(n, up[n.ID]); len(ports) > 0 {
			out = append(out, localLoop(n, loopOwnMAC, mac, ports))
			continue
		}
		// The first candidate seen long enough (they are sorted).
		for _, c := range clients[n.ID] {
			if in.History.Loops[c.key] >= LoopRounds {
				out = append(out, localLoop(n, loopClientMAC, c.mac, c.ports))
				break
			}
		}
	}
	return out
}

// localLoop is the alert of a loop one switch shows by itself: the cable to
// unplug is on the last of the ports (any of them breaks it).
func localLoop(n *topology.Node, signal string, mac model.MACAddress, ports []string) Insight {
	return Insight{
		Key: "loop|" + n.ID, Rule: "loop", Severity: Critical, NodeID: n.ID,
		Params: map[string]any{
			"signal": signal, "node": n.Label, "nodes": []string{n.ID}, "mac": string(mac),
			"ports": strings.Join(ports, ", "), "port": ports[len(ports)-1],
		},
	}
}

// ClientLoops are this round's candidates for the client MAC signal, by key
// (the collector counts the rounds in a row each is seen: History.Loops),
// with the node of the switch.
func ClientLoops(t topology.Topology) map[string]string {
	idx := index{byID: map[string]*topology.Node{}}
	for i := range t.Nodes {
		idx.byID[t.Nodes[i].ID] = &t.Nodes[i]
	}
	out := map[string]string{}
	for id, list := range clientLoops(t, uplinkPorts(t, idx)) {
		for _, c := range list {
			out[c.key] = id
		}
	}
	return out
}

type clientLoop struct {
	key   string
	mac   model.MACAddress
	ports []string
}

// clientLoops: per switch, the client MACs its table learns on two or more
// edge ports in the same VLAN (a MAC in two VLANs is a host with a port in
// each, not a loop). Edge ports are those to no network device: not links
// to switches, routers or access points, nor LAGs, nor radios.
func clientLoops(t topology.Topology, up map[string]map[string]bool) map[string][]clientLoop {
	out := map[string][]clientLoop{}
	for i := range t.Nodes {
		n := &t.Nodes[i]
		if n.Kind != topology.KindDevice || n.Device == nil || !infrastructure(n) {
			continue
		}
		p := portsOf(n)
		own := ownMACs(n)
		type vm struct {
			vlan uint16
			mac  model.MACAddress
		}
		seen := map[vm][]string{}
		for _, e := range n.Device.Fdb {
			if e.MAC.IsGroup() || e.MAC.IsVirtualRouter() || own[e.MAC] != nil || !p.edge(e.Port, up[n.ID]) {
				continue
			}
			k := vm{model.Deref(e.Vlan), e.MAC}
			if !slices.Contains(seen[k], e.Port) {
				seen[k] = append(seen[k], e.Port)
			}
		}
		for k, ports := range seen {
			if len(ports) < 2 {
				continue
			}
			slices.Sort(ports)
			key := n.ID + "|" + strconv.Itoa(int(k.vlan)) + "|" + string(k.mac) + "|" + strings.Join(ports, ",")
			out[n.ID] = append(out[n.ID], clientLoop{key: key, mac: k.mac, ports: ports})
		}
		slices.SortFunc(out[n.ID], func(a, b clientLoop) int { return strings.Compare(a.key, b.key) })
	}
	return out
}

// uplinkPorts: per node, the ports that link it to a network device (a
// switch, router, firewall or access point, managed or announced by LLDP).
// A segment (an unmanaged switch Omini guessed) is no uplink: a loop through
// one is what the client MAC signal finds.
func uplinkPorts(t topology.Topology, idx index) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	mark := func(id, port string) {
		if out[id] == nil {
			out[id] = map[string]bool{}
		}
		out[id][port] = true
	}
	for _, e := range t.Edges {
		if e.Kind == topology.EdgeWifi || e.Kind == topology.EdgeVPN {
			continue
		}
		src, dst := idx.byID[e.Source], idx.byID[e.Target]
		if src == nil || dst == nil {
			continue
		}
		if dst.Kind != topology.KindSegment && infrastructure(dst) {
			mark(src.ID, e.SourcePort)
		}
		if src.Kind != topology.KindSegment && infrastructure(src) {
			mark(dst.ID, e.TargetPort)
		}
	}
	return out
}

// ownMACLearned: the switch learns one of its own addresses on one of its
// edge ports, so what it sends comes back to it. Its addresses on their own
// port (a Linux bridge lists each port's address there), on a port of
// another bridge (a router's LAN and guest bridges on the same switch) and
// on an uplink (the loop is beyond the next switch, which tells it) are not.
func ownMACLearned(n *topology.Node, up map[string]bool) (model.MACAddress, []string) {
	p := portsOf(n)
	own := ownMACs(n)
	var mac model.MACAddress
	var ports []string
	for _, e := range n.Device.Fdb {
		owners, ok := own[e.MAC]
		if !ok || e.MAC.IsGroup() || e.MAC.IsVirtualRouter() || !p.edge(e.Port, up) {
			continue
		}
		if slices.ContainsFunc(owners, func(o string) bool {
			return o == e.Port || o == p.end(e.Port) || (o != "" && p.domain(o) != p.domain(e.Port))
		}) {
			continue
		}
		if mac == "" || e.MAC < mac {
			mac = e.MAC
		}
		if !slices.Contains(ports, e.Port) {
			ports = append(ports, e.Port)
		}
	}
	slices.Sort(ports)
	return mac, ports
}

// ownMACs: the device's addresses, with the interfaces that hold each (none
// for the device's own: its chassis address).
func ownMACs(n *topology.Node) map[model.MACAddress][]string {
	out := map[model.MACAddress][]string{}
	add := func(m model.MACAddress, iface string) {
		if m == "" {
			return
		}
		if iface == "" {
			if out[m] == nil {
				out[m] = []string{}
			}
			return
		}
		out[m] = append(out[m], iface)
	}
	add(model.MACAddress(n.MAC), "")
	for _, m := range n.Device.MACs {
		add(m, "")
	}
	for _, i := range n.Device.Interfaces {
		if i.MAC != nil {
			add(*i.MAC, i.Name)
		}
	}
	return out
}

// ports is what a device says about its ports: their LAGs and bridges.
type ports struct {
	n      *topology.Node
	byName map[string]*model.Interface
	lag    map[string]string // member → its LAG
	bridge map[string]string // port or LAG → its bridge
}

func portsOf(n *topology.Node) ports {
	p := ports{n: n, byName: map[string]*model.Interface{}, lag: map[string]string{}, bridge: map[string]string{}}
	if n.Device == nil {
		return p
	}
	ifs := n.Device.Interfaces
	lags := map[string]bool{}
	for i := range ifs {
		p.byName[ifs[i].Name] = &ifs[i]
		if l := model.Deref(ifs[i].Lag); l != "" {
			p.lag[ifs[i].Name] = l
			lags[l] = true
		}
		if model.Deref(ifs[i].Type) == model.InterfaceTypeLag {
			lags[ifs[i].Name] = true
		}
	}
	for i := range ifs {
		for _, m := range ifs[i].Members {
			switch {
			case lags[ifs[i].Name]:
				if p.lag[m] == "" {
					p.lag[m] = ifs[i].Name
				}
			default:
				p.bridge[m] = ifs[i].Name
			}
		}
	}
	return p
}

// end is what a link on the port ends on: its LAG when it is a member (the
// cables of a LAG are one link, never a ring).
func (p ports) end(port string) string {
	if l := p.lag[port]; l != "" {
		return l
	}
	return port
}

// routed: a router or firewall forwards frames only between the ports of a
// bridge; a port in none is routed (it joins no loop).
func routed(n *topology.Node) bool { return n.Role == "router" || n.Role == "firewall" }

// domain is the bridge whose frames the port carries: a switch's, unless it
// says which bridge each port is in; "" for a routed port.
func (p ports) domain(port string) string {
	e := p.end(port)
	if b := p.bridge[e]; b != "" {
		return b
	}
	if b := p.bridge[port]; b != "" {
		return b
	}
	if routed(p.n) {
		return ""
	}
	return "*"
}

// blocked: no frames cross the port: spanning tree blocks it, it is down or
// turned off.
func (p ports) blocked(port string) bool {
	for _, name := range []string{port, p.end(port)} {
		x := p.byName[name]
		if x == nil {
			continue
		}
		if (x.Up != nil && !*x.Up) || (x.Enabled != nil && !*x.Enabled) {
			return true
		}
		if s := x.Stp; s != nil && s.State != nil &&
			(*s.State == model.PortStpStateBlocking || *s.State == model.PortStpStateDisabled) {
			return true
		}
	}
	return false
}

// vlans the port carries (untagged and tagged); known false when it does not say.
func (p ports) vlans(port string) (map[uint16]bool, bool) {
	x := p.byName[p.end(port)]
	if x == nil || x.Vlans == nil {
		x = p.byName[port]
	}
	if x == nil || x.Vlans == nil || (x.Vlans.Untagged == nil && len(x.Vlans.Tagged) == 0) {
		return nil, false
	}
	out := map[uint16]bool{}
	if x.Vlans.Untagged != nil {
		out[*x.Vlans.Untagged] = true
	}
	for _, v := range x.Vlans.Tagged {
		out[v] = true
	}
	return out, true
}

// edge: a port to end devices only (see clientLoops); a port the device does
// not list is not judged.
func (p ports) edge(port string, uplinks map[string]bool) bool {
	x := p.byName[port]
	if x == nil || uplinks[port] || uplinks[p.end(port)] || p.lag[port] != "" || model.Deref(x.Wan) {
		return false
	}
	switch model.Deref(x.Type) {
	case "", model.InterfaceTypeEthernet:
	default:
		return false // a radio (clients roam), a LAG, a bridge, a VLAN...
	}
	if s := x.Stp; s != nil && s.Role != nil {
		switch *s.Role {
		case model.PortStpRoleRoot, model.PortStpRoleAlternate, model.PortStpRoleBackup:
			return false // it faces another bridge
		}
	}
	return true
}

// l2link is one cable (or LAG) between two network devices, by the ports at
// its ends (LAG names for a LAG's members; "" when not known).
type l2link struct {
	a, ap, b, bp string
}

// l2Links: the links between network devices that a discovery protocol
// confirms (never inferred ones), with a cable more between the same two
// devices told apart (the map draws them as one link). A port with more
// than one neighbor (an unmanaged switch that forwards LLDP) is left out:
// those neighbors are not cabled to each other.
func l2Links(t topology.Topology, idx index, pp map[string]ports) []l2link {
	shared := map[string]map[string]bool{}
	peers := map[string][]*topology.Node{}
	var links []l2link
	end := func(id, port string) string {
		if p, ok := pp[id]; ok {
			return p.end(port)
		}
		return port
	}
	add := func(a, ap, b, bp string) {
		ap, bp = end(a, ap), end(b, bp)
		if b < a {
			a, ap, b, bp = b, bp, a, ap
		}
		// The same cable from the other end, or with a port more known.
		for i := range links {
			l := &links[i]
			if l.a != a || l.b != b {
				continue
			}
			if (ap != "" && l.ap == ap) || (bp != "" && l.bp == bp) ||
				((l.ap == "" || ap == "" || l.ap == ap) && (l.bp == "" || bp == "" || l.bp == bp)) {
				l.ap, l.bp = cmp.Or(l.ap, ap), cmp.Or(l.bp, bp)
				return
			}
		}
		links = append(links, l2link{a, ap, b, bp})
	}
	// The ports with several neighbors, by the edges and by what the devices hear.
	edgePeers := map[string]map[string]map[string]bool{}
	notePeer := func(id, port, peer string) {
		if port == "" {
			return
		}
		if edgePeers[id] == nil {
			edgePeers[id] = map[string]map[string]bool{}
		}
		if edgePeers[id][port] == nil {
			edgePeers[id][port] = map[string]bool{}
		}
		edgePeers[id][port][peer] = true
	}
	var edges []topology.Edge
	for _, e := range t.Edges {
		src, dst := idx.byID[e.Source], idx.byID[e.Target]
		if e.Kind != topology.EdgeLLDP || e.Standby || src == nil || dst == nil ||
			!infrastructure(src) || !infrastructure(dst) || src.Kind == topology.KindSegment || dst.Kind == topology.KindSegment {
			continue
		}
		edges = append(edges, e)
		notePeer(src.ID, e.SourcePort, dst.ID)
		notePeer(dst.ID, e.TargetPort, src.ID)
		peers[src.ID] = append(peers[src.ID], dst)
		peers[dst.ID] = append(peers[dst.ID], src)
	}
	for id, byPort := range edgePeers {
		for port, set := range byPort {
			if len(set) > 1 {
				if shared[id] == nil {
					shared[id] = map[string]bool{}
				}
				shared[id][port] = true
			}
		}
	}
	type heard struct {
		local, peer, remote string
	}
	var extra []heard
	for _, id := range sortedIDs(pp) {
		n := idx.byID[id]
		if n.Device == nil {
			continue
		}
		direct := map[string]bool{}
		who := map[string]map[string]bool{}
		for _, nb := range n.Device.Neighbors {
			if model.Deref(nb.Protocol) == model.NeighborProtocolLldp {
				direct[nb.LocalPort] = true
			}
		}
		for i := range n.Device.Neighbors {
			nb := &n.Device.Neighbors[i]
			proto := model.Deref(nb.Protocol)
			if proto == model.NeighborProtocolOther ||
				(direct[nb.LocalPort] && (proto == model.NeighborProtocolCdp || proto == model.NeighborProtocolMndp)) {
				continue // a declared link (a VM), or heard through a bridge
			}
			if who[nb.LocalPort] == nil {
				who[nb.LocalPort] = map[string]bool{}
			}
			who[nb.LocalPort][neighborID(nb)] = true
			if i := slices.IndexFunc(peers[id], func(m *topology.Node) bool { return hears(nb, m) }); i >= 0 {
				extra = append(extra, heard{nb.LocalPort, peers[id][i].ID, model.Deref(nb.RemotePort)})
			}
		}
		for port, set := range who {
			if len(set) > 1 {
				if shared[id] == nil {
					shared[id] = map[string]bool{}
				}
				shared[id][port] = true
			}
		}
		for _, h := range extra {
			add(id, h.local, h.peer, h.remote)
		}
		extra = extra[:0]
	}
	for _, e := range edges {
		add(e.Source, e.SourcePort, e.Target, e.TargetPort)
	}
	out := links[:0]
	for _, l := range links {
		if shared[l.a][l.ap] || shared[l.b][l.bp] {
			continue
		}
		out = append(out, l)
	}
	slices.SortFunc(out, func(x, y l2link) int {
		return cmp.Or(strings.Compare(x.a, y.a), strings.Compare(x.b, y.b),
			strings.Compare(x.ap, y.ap), strings.Compare(x.bp, y.bp))
	})
	return out
}

func neighborID(nb *model.Neighbor) string {
	switch {
	case nb.RemoteMAC != nil:
		return "mac:" + string(*nb.RemoteMAC)
	case nb.RemoteName != nil:
		return "name:" + strings.ToLower(*nb.RemoteName)
	case nb.RemoteIP != nil:
		return "ip:" + *nb.RemoteIP
	}
	return ""
}

// hears: the neighbor is that node (by its MAC, address or name).
func hears(nb *model.Neighbor, n *topology.Node) bool {
	if m := nb.RemoteMAC; m != nil {
		if string(*m) == n.MAC {
			return true
		}
		if n.Device != nil && (slices.Contains(n.Device.MACs, *m) ||
			slices.ContainsFunc(n.Device.Interfaces, func(i model.Interface) bool { return i.MAC != nil && *i.MAC == *m })) {
			return true
		}
	}
	if ip := nb.RemoteIP; ip != nil && *ip != "" {
		if *ip == n.IP || (n.Device != nil && slices.Contains(n.Device.IPs, *ip)) {
			return true
		}
	}
	if nb.RemoteName != nil {
		short := func(s string) string { s, _, _ = strings.Cut(strings.ToLower(s), "."); return s }
		want := short(*nb.RemoteName)
		names := []string{n.Label, n.Hostname}
		if n.Device != nil {
			names = append(names, n.Device.Name)
		}
		for _, s := range names {
			if s != "" && short(s) == want {
				return true
			}
		}
	}
	return false
}

func sortedIDs[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// rings: the cycles of links between network devices on which every port
// forwards (spanning tree blocks none, none is down), in a VLAN they all
// carry. The graph's vertices are bridges (a router's bridge, a switch), so
// a router's routed ports close no ring. Walked from the routers, the link
// that closes each cycle is the one to unplug: everyone keeps their shortest
// way to the router.
func rings(t topology.Topology, idx index) []Insight {
	pp := map[string]ports{}
	for i := range t.Nodes {
		if n := &t.Nodes[i]; infrastructure(n) && n.Kind != topology.KindSegment {
			pp[n.ID] = portsOf(n)
		}
	}
	type gedge struct {
		u, w   string // vertices
		l      l2link
		vlans  map[uint16]bool
		anyVID bool
	}
	vertex := func(id, port string) string {
		d := pp[id].domain(port)
		if d == "" {
			return ""
		}
		return id + "#" + d
	}
	var edges []gedge
	all := map[uint16]bool{}
	for _, l := range l2Links(t, idx, pp) {
		if pp[l.a].blocked(l.ap) || pp[l.b].blocked(l.bp) {
			continue
		}
		u, w := vertex(l.a, l.ap), vertex(l.b, l.bp)
		if u == "" || w == "" {
			continue
		}
		e := gedge{u: u, w: w, l: l, anyVID: true}
		va, ka := pp[l.a].vlans(l.ap)
		vb, kb := pp[l.b].vlans(l.bp)
		switch {
		case ka && kb:
			e.vlans, e.anyVID = map[uint16]bool{}, false
			for v := range va {
				if vb[v] {
					e.vlans[v] = true
				}
			}
		case ka:
			e.vlans, e.anyVID = va, false
		case kb:
			e.vlans, e.anyVID = vb, false
		}
		for v := range e.vlans {
			all[v] = true
		}
		edges = append(edges, e)
	}
	vids := []uint16{0}
	if len(all) > 0 {
		vids = vids[:0]
		for v := range all {
			vids = append(vids, v)
		}
		slices.Sort(vids)
	}
	seen := map[string]bool{}
	var out []Insight
	for _, vid := range vids {
		var use []int
		adj := map[string][]int{}
		for i, e := range edges {
			if e.anyVID || e.vlans[vid] {
				use = append(use, i)
				adj[e.u] = append(adj[e.u], i)
				adj[e.w] = append(adj[e.w], i)
			}
		}
		other := func(i int, v string) string {
			if edges[i].u == v {
				return edges[i].w
			}
			return edges[i].u
		}
		// Walk from the routers first, then whatever is left.
		roots := sortedIDs(adj)
		slices.SortStableFunc(roots, func(x, y string) int {
			rx, ry := routed(idx.byID[strings.SplitN(x, "#", 2)[0]]), routed(idx.byID[strings.SplitN(y, "#", 2)[0]])
			switch {
			case rx && !ry:
				return -1
			case ry && !rx:
				return 1
			}
			return 0
		})
		parent, depth := map[string]int{}, map[string]int{}
		tree := map[int]bool{}
		for _, r := range roots {
			if _, ok := depth[r]; ok {
				continue
			}
			depth[r], parent[r] = 0, -1
			queue := []string{r}
			for len(queue) > 0 {
				v := queue[0]
				queue = queue[1:]
				for _, i := range adj[v] {
					w := other(i, v)
					if _, ok := depth[w]; ok {
						continue
					}
					depth[w], parent[w], tree[i] = depth[v]+1, i, true
					queue = append(queue, w)
				}
			}
		}
		for _, i := range use {
			if tree[i] {
				continue
			}
			e := edges[i]
			// The cycle: up from both ends to where their ways meet.
			var left, right []string
			x, y := e.u, e.w
			for x != y {
				if depth[x] >= depth[y] {
					left = append(left, x)
					x = other(parent[x], x)
				} else {
					right = append(right, y)
					y = other(parent[y], y)
				}
			}
			cycle := append(slices.Clip(left), x)
			for j := len(right) - 1; j >= 0; j-- {
				cycle = append(cycle, right[j])
			}
			var ids []string
			for _, v := range cycle {
				id := strings.SplitN(v, "#", 2)[0]
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
			key := slices.Clone(ids)
			slices.Sort(key)
			k := "loop|" + strings.Join(key, ",")
			if seen[k] {
				continue
			}
			seen[k] = true
			// Unplug at the end farther from the routers (where its port is known).
			at, atPort, peer, peerPort := e.l.a, e.l.ap, e.l.b, e.l.bp
			if depth[e.w] > depth[e.u] {
				at, atPort, peer, peerPort = peer, peerPort, at, atPort
			}
			if atPort == "" && peerPort != "" {
				at, atPort, peer, peerPort = peer, peerPort, at, atPort
			}
			labels := make([]string, len(ids))
			for j, id := range ids {
				labels[j] = idx.label(id)
			}
			out = append(out, Insight{
				Key: k, Rule: "loop", Severity: Critical, NodeID: at,
				Params: map[string]any{
					"signal": loopRing, "node": idx.label(at), "port": atPort,
					"peer": idx.label(peer), "peer_port": peerPort,
					"nodes": ids, "switches": strings.Join(labels, ", "),
				},
			})
		}
	}
	return out
}
