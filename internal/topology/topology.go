// Package topology turns the devices reported by all integrations into a
// network map: nodes (devices, unmanaged gear, segments, clients) and edges
// (who is plugged into what, on which port).
//
// Build is a pure function: no I/O, deterministic output, easy to test with
// fixtures. The algorithm is described in the README ("How the topology is built").
package topology

import (
	"cmp"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/riccardoalv/omini/internal/classify"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/oui"
)

// Source is the output of one integration instance.
type Source struct {
	IntegrationID int64
	Online        bool // false when the last collection failed (devices are the last known state)
	Devices       []model.Device
}

type NodeKind string

const (
	KindDevice    NodeKind = "device"    // managed: data comes from an integration
	KindUnmanaged NodeKind = "unmanaged" // seen via LLDP but not integrated
	KindSegment   NodeKind = "segment"   // inferred: several MACs behind one port (dumb switch, AP, hypervisor)
	KindClient    NodeKind = "client"    // end device (phone, laptop, TV...)
	KindApp       NodeKind = "app"       // a web application running on a device (Jellyfin, qBittorrent...)
	KindWAN       NodeKind = "wan"       // an internet uplink of a router or firewall
)

type EdgeKind string

const (
	EdgeLLDP     EdgeKind = "lldp"     // confirmed by a discovery protocol
	EdgeFDB      EdgeKind = "fdb"      // from a switch MAC table
	EdgeWifi     EdgeKind = "wifi"     // from an AP registration table
	EdgeInferred EdgeKind = "inferred" // best guess (ARP, MAC seen behind an uplink...)
	EdgeVPN      EdgeKind = "vpn"      // a site-to-site tunnel between two routers
)

// SegmentMinMACs is the number of client MACs behind a single non-uplink port
// from which we assume there is an unmanaged switch/AP/host there.
const SegmentMinMACs = 3

// Rate is the traffic of an interface, in bits per second, averaged over
// the last polling interval. Rx is what the interface received.
type Rate struct {
	RxBps uint64 `json:"rx_bps"`
	TxBps uint64 `json:"tx_bps"`
	// Errors counted during the interval (see IntervalS).
	RxErrors uint64 `json:"rx_errors,omitempty"`
	TxErrors uint64 `json:"tx_errors,omitempty"`
	// IntervalS is the time the errors were counted over, in seconds: the
	// last round (with a refresh run seconds before it: rounds that short are
	// not judged alone).
	IntervalS float64 `json:"interval_s,omitempty"`
}

// WANLink describes an internet uplink: the router's WAN interface, the
// physical port carrying it and its gateways.
type WANLink struct {
	Interface string          `json:"interface"`      // e.g. pppoe1
	Port      string          `json:"port,omitempty"` // physical port, e.g. re0
	SpeedMbps uint64          `json:"speed_mbps,omitempty"`
	IPs       []string        `json:"ips,omitempty"`
	Gateways  []model.Gateway `json:"gateways,omitempty"`
}

type Node struct {
	ID            string                 `json:"id"`
	Kind          NodeKind               `json:"kind"`
	Label         string                 `json:"label"`
	Role          string                 `json:"role,omitempty"`
	Online        bool                   `json:"online"`
	IntegrationID int64                  `json:"integration_id,omitempty"`
	Vendor        string                 `json:"vendor,omitempty"`
	Model         string                 `json:"model,omitempty"`
	IP            string                 `json:"ip,omitempty"`
	IPs6          []string               `json:"ips6,omitempty"` // IPv6 addresses: global and ULA first, then link-local (see ipv6.go)
	MAC           string                 `json:"mac,omitempty"`
	Hostname      string                 `json:"hostname,omitempty"`
	RandomMAC     bool                   `json:"random_mac,omitempty"`
	ParentID      string                 `json:"parent_id,omitempty"` // where a client/segment is attached
	RunsOn        string                 `json:"runs_on,omitempty"`   // a VM not drawn below its host (a router or firewall at the center, a card passed through to it): its host
	Port          string                 `json:"port,omitempty"`      // port (or radio) on the parent
	SSID          string                 `json:"ssid,omitempty"`
	SignalDBM     *int64                 `json:"signal_dbm,omitempty"`
	Band          string                 `json:"band,omitempty"`        // Wi-Fi clients: 2.4ghz, 5ghz, 6ghz
	LinkMbps      float64                `json:"link_mbps,omitempty"`   // Wi-Fi clients: link rate, when the AP reports it
	Flow          *Rate                  `json:"flow,omitempty"`        // Wi-Fi clients: current traffic (rx = download), as the AP measures it
	MACCount      int                    `json:"mac_count,omitempty"`   // segments (and the switch drawn in one's place): MACs seen behind the port
	Device        *model.Device          `json:"device,omitempty"`      // managed devices: full collected data
	WAN           *WANLink               `json:"wan,omitempty"`         // WAN nodes: the uplink
	PortLabels    map[string]string      `json:"port_labels,omitempty"` // the user's port descriptions
	Traffic       map[string]Rate        `json:"traffic,omitempty"`     // current rate per interface
	OS            string                 `json:"os,omitempty"`
	ReportedOS    string                 `json:"-"`                    // OS reported by an integration (input of the classifier)
	OpenPorts     []int                  `json:"open_ports,omitempty"` // found by the network scan
	Services      []string               `json:"services,omitempty"`   // mDNS/UPnP services
	Titles        []string               `json:"titles,omitempty"`     // web interface titles
	Web           []WebApp               `json:"web,omitempty"`        // web interfaces, one per port
	Banners       []string               `json:"banners,omitempty"`    // e.g. SSH version
	TTL           int                    `json:"ttl,omitempty"`        // ICMP reply TTL
	DHCP          *model.DhcpFingerprint `json:"dhcp,omitempty"`       // what it asks for when it requests an address
	Onvif         *model.Onvif           `json:"onvif,omitempty"`      // what it answered to the ONVIF WS-Discovery probe
	// Apps: the container or service that serves the app (set by the collector).
	Container *model.Container `json:"container,omitempty"`

	// Classification (set by the collector, see internal/classify).
	Type    string   `json:"type,omitempty"`
	Brand   string   `json:"brand,omitempty"`
	Product string   `json:"product,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
	Icon    string   `json:"icon,omitempty"` // logo chosen by the user (overrides product/OS/brand)

	// Configuration changes its integration can apply, and the ports whose
	// disabling would cut Omini or other gear off (set by the collector).
	Changes   []model.ChangeKind    `json:"changes,omitempty"`
	Protected map[string]Protection `json:"protected,omitempty"`
	// Reports are every integration's report of this device (SNMP and a
	// vendor plugin may both read it); ChangeVia is the one each change goes
	// through (set by the collector).
	Reports   []Report                    `json:"-"`
	ChangeVia map[model.ChangeKind]Report `json:"-"`

	Hidden   bool       `json:"hidden,omitempty"`    // hidden from the map by the user
	Note     string     `json:"note,omitempty"`      // the user's free note about the device
	OwnerID  int64      `json:"owner_id,omitempty"`  // the person who owns the device (0: nobody)
	LastSeen *time.Time `json:"last_seen,omitempty"` // offline nodes: when they were last present
	// Stopped: an integration that answered reports the device switched off
	// (a stopped VM or container): offline on purpose, not lost.
	Stopped bool `json:"stopped,omitempty"`
}

// Report is one integration's report of a device.
type Report struct {
	IntegrationID int64
	Device        *model.Device
}

// Protection is why disabling a port is destructive: Reason is "omini" (Omini
// reaches the device through it), "uplink" (the device's way to the rest of
// the network) or "gear" (other network gear hangs from it: Node).
type Protection struct {
	Reason string `json:"reason"`
	Node   string `json:"node,omitempty"`
}

// WebApp is a web interface on a node; App is the recognized application
// (an icon name of the app catalog), set by the collector.
type WebApp struct {
	Port  int    `json:"port"`
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	App   string `json:"app,omitempty"`
	// Cert holds the names on the certificate the interface presented over HTTPS.
	Cert *model.TlsCertificate `json:"cert,omitempty"`
}

type Edge struct {
	ID         string   `json:"id"`
	Source     string   `json:"source"` // upstream end (closer to the router)
	Target     string   `json:"target"`
	SourcePort string   `json:"source_port,omitempty"`
	TargetPort string   `json:"target_port,omitempty"`
	Kind       EdgeKind `json:"kind"`
	SpeedMbps  uint64   `json:"speed_mbps,omitempty"`
	// Lag: the link is a LAG of that many ports (its ports are the LAGs'
	// names, its speed their sum).
	Lag int `json:"lag,omitempty"`
	// Standby: spanning tree blocks one of its ports (a redundant link).
	Standby bool `json:"standby,omitempty"`
	// Down: a VPN tunnel whose peer is not connected (no end says it is).
	Down bool `json:"down,omitempty"`
}

type Topology struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
	// Attached: where clients were seen for sure this time (on an access
	// point's client list, alone on a switch port), by MAC — to remember
	// (Options.Attached).
	Attached map[model.MACAddress]Attachment `json:"-"`
	// The network scan's DHCP and DNS checks, from every source (a device that
	// holds them may be merged into another or dropped from the map).
	DhcpChecks []model.DhcpCheck `json:"dhcp_checks,omitempty"`
	DnsChecks  []model.DnsCheck  `json:"dns_checks,omitempty"`
	// DhcpCheckAddrs: addresses on the network each DHCP check ran on (by its
	// interface), from the device that holds it: which network it asked on.
	DhcpCheckAddrs map[string][]string `json:"-"`
}

// Attachment is where a client was last seen for sure: the access point it
// was associated with, or the switch port (or desk phone) it was plugged into.
type Attachment struct {
	Node string `json:"node"`
	Port string `json:"port"`
	WiFi bool   `json:"wifi"`
	SSID string `json:"ssid,omitempty"`
	Band string `json:"band,omitempty"`
}

type portKey struct{ node, port string }

type builder struct {
	// before: where clients were last seen for sure; attached: this time.
	before, attached map[model.MACAddress]Attachment
	nodes            map[string]*Node
	edges            map[string]*Edge
	byMAC            map[model.MACAddress]string
	byIP             map[string]string
	byName           map[string]string
	names            clientNames
	// uplinks are ports connected to infrastructure; value is the node on the other end.
	uplinks map[portKey]string
	// lastPort: where MACs missing from the MAC tables right now were last learned.
	lastPort map[model.MACAddress]portKey
	// fdbPorts lists where each MAC was learned; portMACs counts MACs per port.
	fdbPorts map[model.MACAddress][]portKey
	// macVLANs: the VLANs each MAC was learned in.
	macVLANs map[model.MACAddress][]uint16
	// wanVLANs: VLANs that carry a router's internet uplink (a WAN over a
	// VLAN through the switches): what is learned there is that uplink's
	// modem, under its WAN node.
	wanVLANs map[uint16]string
	portMACs map[portKey]int
	// wanPorts maps a router port that belongs to a WAN (the WAN interface,
	// its VLAN and physical port) to the WAN node: what is seen there is on
	// the internet side.
	wanPorts map[portKey]string
	// sources keeps every device record merged into a managed node (one per
	// integration that reports it), so no integration's data is lost.
	sources map[string][]*model.Device
	// beside: clients seen on the port towards a device that lists its own
	// clients without them — an unmanaged switch is on that port.
	beside map[portKey][]string
	// phones: switch ports with a desk phone on them (an LLDP neighbor that
	// announces itself as a telephone). Not uplinks: what else is learned on
	// such a port is the computer plugged into the phone.
	phones map[portKey]string
	// center: routers and firewalls with a real internet uplink (see centers).
	center map[string]bool
	// hangsBy: links an integration declared from one side only (a neighbor
	// of protocol "other": a VM under its host, a mesh satellite under its
	// unit), by edge key → the node that reported it. Only that node counts
	// as placed by the link: the other end is still placed on its port.
	hangsBy map[string]string
	// ndp: where each MAC is in a router's IPv6 neighbor table (like ARP);
	// v6: the IPv6 addresses seen for each MAC (NDP, DHCPv6 leases).
	ndp map[model.MACAddress]arpSeen
	v6  map[model.MACAddress][]string
	// now: the round's time; bound: MACs with a DHCP lease (IPv4 or IPv6)
	// that has not expired at now, the second source a stale neighbor needs.
	now   time.Time
	bound map[model.MACAddress]bool
	// swept: the directly connected subnets a network scan that answered
	// this round swept whole over ARP. An address there the scan did not see
	// did not answer: a router's neighbor entry or a lease does not make it
	// present.
	swept []netip.Prefix
	// byKey finds a device by its integration and key (a neighbor's
	// remote_key); reportedBy is the integration of each device record.
	byKey      map[deviceRef]string
	reportedBy map[*model.Device]int64
	// stopped: device records an answering integration reports switched off
	// (see switchOffStopped).
	stopped map[*model.Device]bool
	// self: the addresses of the machine Omini runs on (Options.Self).
	self []string
	// local: the node of the devices integrations reach on a loopback
	// address: all of them are the machine Omini runs on, one node.
	local string
}

// deviceRef is a device as its integration names it: by its key.
type deviceRef struct {
	integration int64
	key         string
}

// Build computes the topology for the given sources.
// PortRef is a port of a device on the map, e.g. where a MAC was learned.
type PortRef struct {
	Node string `json:"node"`
	Port string `json:"port"`
}

// Options tune a build.
type Options struct {
	// LastSeen holds, per MAC, the switch port where it was last learned.
	// Switches forget idle MACs after a few minutes (a phone asleep): such a
	// MAC keeps its port instead of jumping to wherever ARP sees it.
	LastSeen map[model.MACAddress]PortRef
	// Attached holds, per MAC, where the client was last seen for sure. A
	// client stays there until something says for sure that it moved (another
	// access point's list, a switch port of its own): a phone missing from its
	// access point's list for a round is not taken for one on a cable.
	Attached map[model.MACAddress]Attachment
	// Now is the round's time: a DHCP lease is bound until its expires_at (a
	// lease without one, a static lease, is always bound). Zero: expiry is
	// not checked.
	Now time.Time
	// Self holds the addresses of the machine Omini runs on. Every device an
	// integration reaches at a loopback address (a local API, a socket proxy
	// on 127.0.0.1) is that machine: they are one node, which takes the one
	// of these addresses the network sees and so joins that machine's node.
	Self []string
}

func Build(sources []Source) Topology { return BuildWith(sources, Options{}) }

// BuildWith builds the topology with options.
func BuildWith(sources []Source, opts Options) Topology {
	b := &builder{
		before:     opts.Attached,
		attached:   map[model.MACAddress]Attachment{},
		nodes:      map[string]*Node{},
		edges:      map[string]*Edge{},
		byMAC:      map[model.MACAddress]string{},
		byIP:       map[string]string{},
		byName:     map[string]string{},
		uplinks:    map[portKey]string{},
		wanPorts:   map[portKey]string{},
		fdbPorts:   map[model.MACAddress][]portKey{},
		macVLANs:   map[model.MACAddress][]uint16{},
		wanVLANs:   map[uint16]string{},
		portMACs:   map[portKey]int{},
		sources:    map[string][]*model.Device{},
		beside:     map[portKey][]string{},
		phones:     map[portKey]string{},
		hangsBy:    map[string]string{},
		ndp:        map[model.MACAddress]arpSeen{},
		v6:         map[model.MACAddress][]string{},
		byKey:      map[deviceRef]string{},
		reportedBy: map[*model.Device]int64{},
		stopped:    map[*model.Device]bool{},
		now:        opts.Now,
		bound:      map[model.MACAddress]bool{},
	}
	for _, src := range sources {
		for i := range src.Devices {
			b.addManaged(src, &src.Devices[i])
			if src.Online { // a failed scan's last sweep is old news
				b.addSwept(src.Devices[i].SweptSubnets)
			}
		}
	}
	b.self = opts.Self
	b.adoptMACs(sources)
	b.switchOffStopped()
	b.followMovedAddresses(sources)
	b.mergeReports()
	b.center = b.centers()
	managed := b.sortedIDs(KindDevice)
	// The MAC tables first: a VM's card passed through to it is a cable of
	// its own (see passedThrough), not a link to its host.
	b.indexFDB(managed)
	for _, id := range managed {
		b.addNeighborEdges(id)
	}
	b.throughDeclaredSwitches()
	b.lagUplinks()
	b.rememberFDB(opts.LastSeen)
	b.placeUnlinkedDevices(managed)
	b.addWANs(managed)
	b.addVPNLinks(managed)
	b.bridgeMACs(managed)
	b.placeClients(managed)
	b.groupSegments()
	b.sharedPorts()
	b.fillDirectLinkSpeeds()
	b.dropEmptyNetworks()
	t := b.result()
	for _, src := range sources {
		for _, d := range src.Devices {
			t.DhcpChecks = append(t.DhcpChecks, d.DhcpChecks...)
			t.DnsChecks = append(t.DnsChecks, d.DnsChecks...)
			for _, c := range d.DhcpChecks {
				if t.DhcpCheckAddrs == nil {
					t.DhcpCheckAddrs = map[string][]string{}
				}
				addrs := append([]string{model.Deref(d.Host)}, d.IPs...)
				for _, h := range d.Hosts {
					addrs = append(addrs, h.IP)
				}
				t.DhcpCheckAddrs[c.Interface] = append(t.DhcpCheckAddrs[c.Interface], addrs...)
			}
		}
	}
	markLinks(&t)
	return t
}

// dropEmptyNetworks removes devices that only stand for a scanned network (no
// address, MAC, port or neighbor of their own: they exist to hold the hosts
// found there) when every one of those hosts was placed somewhere else — e.g.
// a routed subnet whose only host is the modem, already under its WAN. An
// empty placeholder floating on the map says nothing.
func (b *builder) dropEmptyNetworks() {
	linked := map[string]bool{}
	for _, e := range b.edges {
		linked[e.Source], linked[e.Target] = true, true
	}
	for id, n := range b.nodes {
		d := n.Device
		if n.Kind != KindDevice || linked[id] || d == nil || len(b.sources[id]) > 1 ||
			d.Host != nil || len(d.IPs) > 0 || len(deviceMACs(d)) > 0 || len(d.Interfaces) > 0 || len(d.Neighbors) > 0 {
			continue
		}
		delete(b.nodes, id)
	}
}

// switchOffStopped takes offline every node an answering integration
// reports stopped (a VM or container its hypervisor knows is switched off),
// whatever other sources merged into it say: the hypervisor knows its guest
// is off, while a router's ARP, a lease or an old report only remember it.
// A stopped report from an integration that failed is old news and changes
// nothing (the guest may have been started since).
func (b *builder) switchOffStopped() {
	for id, n := range b.nodes {
		if slices.ContainsFunc(b.sources[id], func(d *model.Device) bool { return b.stopped[d] }) {
			n.Online, n.Stopped = false, true
		}
	}
}

func (b *builder) addManaged(src Source, d *model.Device) {
	b.reportedBy[d] = src.IntegrationID
	if src.Online && model.Deref(d.Stopped) {
		b.stopped[d] = true
	}
	macs := deviceMACs(d)
	// The same physical device may be reported by two integrations (e.g. SNMP
	// and a vendor plugin): merge by any shared MAC, keeping the richer data.
	for _, m := range macs {
		if id, ok := b.byMAC[m]; ok && b.nodes[id].Kind == KindDevice {
			n := b.nodes[id]
			n.Online = n.Online || src.Online
			if richness(d) > richness(n.Device) {
				// The node is the richer report's: its integration reads it and
				// applies its changes (a vendor plugin over the network scan's SNMP).
				n.Device, n.IntegrationID = d, src.IntegrationID
				if r := model.Deref(d.Role); r != "" {
					n.Role = string(r)
				}
			}
			b.sources[id] = append(b.sources[id], d)
			n.Reports = append(n.Reports, Report{IntegrationID: src.IntegrationID, Device: d})
			b.index(id, d, macs)
			return
		}
	}
	// Every device reached on a loopback address is the machine Omini runs
	// on: Pi-hole and Docker both read through 127.0.0.1 are one machine.
	if id := b.local; id != "" && onLoopback(d) && b.nodes[id] != nil {
		n := b.nodes[id]
		n.Online = n.Online || src.Online
		b.sources[id] = append(b.sources[id], d)
		n.Reports = append(n.Reports, Report{IntegrationID: src.IntegrationID, Device: d})
		b.index(id, d, macs)
		return
	}
	// Without MACs, a device with the address of one already on the map is
	// that device (e.g. a scan that could not read MACs).
	if len(macs) == 0 && d.Host != nil {
		if id, ok := b.byIP[ipKey(*d.Host)]; ok && b.nodes[id].Kind == KindDevice {
			n := b.nodes[id]
			n.Online = n.Online || src.Online
			b.sources[id] = append(b.sources[id], d)
			n.Reports = append(n.Reports, Report{IntegrationID: src.IntegrationID, Device: d})
			b.index(id, d, macs)
			return
		}
	}

	id := managedID(src, d, macs)
	n := &Node{
		ID:            id,
		Kind:          KindDevice,
		Label:         d.Name,
		Role:          string(model.Deref(d.Role)),
		Online:        src.Online,
		IntegrationID: src.IntegrationID,
		Vendor:        model.Deref(d.Vendor),
		Model:         model.Deref(d.Model),
		Device:        d,
		Reports:       []Report{{IntegrationID: src.IntegrationID, Device: d}},
	}
	if n.Role == "" {
		n.Role = string(model.DeviceRoleUnknown)
	}
	switch {
	case d.Host != nil && *d.Host != "":
		n.IP = *d.Host
	case len(d.IPs) > 0:
		n.IP = d.IPs[0]
	}
	if len(macs) > 0 {
		n.MAC = string(macs[0])
	}
	b.nodes[id] = n
	b.sources[id] = []*model.Device{d}
	b.index(id, d, macs)
	if onLoopback(d) {
		b.local = id
	}
}

// onLoopback: the integration reached the device at a loopback address, so
// it runs on the machine Omini runs on.
func onLoopback(d *model.Device) bool {
	a, err := netip.ParseAddr(model.Deref(d.Host))
	return err == nil && a.IsLoopback()
}

// adoptMACs gives a device reported without any MAC (e.g. a Proxmox host: its
// API exposes none) the MAC its address has in the ARP tables, DHCP leases or
// scans of the network. Without it, the device would float apart from the
// client already seen with that MAC on a switch port: one machine, two nodes.
func (b *builder) adoptMACs(sources []Source) {
	byIP := map[string]model.MACAddress{}
	add := func(ip string, m model.MACAddress) {
		if m = model.NormMAC(string(m)); mergeable(ip) && m != "" && !m.IsGroup() {
			if _, ok := byIP[ipKey(ip)]; !ok {
				byIP[ipKey(ip)] = m
			}
		}
	}
	for _, src := range sources {
		for i := range src.Devices {
			d := &src.Devices[i]
			for _, l := range d.DhcpLeases {
				add(l.IP, l.MAC)
			}
			for _, h := range d.Hosts {
				if h.MAC != nil {
					add(h.IP, *h.MAC)
				}
			}
		}
	}
	// ARP (and NDP) last: a machine with two interfaces may answer for either
	// address from either one (see ownIP).
	for _, src := range sources {
		for i := range src.Devices {
			for _, a := range append(slices.Clone(src.Devices[i].Arp), src.Devices[i].Ndp...) {
				if !a.Unresolved() {
					add(a.IP, a.MAC)
				}
			}
		}
	}
	for _, id := range b.sortedIDs(KindDevice) {
		n := b.nodes[id]
		if n == nil {
			continue // merged into another one
		}
		if n.IP == "" || len(deviceMACs(n.Device)) > 0 {
			continue
		}
		b.reachedLocally(n, byIP)
		m, ok := byIP[ipKey(n.IP)]
		if !ok {
			continue
		}
		if other, taken := b.byMAC[m]; taken {
			// Its address is another device's: the same machine, reported
			// without a MAC by one integration (Docker's host) and with it by
			// another (the hypervisor's VM).
			if o := b.nodes[other]; o != nil && o.Kind == KindDevice && other != id {
				b.mergeInto(id, other)
			}
			continue
		}
		d := *n.Device // a copy: the collected data stays as it came
		d.MACs = []model.MACAddress{m}
		n.Device, n.MAC = &d, string(m)
		b.byMAC[m] = id
	}
}

// reachedLocally gives the node of the devices reported at a loopback address
// the address of the machine Omini runs on that the network sees (a lease, a
// scan, ARP): the integrations reached that machine, so the node merges with
// it by its MAC. Without an address seen (Omini in a container with a network
// of its own) it keeps its loopback address.
func (b *builder) reachedLocally(n *Node, seen map[string]model.MACAddress) {
	if a, err := netip.ParseAddr(n.IP); err != nil || !a.IsLoopback() {
		return
	}
	for _, ip := range b.self {
		if _, ok := seen[ipKey(ip)]; !ok {
			continue
		}
		d := *n.Device // a copy: the collected data stays as it came
		d.Host = &ip
		n.Device, n.IP = &d, ip
		return
	}
}

func (b *builder) index(id string, d *model.Device, macs []model.MACAddress) {
	b.byKey[deviceRef{b.reportedBy[d], d.Key}] = id
	for _, m := range macs {
		if _, ok := b.byMAC[m]; !ok {
			b.byMAC[m] = id
		}
	}
	for _, ip := range append(slices.Clone(d.IPs), model.Deref(d.Host)) {
		if mergeable(ip) {
			if _, ok := b.byIP[ipKey(ip)]; !ok {
				b.byIP[ipKey(ip)] = id
			}
		}
	}
	// A device only found by its key (a container network, a container
	// without an address) lends its name to nothing: "bridge" or "pihole"
	// may be another device's name.
	if name := strings.ToLower(d.Name); name != "" && !inside(d) {
		if _, ok := b.byName[name]; !ok {
			b.byName[name] = id
		}
	}
}

// inside: the device lives inside a host and has no address of its own on
// the network (a virtual network, a container without one): its integration
// links to it by its key.
func inside(d *model.Device) bool {
	if d == nil || (d.VirtualNetwork == nil && d.Container == nil) {
		return false
	}
	return len(deviceMACs(d)) == 0 && len(d.IPs) == 0 && model.Deref(d.Host) == ""
}

// managedID is stable across collections: a MAC when available.
func managedID(src Source, d *model.Device, macs []model.MACAddress) string {
	if m := model.NormMAC(d.Key); m != "" {
		return "dev:" + string(m)
	}
	if len(macs) > 0 {
		return "dev:" + string(slices.Min(macs))
	}
	return fmt.Sprintf("dev:%d:%s", src.IntegrationID, d.Key)
}

func deviceMACs(d *model.Device) []model.MACAddress {
	seen := map[model.MACAddress]bool{}
	var out []model.MACAddress
	add := func(m model.MACAddress) {
		if m != "" && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	add(model.NormMAC(d.Key))
	for _, m := range d.MACs {
		add(m)
	}
	for _, i := range d.Interfaces {
		if i.MAC != nil {
			add(*i.MAC)
		}
	}
	return out
}

func richness(d *model.Device) int {
	if d == nil {
		return -1
	}
	return len(d.Interfaces) + len(d.Neighbors) + len(d.Fdb) + len(d.Arp) + len(d.Ndp)
}

// lookup finds the node at the other end of a neighbor that integration
// reported: by the key of one of its own devices first, then by MAC, address
// and name. One whose key names none of them (a network filtered out) is
// found by MAC or address only: its name ("bridge") is no one else's.
func (b *builder) lookup(integration int64, nb *model.Neighbor) string {
	keyed := model.Deref(nb.RemoteKey) != ""
	if keyed {
		if id, ok := b.byKey[deviceRef{integration, *nb.RemoteKey}]; ok {
			return id
		}
	}
	if nb.RemoteMAC != nil {
		if id, ok := b.byMAC[*nb.RemoteMAC]; ok {
			return id
		}
	}
	if nb.RemoteIP != nil {
		if id, ok := b.byIP[ipKey(*nb.RemoteIP)]; ok {
			return id
		}
	}
	if nb.RemoteName != nil && !keyed {
		name := strings.ToLower(*nb.RemoteName)
		if id, ok := b.byName[name]; ok {
			return id
		}
		if short, _, found := strings.Cut(name, "."); found { // FQDN vs short name
			if id, ok := b.byName[short]; ok {
				return id
			}
		}
	}
	return ""
}

func (b *builder) addNeighborEdges(id string) {
	for _, d := range b.sources[id] {
		b.addNeighborEdgesOf(id, d)
	}
}

func (b *builder) addNeighborEdgesOf(id string, d *model.Device) {
	direct := lldpPorts(d.Neighbors)
	for i := range d.Neighbors {
		nb := &d.Neighbors[i]
		target := b.lookup(b.reportedBy[d], nb)
		if target == "" && model.Deref(nb.RemoteKey) == "" {
			// A link to one of the integration's own devices that is not
			// there (filtered out, gone) links nothing: no "bridge" node.
			target = b.addUnmanaged(nb)
		}
		if target == "" || target == id {
			continue
		}
		// Further away than this port: the device stays on the map (another
		// device may link it), only this link is not drawn.
		if direct[nb.LocalPort] && flooded(nb) {
			continue
		}
		if n := b.nodes[target]; n.Kind != KindDevice {
			if phone := isPhone(nb, n); phone || isStation(nb) {
				// An end device that announces itself (a desk phone, a server
				// running lldpd): a client, not infrastructure. A phone has a PC
				// port: what else is learned on its switch port is behind it.
				n.Kind, n.Role = KindClient, "client"
				if n.Vendor == "" && n.MAC != "" {
					n.Vendor = oui.Lookup(n.MAC)
				}
				b.addEdge(id, nb.LocalPort, target, "", EdgeLLDP, portSpeed(d, nb.LocalPort))
				if phone {
					n.Type = "ip_phone"
					b.phones[portKey{id, nb.LocalPort}] = target
				}
				continue
			}
		}
		if model.Deref(nb.Protocol) == model.NeighborProtocolOther {
			// A VM with a card passed through to it hangs where that card is
			// cabled (a firewall's LAN on a switch port): the tree goes through
			// that cable, not through its host, which it names instead.
			if cables := b.passedThrough(id, d, target); len(cables) > 0 {
				for _, c := range cables {
					b.addEdge(c.port.node, c.port.port, id, c.iface, EdgeInferred, portSpeed(b.nodes[c.port.node].Device, c.port.port))
					b.uplinks[c.port] = id
				}
				b.nodes[id].RunsOn = target
				continue
			}
			// A router or firewall running as a virtual machine is the center of
			// the network, not a branch of its host: no link, its host is named
			// instead. Whichever source declared it (the firewall's own
			// integration, or the hypervisor's, which sees it as one more VM).
			if b.center[id] {
				b.nodes[id].RunsOn = target
				continue
			}
		}
		remotePort := model.Deref(nb.RemotePort)
		// A declared link naming one interface's address is on that interface
		// (LLDP, CDP and MNDP name their port, or nothing is known of it).
		if remotePort == "" && nb.RemoteIP != nil && model.Deref(nb.Protocol) == model.NeighborProtocolOther {
			remotePort = b.interfaceWithIP(target, *nb.RemoteIP)
		}
		b.addEdge(id, nb.LocalPort, target, remotePort, EdgeLLDP, portSpeed(d, nb.LocalPort))
		if model.Deref(nb.Protocol) == model.NeighborProtocolOther {
			b.hangsBy[edgeKey(id, target)] = id
		}
		b.uplinks[portKey{id, nb.LocalPort}] = target
		if remotePort != "" {
			b.uplinks[portKey{target, remotePort}] = id
		}
	}
}

// interfaceWithIP is the interface of a device that holds ip, when ip is not
// its main address: a neighbor that names a router's end of a tunnel
// (wg-vps1's 10.99.0.2) is on that interface; one that names the device by
// its main address says nothing about the port. "" when none or several.
func (b *builder) interfaceWithIP(id, ip string) string {
	want, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	found := ""
	for _, d := range b.sources[id] {
		if mainAddr(d) == want {
			return ""
		}
		for _, i := range d.Interfaces {
			for _, s := range i.IPs {
				a, err := netip.ParseAddr(s)
				if p, perr := netip.ParsePrefix(s); perr == nil {
					a, err = p.Addr(), nil
				}
				if err != nil || a != want {
					continue
				}
				if found != "" && found != i.Name {
					return ""
				}
				found = i.Name
			}
		}
	}
	return found
}

// mainAddr is the address a device is known by: its host when that is an
// address, else (a DNS name, or none) the first of its addresses.
func mainAddr(d *model.Device) netip.Addr {
	if a, err := netip.ParseAddr(model.Deref(d.Host)); err == nil {
		return a
	}
	if len(d.IPs) > 0 {
		if a, err := netip.ParseAddr(d.IPs[0]); err == nil {
			return a
		}
	}
	return netip.Addr{}
}

// lldpPorts are the ports with an LLDP neighbor. LLDP is never forwarded by a
// bridge, so that neighbor is the one at the other end of the cable.
func lldpPorts(nbs []model.Neighbor) map[string]bool {
	out := map[string]bool{}
	for i := range nbs {
		if model.Deref(nbs[i].Protocol) == model.NeighborProtocolLldp {
			out[nbs[i].LocalPort] = true
		}
	}
	return out
}

// flooded: the neighbor was found by a protocol that bridges forward (CDP,
// MNDP), so on a port that also has an LLDP neighbor it is further away.
func flooded(nb *model.Neighbor) bool {
	switch model.Deref(nb.Protocol) {
	case model.NeighborProtocolCdp, model.NeighborProtocolMndp:
		return true
	}
	return false
}

// isPhone: the neighbor announces itself as a telephone (LLDP capabilities)
// and as nothing that carries other devices' traffic but its own PC port.
// Without capabilities (some controllers do not pass them on), what it says
// it is: the classifier's IP phones (by model, name or maker).
func isPhone(nb *model.Neighbor, n *Node) bool {
	if len(nb.Capabilities) == 0 {
		vendor := ""
		if n.MAC != "" {
			vendor = oui.Lookup(n.MAC)
		}
		return classify.Classify(classify.Input{
			Kind: string(KindUnmanaged), Vendor: vendor, Model: n.Model, Hostname: n.Label,
		}).Type == classify.IPPhone
	}
	phone := false
	for _, c := range nb.Capabilities {
		switch c {
		case model.NeighborCapabilityTelephone:
			phone = true
		case model.NeighborCapabilityRouter, model.NeighborCapabilityAp, model.NeighborCapabilityDocsis:
			return false
		}
	}
	return phone
}

// isStation: the neighbor says it is only an end station (LLDP capabilities
// without bridge, router, access point or repeater: a server running lldpd).
func isStation(nb *model.Neighbor) bool {
	if len(nb.Capabilities) == 0 {
		return false
	}
	for _, c := range nb.Capabilities {
		switch c {
		case model.NeighborCapabilityStation, model.NeighborCapabilityOther:
		default:
			return false
		}
	}
	return true
}

func (b *builder) addUnmanaged(nb *model.Neighbor) string {
	var id, label string
	switch {
	case nb.RemoteMAC != nil:
		id = "ext:" + string(*nb.RemoteMAC)
	case nb.RemoteIP != nil:
		id = "ext:" + *nb.RemoteIP
	case nb.RemoteName != nil:
		id = "ext:" + strings.ToLower(*nb.RemoteName)
	default:
		return ""
	}
	switch {
	case nb.RemoteName != nil:
		label = *nb.RemoteName
	case nb.RemoteIP != nil:
		label = *nb.RemoteIP
	default:
		label = string(*nb.RemoteMAC)
	}
	if _, ok := b.nodes[id]; !ok {
		n := &Node{
			ID: id, Kind: KindUnmanaged, Label: label, Role: string(model.DeviceRoleUnknown), Online: true,
			Model: model.Deref(nb.RemotePlatform), IP: model.Deref(nb.RemoteIP),
		}
		if nb.RemoteMAC != nil {
			n.MAC = string(*nb.RemoteMAC)
			b.byMAC[*nb.RemoteMAC] = id
		}
		if nb.RemoteIP != nil && mergeable(*nb.RemoteIP) {
			b.byIP[ipKey(*nb.RemoteIP)] = id
		}
		if nb.RemoteName != nil {
			b.byName[strings.ToLower(*nb.RemoteName)] = id
		}
		b.nodes[id] = n
	}
	return id
}

func (b *builder) addEdge(a, aPort, c, cPort string, kind EdgeKind, speed uint64) {
	x, y, xPort, yPort := a, c, aPort, cPort
	if y < x {
		x, y, xPort, yPort = y, x, yPort, xPort
	}
	key := x + "|" + y
	e, ok := b.edges[key]
	if !ok {
		b.edges[key] = &Edge{ID: "e:" + key, Source: x, Target: y, SourcePort: xPort, TargetPort: yPort, Kind: kind, SpeedMbps: speed}
		return
	}
	// The same link reported from the other side: fill in what is missing.
	if e.SourcePort == "" {
		e.SourcePort = xPort
	}
	if e.TargetPort == "" {
		e.TargetPort = yPort
	}
	if e.SpeedMbps == 0 {
		e.SpeedMbps = speed
	}
	if kind == EdgeLLDP {
		e.Kind = EdgeLLDP
	}
}

func portSpeed(d *model.Device, port string) uint64 {
	if d == nil {
		return 0
	}
	for _, i := range d.Interfaces {
		if i.Name == port {
			return model.Deref(i.SpeedMbps)
		}
	}
	return 0
}

func (b *builder) indexFDB(managed []string) {
	for _, id := range managed {
		seen := map[portKey]map[model.MACAddress]bool{}
		var fdb []model.FdbEntry
		for _, d := range b.sources[id] {
			fdb = append(fdb, d.Fdb...)
		}
		for _, e := range fdb {
			if e.MAC.IsGroup() {
				continue
			}
			if v := model.Deref(e.Vlan); v > 1 && !slices.Contains(b.macVLANs[e.MAC], v) {
				b.macVLANs[e.MAC] = append(b.macVLANs[e.MAC], v)
			}
			k := portKey{id, e.Port}
			if seen[k] == nil {
				seen[k] = map[model.MACAddress]bool{}
			}
			if seen[k][e.MAC] {
				continue // same MAC in several VLANs
			}
			seen[k][e.MAC] = true
			b.fdbPorts[e.MAC] = append(b.fdbPorts[e.MAC], k)
			b.portMACs[k]++
		}
	}
}

// rememberFDB keeps, for MACs that no MAC table lists right now, the port
// where they were last learned (if that device is still on the map). It only
// places a device seen by other means (ARP, Wi-Fi...): it never makes one
// that left look present.
func (b *builder) rememberFDB(last map[model.MACAddress]PortRef) {
	b.lastPort = map[model.MACAddress]portKey{}
	for m, ref := range last {
		if len(b.fdbPorts[m]) > 0 || ref.Port == "" {
			continue
		}
		if n := b.nodes[ref.Node]; n != nil && n.Kind == KindDevice {
			b.lastPort[m] = portKey{ref.Node, ref.Port}
		}
	}
}

// fdbOrLast: the ports where a MAC is learned now, else where it last was.
// claimWANVLAN gives a VLAN to the uplink it carries. Two routers on the
// same one (a firewall pair in HA): the uplink that is up (the master's).
func (b *builder) claimWANVLAN(v uint16, wanID string) {
	other, taken := b.wanVLANs[v]
	if !taken || (!b.nodes[other].Online && b.nodes[wanID].Online) {
		b.wanVLANs[v] = wanID
	}
}

// cabled: the MAC is plugged into this switch port for sure — learned there
// now, alone on an access port (or behind the desk phone on it): not seen
// through other gear, nor only remembered.
func (b *builder) cabled(m model.MACAddress, port portKey, uplink bool) bool {
	if uplink || !slices.Contains(b.fdbPorts[m], port) {
		return false
	}
	_, phone := b.phones[port]
	return b.portMACs[port] == 1 || phone
}

// attachedBefore: where the client was last seen for sure, while that access
// point, switch or phone is on the map.
func (b *builder) attachedBefore(m model.MACAddress) (Attachment, bool) {
	a, ok := b.before[m]
	if !ok || b.nodes[a.Node] == nil {
		return Attachment{}, false
	}
	return a, true
}

// wanOf: the WAN node whose VLAN a MAC was learned in ("" for none).
func (b *builder) wanOf(m model.MACAddress) string {
	for _, v := range b.macVLANs[m] {
		if wan := b.wanVLANs[v]; wan != "" {
			return wan
		}
	}
	return ""
}

func (b *builder) fdbOrLast(m model.MACAddress) []portKey {
	if ports := b.fdbPorts[m]; len(ports) > 0 {
		return ports
	}
	if k, ok := b.lastPort[m]; ok {
		return []portKey{k}
	}
	return nil
}

// bestPort picks the edge-most port among candidates: non-uplink first, then
// the one with the fewest learned MACs (closest to the device).
func (b *builder) bestPort(cands []portKey, exclude string) (portKey, bool, bool) {
	var best portKey
	found, bestUplink := false, false
	for _, c := range cands {
		if c.node == exclude {
			continue
		}
		_, up := b.uplinks[c]
		switch {
		case !found:
		case bestUplink && !up:
		case bestUplink == up && b.portMACs[c] < b.portMACs[best]:
		case bestUplink == up && b.portMACs[c] == b.portMACs[best] && (c.node+c.port) < (best.node+best.port):
		default:
			continue
		}
		best, found, bestUplink = c, true, up
	}
	return best, found, bestUplink
}

// placeUnlinkedDevices attaches managed devices without any LLDP link using
// the MAC tables of the other devices (or, failing that, their ARP tables).
func (b *builder) placeUnlinkedDevices(managed []string) {
	linked := map[string]bool{}
	for key, e := range b.edges {
		if child, ok := b.hangsBy[key]; ok {
			linked[child] = true
			continue
		}
		linked[e.Source], linked[e.Target] = true, true
	}
	for _, id := range managed {
		if linked[id] {
			continue
		}
		var cands []portKey
		// Where its MAC is learned now, else where it last was: switches age
		// quiet MACs out, and a host would float apart until it talks again.
		for _, m := range deviceMACs(b.nodes[id].Device) {
			cands = append(cands, b.fdbOrLast(m)...)
		}
		if port, ok, _ := b.bestPort(cands, id); ok {
			// Our own end of the link: the interface where we see the peer in ARP.
			localPort := arpInterface(b.nodes[id].Device, deviceMACs(b.nodes[port.node].Device))
			b.addEdge(port.node, port.port, id, localPort, EdgeInferred, portSpeed(b.nodes[port.node].Device, port.port))
			b.uplinks[port] = id
			linked[id], linked[port.node] = true, true
			continue
		}
		if peer, iface := b.arpPeer(id, managed); peer != "" {
			// Our end: the port of our MAC table where the peer is learned.
			// It is our uplink, so what is seen only there is behind the peer.
			local := b.portOf(id, deviceMACs(b.nodes[peer].Device))
			if local != "" {
				b.uplinks[portKey{id, local}] = peer
			}
			b.addEdge(peer, iface, id, local, EdgeInferred, portSpeed(b.nodes[id].Device, local))
			linked[id], linked[peer] = true, true
			continue
		}
		// Last: the router whose network its address is in (an interface of
		// that router has the subnet), rather than floating apart.
		if router, iface := b.subnetRouter(id, managed); router != "" {
			b.addEdge(router, iface, id, "", EdgeInferred, 0)
			linked[id], linked[router] = true, true
		}
	}
}

// subnetRouter finds a router or firewall with an interface (not a WAN) in the
// same IPv4 network as the device's address: the smallest such network wins.
func (b *builder) subnetRouter(id string, managed []string) (string, string) {
	ip, err := netip.ParseAddr(b.nodes[id].IP)
	if err != nil || !ip.Is4() {
		return "", ""
	}
	best, bestIface, bestBits := "", "", -1
	for _, rid := range managed {
		r := b.nodes[rid]
		if rid == id || (r.Role != string(model.DeviceRoleRouter) && r.Role != string(model.DeviceRoleFirewall)) {
			continue
		}
		for _, i := range r.Device.Interfaces {
			if model.Deref(i.Wan) {
				continue
			}
			for _, a := range i.IPs {
				p, err := netip.ParsePrefix(a)
				if err != nil || !p.Addr().Is4() || p.Bits() < 8 || p.Bits() > 30 || !p.Contains(ip) || p.Bits() <= bestBits {
					continue
				}
				best, bestIface, bestBits = rid, i.Name, p.Bits()
			}
		}
	}
	return best, bestIface
}

// portOf is the port of a device's own MAC table where any of macs is learned
// — now, or last time when the table forgot them for a while (else the uplink
// would come and go, and what is behind it would look like a segment).
func (b *builder) portOf(id string, macs []model.MACAddress) string {
	for _, m := range macs {
		for _, k := range b.fdbPorts[m] {
			if k.node == id {
				return k.port
			}
		}
	}
	for _, m := range macs {
		if k, ok := b.lastPort[m]; ok && k.node == id {
			return k.port
		}
	}
	return ""
}

func arpInterface(d *model.Device, macs []model.MACAddress) string {
	for _, a := range d.Arp {
		if !a.Unresolved() && slices.Contains(macs, a.MAC) {
			return model.Deref(a.Interface)
		}
	}
	return ""
}

func (b *builder) arpPeer(id string, managed []string) (string, string) {
	macs := map[model.MACAddress]bool{}
	for _, m := range deviceMACs(b.nodes[id].Device) {
		macs[m] = true
	}
	for _, other := range managed {
		if other == id {
			continue
		}
		for _, a := range b.nodes[other].Device.Arp {
			if macs[a.MAC] && !a.Unresolved() {
				return other, model.Deref(a.Interface)
			}
		}
	}
	return "", ""
}

type wifiSeen struct {
	node string
	c    model.WirelessClient
}

type arpSeen struct {
	node  string
	iface string
	ip    string
	// weak: every entry for this MAC is stale (not confirmed lately); it is
	// not proof the host is still there.
	weak bool
}

// neighborState sorts a neighbor entry: gone (failed, incomplete: the host
// did not answer) is skipped, weak (stale) needs a second source, anything
// else (reachable, delay, probe, permanent, or a state not reported) counts.
func neighborState(a model.ArpEntry) (gone, weak bool) {
	return a.Unresolved(), model.Deref(a.State) == model.ArpEntryStateStale
}

// addNeighbor records a neighbor entry for its MAC: the first one wins, but a
// confirmed entry replaces a weak one.
func addNeighbor(seen map[model.MACAddress]arpSeen, m model.MACAddress, a arpSeen) {
	if prev, ok := seen[m]; !ok || (prev.weak && !a.weak) {
		seen[m] = a
	}
}

// hostSeen is a host reported by an integration (network scan, controller).
type hostSeen struct {
	node string
	h    model.Host
}

func mergeHost(a, b model.Host) model.Host {
	a.Hostnames = appendUniqueStr(a.Hostnames, b.Hostnames...)
	a.Services = appendUniqueStr(a.Services, b.Services...)
	a.Sources = appendUniqueStr(a.Sources, b.Sources...)
	for _, p := range b.OpenPorts {
		if !slices.Contains(a.OpenPorts, p) {
			a.OpenPorts = append(a.OpenPorts, p)
		}
	}
	if a.MAC == nil {
		a.MAC = b.MAC
	}
	if a.Vendor == nil {
		a.Vendor = b.Vendor
	}
	if a.Manufacturer == nil {
		a.Manufacturer = b.Manufacturer
	}
	if a.Model == nil {
		a.Model = b.Model
	}
	if a.OS == nil {
		a.OS = b.OS
	}
	return a
}

func (b *builder) placeClients(managed []string) {
	wifi := map[model.MACAddress]wifiSeen{}
	arp := map[model.MACAddress]arpSeen{}
	hostnames := map[model.MACAddress]string{}
	leaseIPs := map[model.MACAddress]string{}
	hostsByMAC := map[model.MACAddress]hostSeen{}
	hostsByIP := map[string]hostSeen{} // hosts without a known MAC (e.g. other subnets)
	for _, id := range managed {
		for _, d := range b.sources[id] {
			b.collectClientsOf(id, d, wifi, arp, hostnames, leaseIPs, hostsByMAC, hostsByIP)
		}
	}
	b.names = b.clientNames(managed)
	maps.Copy(hostnames, b.names.lease)
	b.placeCollected(wifi, arp, hostnames, leaseIPs, hostsByMAC, hostsByIP)
}

// clientNames is what the network's servers call its clients: DHCP lease
// hostnames and reservation names by MAC, DNS records by address.
type clientNames struct {
	lease, reserved map[model.MACAddress]string
	dns             map[string]string
}

// clientNames reads the names of every managed device's DHCP and DNS. When
// several servers name the same client, a router's name wins, then the
// lowest integration id's, so the label does not change between rounds.
func (b *builder) clientNames(managed []string) clientNames {
	type server struct {
		router      bool
		integration int64
		d           *model.Device
	}
	var list []server
	for _, id := range managed {
		n := b.nodes[id]
		if n == nil {
			continue
		}
		for _, r := range n.Reports {
			role := string(model.Deref(r.Device.Role))
			router := role == "router" || role == "firewall" || n.Role == "router" || n.Role == "firewall"
			list = append(list, server{router: router, integration: r.IntegrationID, d: r.Device})
		}
	}
	slices.SortStableFunc(list, func(a, b server) int {
		if a.router != b.router {
			if a.router {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.integration, b.integration)
	})
	out := clientNames{lease: map[model.MACAddress]string{}, reserved: map[model.MACAddress]string{}, dns: map[string]string{}}
	first := func(m map[model.MACAddress]string, k model.MACAddress, v string) {
		if _, ok := m[k]; !ok && v != "" {
			m[k] = v
		}
	}
	for _, s := range list {
		for _, l := range s.d.DhcpLeases {
			if !IsIPv6(l.IP) {
				first(out.lease, l.MAC, model.Deref(l.Hostname))
			}
		}
		for _, r := range s.d.DhcpReservations {
			first(out.reserved, r.MAC, model.Deref(r.Name))
		}
		for _, r := range s.d.DnsRecords {
			if _, ok := out.dns[r.IP]; !ok && r.Name != "" {
				out.dns[r.IP] = r.Name
			}
		}
	}
	// A DHCPv6 lease names a client only when no IPv4 lease does.
	for _, s := range list {
		for _, l := range s.d.DhcpLeases {
			if IsIPv6(l.IP) {
				first(out.lease, l.MAC, model.Deref(l.Hostname))
			}
		}
	}
	return out
}

// clientLabel names a client: a DNS record of its address, else its DHCP
// reservation's name, else its host name (a lease's first), else its address
// or MAC. The user's alias, applied later, wins over all.
func (b *builder) clientLabel(n *Node) string {
	return firstNonEmpty(b.dnsName(n), shortName(b.names.reserved[model.MACAddress(n.MAC)]),
		shortName(n.Hostname), n.IP, n.MAC)
}

// dnsName is the local DNS name of a client's address, unless that name is
// another device's: a record left behind when DHCP gave the address to
// someone else (the hypervisor's old address, now a desktop's).
func (b *builder) dnsName(n *Node) string {
	name := shortName(b.names.dns[n.IP])
	if name == "" {
		return ""
	}
	for _, k := range []string{strings.ToLower(b.names.dns[n.IP]), strings.ToLower(name)} {
		if id, ok := b.byName[k]; ok && id != n.ID {
			return ""
		}
	}
	return name
}

func (b *builder) collectClientsOf(id string, d *model.Device,
	wifi map[model.MACAddress]wifiSeen, arp map[model.MACAddress]arpSeen,
	hostnames, leaseIPs map[model.MACAddress]string,
	hostsByMAC map[model.MACAddress]hostSeen, hostsByIP map[string]hostSeen,
) {
	for _, w := range d.WirelessClients {
		prev, ok := wifi[w.MAC]
		if !ok || model.Deref(w.SignalDBM) > model.Deref(prev.c.SignalDBM) {
			wifi[w.MAC] = wifiSeen{node: id, c: w}
		}
	}
	for _, a := range d.Arp {
		if gone, weak := neighborState(a); !gone {
			addNeighbor(arp, a.MAC, arpSeen{node: id, iface: model.Deref(a.Interface), ip: a.IP, weak: weak})
		}
	}
	b.collectNDP(id, d)
	for _, l := range d.DhcpLeases {
		if l.ExpiresAt == nil || b.now.IsZero() || l.ExpiresAt.After(b.now) {
			b.bound[l.MAC] = true
		}
		if !IsIPv6(l.IP) { // a DHCPv6 lease's address goes to IPs6; the hostname is clientNames'
			leaseIPs[l.MAC] = l.IP
		}
	}
	for _, h := range d.Hosts {
		if h.MAC != nil && !h.MAC.IsGroup() {
			prev, ok := hostsByMAC[*h.MAC]
			if ok {
				h = mergeHost(prev.h, h)
			} else {
				prev.node = id
			}
			hostsByMAC[*h.MAC] = hostSeen{node: prev.node, h: h}
			continue
		}
		prev, ok := hostsByIP[h.IP]
		if ok {
			h = mergeHost(prev.h, h)
		} else {
			prev.node = id
		}
		hostsByIP[h.IP] = hostSeen{node: prev.node, h: h}
	}
}

func (b *builder) placeCollected(
	wifi map[model.MACAddress]wifiSeen, arp map[model.MACAddress]arpSeen,
	hostnames, leaseIPs map[model.MACAddress]string,
	hostsByMAC map[model.MACAddress]hostSeen, hostsByIP map[string]hostSeen,
) {
	// Hosts that are infrastructure we already know (e.g. the gateway) enrich that node.
	for m, hs := range hostsByMAC {
		if id, ok := b.byMAC[m]; ok {
			enrich(b.nodes[id], hs.h)
		}
	}
	leased := map[string]model.MACAddress{} // address -> the MAC its lease is for
	for m, ip := range leaseIPs {
		leased[ip] = m
	}
	// A known node without an address takes the one its MAC has (a VM reported
	// without its IPs, seen by the scan or in ARP): one node, all it is known by.
	for m, id := range b.byMAC {
		n := b.nodes[id]
		if n == nil || n.IP != "" {
			continue
		}
		if ip := ownIP(m, leaseIPs, leased, hostsByMAC[m].h.IP, arp[m].ip); ip != "" {
			n.IP = ip
			if _, taken := b.byIP[ip]; !taken {
				b.byIP[ip] = id
			}
		}
	}
	for ip, hs := range hostsByIP {
		if id, ok := b.byIP[ipKey(ip)]; ok {
			enrich(b.nodes[id], hs.h)
		}
	}

	// A client must be present now (Wi-Fi, MAC table, ARP or a scan); a DHCP
	// lease alone only enriches, since leases outlive devices leaving the network.
	// A stale ARP or NDP entry alone does not count either (routers keep them
	// long after the host left); with any source above, or a DHCP lease still
	// bound (not expired at the round's time, or static: no expiry), it does.
	// An access point's or switch's list only counts while it answers: when its
	// collection fails, its last list is old (a MAC that left, a device that
	// changed its card) and would keep ghosts online. ARP still counts, so a
	// client the router sees stays.
	live := func(node string) bool { n := b.nodes[node]; return n != nil && n.Online }
	present := map[model.MACAddress]bool{}
	for m, w := range wifi {
		if live(w.node) {
			present[m] = true
		}
	}
	for m, ports := range b.fdbPorts {
		if slices.ContainsFunc(ports, func(k portKey) bool { return live(k.node) }) {
			present[m] = true
		}
	}
	// The scan's silence outweighs a router's memory: a client whose IPv4
	// address is in a subnet the scan swept whole this round, and that the
	// scan did not see, did not answer ARP. A router's ARP or NDP entry (FreeBSD
	// keeps them long, without a state) or a lease does not bring it back; an
	// access point's list or a live MAC table still does.
	silent := func(m model.MACAddress) bool {
		if _, scanned := hostsByMAC[m]; present[m] || scanned {
			return false
		}
		ip := ownIP(m, leaseIPs, leased, arp[m].ip, leaseIPs[m])
		if _, seen := hostsByIP[ip]; seen || !b.inSwept(ip) {
			return false
		}
		return true
	}
	for m, a := range arp {
		if (!a.weak || b.bound[m]) && !silent(m) {
			present[m] = true
		}
	}
	for m, a := range b.ndp {
		if (!a.weak || b.bound[m]) && !silent(m) {
			present[m] = true
		}
	}
	for m := range hostsByMAC {
		present[m] = true
	}
	macs := make([]model.MACAddress, 0, len(present))
	for m := range present {
		// A VRRP/CARP virtual MAC is the router pair's gateway, not a device.
		if _, known := b.byMAC[m]; !known && !m.IsGroup() && !m.IsVirtualRouter() {
			macs = append(macs, m)
		}
	}
	slices.Sort(macs)

	placed := map[string]bool{} // IPs that already have a node
	for _, m := range macs {
		hs, scanned := hostsByMAC[m]
		n := &Node{
			ID: "mac:" + string(m), Kind: KindClient, Role: "client", Online: true, MAC: string(m),
			RandomMAC: m.IsRandomized(), Hostname: hostnames[m],
		}
		n.IP = ownIP(m, leaseIPs, leased, arp[m].ip, hs.h.IP, leaseIPs[m])
		if scanned {
			enrich(n, hs.h)
		}
		// A scan of a routed network sees hosts by address only (no MAC): what it
		// found is this client's when the address is its own.
		if byIP, ok := hostsByIP[n.IP]; ok && n.IP != "" {
			enrich(n, byIP.h)
			if n.Hostname == "" {
				n.Hostname = bestHostname(byIP.h.Hostnames)
			}
		}
		if n.Vendor == "" {
			n.Vendor = oui.Lookup(string(m))
		}
		n.Label = b.clientLabel(n)

		var kind EdgeKind
		port, onPort, uplink := b.bestPort(b.fdbOrLast(m), "")
		cabled := onPort && b.cabled(m, port, uplink)
		before, known := b.attachedBefore(m)
		if w, ok := wifi[m]; ok {
			n.ParentID, n.Port, kind = w.node, model.Deref(w.c.Interface), EdgeWifi
			n.SSID, n.SignalDBM = model.Deref(w.c.SSID), w.c.SignalDBM
			if w.c.Band != nil {
				n.Band = string(*w.c.Band)
			}
			n.LinkMbps = max(model.Deref(w.c.TxRateMbps), model.Deref(w.c.RxRateMbps))
			if w.c.RxBps != nil || w.c.TxBps != nil {
				n.Flow = &Rate{RxBps: model.Deref(w.c.RxBps), TxBps: model.Deref(w.c.TxBps)}
			}
			b.attached[m] = Attachment{Node: n.ParentID, Port: n.Port, WiFi: true, SSID: n.SSID, Band: n.Band}
		} else if wan := b.wanOf(m); wan != "" {
			// Learned in a router's WAN VLAN: the modem of that uplink.
			n.ParentID, n.Port, kind = wan, "", EdgeInferred
		} else if known && !cabled {
			// Nothing says for sure where it is now (it left its access
			// point's list for a while, a switch sees it behind other gear):
			// it stays where it was last seen for sure.
			n.ParentID, n.Port, kind = before.Node, before.Port, EdgeFDB
			if before.WiFi {
				n.SSID, n.Band, kind = before.SSID, before.Band, EdgeWifi
			} else if b.nodes[before.Node].Kind != KindDevice {
				kind = EdgeInferred // behind a desk phone
			}
		} else if onPort {
			n.ParentID, n.Port, kind = port.node, port.port, EdgeFDB
			if phone, ok := b.phones[port]; ok {
				// Plugged into the desk phone's PC port.
				n.ParentID, n.Port, kind = phone, "", EdgeInferred
			} else if uplink {
				// Only seen towards other infrastructure: the client is behind it —
				// unless that device lists its clients without this one, or is an
				// end device that forwards no one's traffic (a printer read over
				// SNMP): then both hang from an unmanaged switch on that port.
				if behind := b.nodes[b.uplinks[port]]; behind != nil &&
					(behind.Kind == KindUnmanaged || len(behind.Device.Fdb) == 0) {
					lists := b.listsClients(behind.ID)
					if (lists && !b.isClientOf(behind.ID, m)) || b.endDevice(behind) {
						// Only that MAC table vouches for it (no ARP, no scan): a
						// stale entry, or something the AP itself does not see.
						if _, inARP := b.neighborOf(arp, m); lists && !inARP && !scanned {
							continue
						}
						b.beside[port] = append(b.beside[port], n.ID)
					} else {
						n.ParentID, n.Port, kind = behind.ID, "", EdgeInferred
					}
				}
			}
		} else if a, ok := b.neighborOf(arp, m); ok {
			n.ParentID, n.Port, kind = a.node, a.iface, EdgeInferred
			if wan := b.wanPorts[portKey{a.node, a.iface}]; wan != "" {
				n.ParentID, n.Port = wan, "" // e.g. the ISP modem, seen on the WAN port
			} else if behind := b.beyond(a.node, a.iface); behind != "" {
				// That interface is cabled to a switch (or other gear): the
				// client is physically beyond it, on a port nobody reports.
				n.ParentID, n.Port = behind, ""
			}
		} else if scanned {
			n.ParentID, kind = hs.node, EdgeInferred
		}
		if cabled && kind != EdgeWifi && n.ParentID != "" && (n.ParentID == port.node || n.ParentID == b.phones[port]) {
			b.attached[m] = Attachment{Node: n.ParentID, Port: n.Port}
		}
		b.nodes[n.ID] = n
		placed[n.IP] = true
		if n.ParentID != "" {
			b.addEdge(n.ParentID, n.Port, n.ID, "", kind, 0)
		}
	}

	indexed6 := b.assignIPv6()
	// Hosts known only by IP (routed subnets, no ARP).
	ips := make([]string, 0, len(hostsByIP))
	for ip := range hostsByIP {
		ips = append(ips, ip)
	}
	slices.Sort(ips)
	for _, ip := range ips {
		if id, known := b.byIP[ipKey(ip)]; known || placed[ip] {
			if indexed6[ipKey(ip)] { // a node known by this IPv6 address (NDP, its own report)
				enrich(b.nodes[id], hostsByIP[ip].h)
			}
			continue
		}
		hs := hostsByIP[ip]
		n := &Node{ID: "ip:" + ip, Kind: KindClient, Role: "client", Online: true, IP: ip, ParentID: hs.node}
		enrich(n, hs.h)
		n.Label = b.clientLabel(n)
		b.nodes[n.ID] = n
		b.addEdge(hs.node, "", n.ID, "", EdgeInferred, 0)
	}
}

// beyond is the one piece of infrastructure (a managed or unmanaged device
// that may forward traffic) a router's interface is cabled to: a link on that
// port (LLDP, a MAC table, ARP), or the uplink recorded for it. What the
// router sees only in ARP or NDP on that interface is beyond that device.
// "" when there is none, or several (the interface is a bridge or a shared
// segment: the router cannot tell which), or the interface is a bridge.
func (b *builder) beyond(node, iface string) string {
	if iface == "" || b.bridgeIface(node, iface) {
		return ""
	}
	infra := func(id string) bool {
		n := b.nodes[id]
		return n != nil && id != node && (n.Kind == KindDevice || n.Kind == KindUnmanaged) && !b.endDevice(n)
	}
	found := ""
	add := func(id string) bool {
		if !infra(id) {
			return true
		}
		if found != "" && found != id {
			return false
		}
		found = id
		return true
	}
	if id, ok := b.uplinks[portKey{node, iface}]; ok && !add(id) {
		return ""
	}
	for _, e := range b.edges {
		if e.Kind == EdgeVPN {
			continue
		}
		var other string
		switch {
		case e.Source == node && e.SourcePort == iface:
			other = e.Target
		case e.Target == node && e.TargetPort == iface:
			other = e.Source
		default:
			continue
		}
		if !add(other) {
			return ""
		}
	}
	return found
}

// bridgeIface: the device reports that interface as a bridge (several ports
// in one), so it says nothing about which cable a neighbor is on.
func (b *builder) bridgeIface(node, iface string) bool {
	for _, d := range b.sources[node] {
		for _, i := range d.Interfaces {
			if i.Name == iface && (model.Deref(i.Type) == model.InterfaceTypeBridge || len(i.Members) > 0 && model.Deref(i.Type) != model.InterfaceTypeLag) {
				return true
			}
		}
	}
	return false
}

// addSwept records the subnets a scan swept whole (CIDRs; invalid ones and
// IPv6 ones are ignored: the sweep is ARP's).
func (b *builder) addSwept(cidrs []string) {
	for _, c := range cidrs {
		if p, err := netip.ParsePrefix(c); err == nil && p.Addr().Is4() {
			b.swept = append(b.swept, p.Masked())
		}
	}
}

// inSwept reports whether an IPv4 address is in a subnet swept this round.
func (b *builder) inSwept(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is4() {
		return false
	}
	return slices.ContainsFunc(b.swept, func(p netip.Prefix) bool { return p.Contains(a) })
}

// enrich copies what a scan learned about a host into its node.
func enrich(n *Node, h model.Host) {
	if n.Hostname == "" {
		n.Hostname = bestHostname(h.Hostnames)
	}
	if n.Vendor == "" {
		n.Vendor = firstNonEmpty(model.Deref(h.Manufacturer), model.Deref(h.Vendor))
	}
	if n.Model == "" {
		n.Model = model.Deref(h.Model)
	}
	if n.ReportedOS == "" {
		n.ReportedOS = model.Deref(h.OS)
		n.OS = n.ReportedOS
	}
	for _, p := range h.OpenPorts {
		if !slices.Contains(n.OpenPorts, int(p)) {
			n.OpenPorts = append(n.OpenPorts, int(p))
		}
	}
	slices.Sort(n.OpenPorts)
	n.Services = appendUniqueStr(n.Services, h.Services...)
	n.Titles = appendUniqueStr(n.Titles, h.Titles...)
	for _, w := range h.Web {
		if !slices.ContainsFunc(n.Web, func(x WebApp) bool { return x.Port == int(w.Port) }) {
			n.Web = append(n.Web, WebApp{Port: int(w.Port), URL: w.URL, Title: model.Deref(w.Title), Cert: w.Cert})
		}
	}
	slices.SortFunc(n.Web, func(a, b WebApp) int { return a.Port - b.Port })
	n.Banners = appendUniqueStr(n.Banners, h.Banners...)
	if n.TTL == 0 && h.TTL != nil {
		n.TTL = int(*h.TTL)
	}
	if n.DHCP == nil && h.Dhcp != nil {
		n.DHCP = h.Dhcp
	}
	if n.Onvif == nil && h.Onvif != nil {
		n.Onvif = h.Onvif
	}
}

// Evidence fills what the classifier reads from a node's certificates and
// ONVIF answer, leaving out the certificates of the given ports (the web
// apps the node runs, which say nothing about the node itself).
func (n *Node) Evidence(in *classify.Input, skipPorts map[int]bool) {
	for _, w := range n.Web {
		if w.Cert == nil || skipPorts[w.Port] {
			continue
		}
		in.CertNames = appendUniqueStr(in.CertNames, model.Deref(w.Cert.SubjectCn))
		in.CertNames = appendUniqueStr(in.CertNames, w.Cert.DnsNames...)
		in.CertIssuers = appendUniqueStr(in.CertIssuers, model.Deref(w.Cert.IssuerOrg), model.Deref(w.Cert.IssuerCn))
	}
	if o := n.Onvif; o != nil {
		in.ONVIF = &classify.ONVIF{
			Name: model.Deref(o.Name), Hardware: model.Deref(o.Hardware),
			Manufacturer: model.Deref(o.Manufacturer), Types: o.DeviceTypes,
		}
	}
}

// bestHostname prefers real names over reverse-DNS placeholders and machine
// identifiers (e.g. Home Assistant announces itself as "<uuid>.local"), and
// never takes a Kubernetes cluster name (a DNS server in a pod naming the
// address after its own service), whichever integration reported it.
func bestHostname(names []string) string {
	for _, n := range names {
		if !strings.HasSuffix(n, ".arpa") && net.ParseIP(n) == nil && !isIdentifier(shortName(n)) && !model.ClusterName(n) {
			return n
		}
	}
	return ""
}

// isIdentifier reports whether a name is a long hex/UUID string rather than a name.
func isIdentifier(s string) bool {
	s = strings.ReplaceAll(s, "-", "")
	if len(s) < 16 {
		return false
	}
	for _, c := range strings.ToLower(s) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// shortName turns "nas.home.lan" or "Living-Room.local" into "nas" / "Living-Room".
func shortName(name string) string {
	if name == "" || net.ParseIP(name) != nil {
		return name
	}
	short, _, _ := strings.Cut(name, ".")
	return short
}

func appendUniqueStr(list []string, items ...string) []string {
	for _, it := range items {
		if it != "" && !slices.Contains(list, it) {
			list = append(list, it)
		}
	}
	return list
}

// groupSegments replaces "many clients behind one access port" with a
// segment node: something unmanaged (dumb switch, AP, hypervisor) is there.
func (b *builder) groupSegments() {
	groups := map[portKey][]*Node{}
	for _, n := range b.nodes {
		if n.Kind != KindClient || n.Port == "" || n.SSID != "" {
			continue
		}
		parent := b.nodes[n.ParentID]
		if parent == nil || parent.Kind != KindDevice {
			continue
		}
		k := portKey{n.ParentID, n.Port}
		if _, up := b.uplinks[k]; up {
			continue
		}
		if e := b.edges[edgeKey(n.ParentID, n.ID)]; e == nil || e.Kind != EdgeFDB {
			continue
		}
		groups[k] = append(groups[k], n)
	}
	for k, clients := range groups {
		if len(clients) < SegmentMinMACs {
			continue
		}
		seg := &Node{
			ID: "seg:" + k.node + ":" + k.port, Kind: KindSegment, Label: "Unmanaged segment",
			Role: string(model.DeviceRoleUnknown), Online: true, ParentID: k.node, Port: k.port, MACCount: len(clients),
		}
		b.nodes[seg.ID] = seg
		b.addEdge(k.node, k.port, seg.ID, "", EdgeFDB, portSpeed(b.nodes[k.node].Device, k.port))
		for _, c := range clients {
			delete(b.edges, edgeKey(k.node, c.ID))
			c.ParentID, c.Port = seg.ID, ""
			b.addEdge(seg.ID, "", c.ID, "", EdgeInferred, 0)
		}
	}
}

// listsClients: the device's integration reports its clients (an access
// point's Wi-Fi clients, or the wired ones it sees).
func (b *builder) listsClients(id string) bool {
	for _, d := range b.sources[id] {
		if len(d.WirelessClients) > 0 || len(d.Fdb) > 0 {
			return true
		}
	}
	return false
}

// endTypes are the device types that never carry anyone else's traffic. A
// computer, server, hypervisor or NAS may run VMs or bridge, an IP phone has
// a PC port, and an unknown type proves nothing.
var endTypes = []string{
	classify.Printer, classify.Printer3D, classify.Camera, classify.TV, classify.MediaPlayer,
	classify.Speaker, classify.SmartHome, classify.SmartLight, classify.SmartPlug, classify.SmartSwitch,
	classify.Sensor, classify.Thermostat, classify.Appliance, classify.AirConditioner,
	classify.SolarInverter, classify.GameConsole, classify.UPS, classify.Phone, classify.Tablet,
	classify.Wearable,
}

// endDevice tells a device read by an integration that positively carries no
// one else's traffic: no role from its integration (role unknown also covers
// hypervisors, appliances and bridged modems, so it is not enough), no client
// list of its own, and classified as an end device (a printer, a camera, a
// TV...) from what is known about it. What shares its switch port is beside
// it, not behind it.
func (b *builder) endDevice(n *Node) bool {
	if n.Kind != KindDevice || n.Role != string(model.DeviceRoleUnknown) || b.listsClients(n.ID) {
		return false
	}
	vendor := n.Vendor
	if vendor == "" && n.Device != nil && len(n.Device.MACs) > 0 {
		vendor = oui.Lookup(string(n.Device.MACs[0]))
	}
	in := classify.Input{
		Kind: string(n.Kind), Vendor: vendor, Model: n.Model, Hostname: firstNonEmpty(n.Hostname, n.Label),
		OS: n.ReportedOS, OpenPorts: n.OpenPorts, Services: n.Services, Titles: n.Titles, Banners: n.Banners,
	}
	n.Evidence(&in, nil)
	typ := classify.Classify(in).Type
	return slices.Contains(endTypes, typ)
}

func (b *builder) isClientOf(id string, m model.MACAddress) bool {
	for _, d := range b.sources[id] {
		for _, w := range d.WirelessClients {
			if w.MAC == m {
				return true
			}
		}
		for _, f := range d.Fdb {
			if f.MAC == m {
				return true
			}
		}
	}
	return false
}

// sharedPorts draws the unmanaged switch found on a port towards a device (see
// beside): a segment on that port, with the device and those clients under it.
func (b *builder) sharedPorts() {
	keys := make([]portKey, 0, len(b.beside))
	for k := range b.beside {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y portKey) int { return strings.Compare(x.node+x.port, y.node+y.port) })
	for _, k := range keys {
		dev := b.uplinks[k]
		clients := b.beside[k]
		seg := &Node{
			ID: "seg:" + k.node + ":" + k.port, Kind: KindSegment, Label: "Unmanaged segment",
			Role: string(model.DeviceRoleUnknown), Online: true, ParentID: k.node, Port: k.port,
			MACCount: len(clients) + 1,
		}
		b.nodes[seg.ID] = seg
		up := b.edges[edgeKey(k.node, dev)]
		delete(b.edges, edgeKey(k.node, dev))
		b.addEdge(k.node, k.port, seg.ID, "", EdgeFDB, portSpeed(b.nodes[k.node].Device, k.port))
		devPort := ""
		if up != nil {
			devPort = up.TargetPort
		}
		b.addEdge(seg.ID, "", dev, devPort, EdgeInferred, 0)
		if n := b.nodes[dev]; n != nil {
			n.ParentID, n.Port = seg.ID, ""
		}
		for _, id := range clients {
			delete(b.edges, edgeKey(k.node, id))
			if c := b.nodes[id]; c != nil {
				c.ParentID, c.Port = seg.ID, ""
			}
			b.addEdge(seg.ID, "", id, "", EdgeInferred, 0)
		}
	}
}

// fillDirectLinkSpeeds gives a link the speed of the device port it uses when
// that port has a single link: nothing else is behind it, so the port speed is
// the link speed (e.g. a firewall's WAN port and the modem). A port shared by
// many devices (seen through ARP) has a switch behind it; its speed is not
// the speed of each device's link.
func (b *builder) fillDirectLinkSpeeds() {
	uses := map[portKey]int{}
	for _, e := range b.edges {
		if e.SourcePort != "" {
			uses[portKey{e.Source, e.SourcePort}]++
		}
		if e.TargetPort != "" {
			uses[portKey{e.Target, e.TargetPort}]++
		}
	}
	for _, e := range b.edges {
		if e.SpeedMbps != 0 {
			continue
		}
		for _, end := range []portKey{{e.Source, e.SourcePort}, {e.Target, e.TargetPort}} {
			if end.port == "" || uses[end] != 1 || b.nodes[end.node] == nil {
				continue
			}
			if speed := portSpeed(b.nodes[end.node].Device, end.port); speed > 0 {
				e.SpeedMbps = speed
				break
			}
		}
	}
}

// addWANs adds one node per internet uplink of each router/firewall, as
// its parent: several WANs give several parents.
func (b *builder) addWANs(managed []string) {
	nets := b.lanNets()
	// VLANs that are a LAN somewhere: an address on them, or a subnet.
	lanVLANs := map[uint16]bool{}
	for _, id := range managed {
		for _, d := range b.sources[id] {
			for _, i := range d.Interfaces {
				if v := model.Deref(i.Vlan); v > 0 && !model.Deref(i.Wan) && len(i.IPs) > 0 {
					lanVLANs[v] = true
				}
			}
			for _, v := range d.Vlans {
				if v.Subnet != nil {
					lanVLANs[v.ID] = true
				}
			}
		}
	}
	for _, id := range managed {
		var ifaces []model.Interface
		var gateways []model.Gateway
		seen := map[string]bool{}
		for _, d := range b.sources[id] {
			for _, i := range d.Interfaces {
				if !seen[i.Name] {
					seen[i.Name] = true
					ifaces = append(ifaces, i)
				}
			}
			gateways = append(gateways, d.Gateways...)
		}
		byName := map[string]model.Interface{}
		lanMAC := map[model.MACAddress]bool{}
		for _, i := range ifaces {
			byName[i.Name] = i
			if !model.Deref(i.Wan) && len(i.IPs) > 0 && i.MAC != nil {
				lanMAC[*i.MAC] = true
			}
		}
		for _, i := range ifaces {
			if !model.Deref(i.Wan) || b.nestedWAN(id, i, gateways, nets) {
				continue
			}
			wanID := "wan:" + id + ":" + i.Name
			link := &WANLink{Interface: i.Name, SpeedMbps: model.Deref(i.SpeedMbps), IPs: i.IPs}
			// Follow the chain (PPPoE → VLAN → port) to the physical port.
			chain := []string{i.Name}
			for p, n := model.Deref(i.Parent), 0; p != "" && n < 4; n++ {
				chain = append(chain, p)
				link.Port = p
				p = model.Deref(byName[p].Parent)
			}
			for _, g := range gateways {
				if model.Deref(g.Interface) == i.Name {
					link.Gateways = append(link.Gateways, g)
				}
			}
			label := model.Deref(i.Description)
			if label == "" {
				label = "WAN"
			}
			b.nodes[wanID] = &Node{
				ID: wanID, Kind: KindWAN, Label: label, Role: "wan",
				Online: model.Deref(i.Up) && wanUp(link.Gateways), WAN: link,
			}
			for _, p := range chain {
				b.wanPorts[portKey{id, p}] = wanID
				// The VLAN that carries it through the switches: its own tag,
				// else the only one its port's MAC is learned in (an access port)
				// — unless the router uses that MAC on its LAN too (many do), or
				// the VLAN is a LAN somewhere (an uplink's VLAN is L2 only).
				mac := model.Deref(byName[p].MAC)
				if v := model.Deref(byName[p].Vlan); v > 1 {
					b.claimWANVLAN(v, wanID)
				} else if vlans := b.macVLANs[mac]; len(vlans) == 1 && !lanMAC[mac] && !lanVLANs[vlans[0]] {
					b.claimWANVLAN(vlans[0], wanID)
				}
			}
			port := link.Port
			if port == "" {
				port = i.Name
			}
			b.addEdge(wanID, "", id, port, EdgeInferred, link.SpeedMbps)
		}
	}
}

// wanUp: an uplink is up unless every gateway on it is down.
func wanUp(gateways []model.Gateway) bool {
	for _, g := range gateways {
		if g.Status != model.GatewayStatusDown {
			return true
		}
	}
	return len(gateways) == 0
}

func edgeKey(a, c string) string {
	if c < a {
		a, c = c, a
	}
	return a + "|" + c
}

// result orients edges away from the root (router/firewall) and returns
// nodes and edges in a deterministic order.
func (b *builder) result() Topology {
	adj := map[string][]string{}
	for _, e := range b.edges {
		adj[e.Source] = append(adj[e.Source], e.Target)
		adj[e.Target] = append(adj[e.Target], e.Source)
	}
	depth := map[string]int{}
	var queue []string
	for _, id := range b.rootIDs(adj) {
		if _, seen := depth[id]; !seen {
			depth[id] = 0
			queue = append(queue, id)
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			next := adj[cur]
			sort.Strings(next)
			for _, nb := range next {
				if _, seen := depth[nb]; !seen {
					depth[nb] = depth[cur] + 1
					queue = append(queue, nb)
				}
			}
		}
	}

	t := Topology{Nodes: make([]Node, 0, len(b.nodes)), Edges: make([]Edge, 0, len(b.edges)), Attached: b.attached}
	for _, e := range b.edges {
		// WAN nodes are parents of their router, whatever the BFS found.
		toWAN := b.nodes[e.Target] != nil && b.nodes[e.Target].Kind == KindWAN &&
			(b.nodes[e.Source] == nil || b.nodes[e.Source].Kind != KindWAN)
		if toWAN || (depth[e.Target] < depth[e.Source] && b.nodes[e.Source].Kind != KindWAN) {
			e.Source, e.Target, e.SourcePort, e.TargetPort = e.Target, e.Source, e.TargetPort, e.SourcePort
		}
		t.Edges = append(t.Edges, *e)
	}
	for _, n := range b.nodes {
		t.Nodes = append(t.Nodes, *n)
	}
	sort.Slice(t.Nodes, func(i, j int) bool { return t.Nodes[i].ID < t.Nodes[j].ID })
	sort.Slice(t.Edges, func(i, j int) bool { return t.Edges[i].ID < t.Edges[j].ID })
	return t
}

// rootIDs returns BFS starting points: firewalls and routers first, then the
// best connected node of each remaining component. A firewall or router whose
// WAN is a link into another device's LAN (a firewall behind the operator's
// ONT) is not the center: the device with the real internet uplink is, and the
// nested one hangs below it.
func (b *builder) rootIDs(adj map[string][]string) []string {
	rank := func(n *Node) int {
		switch {
		case n.Kind == KindDevice && b.center[n.ID] && n.Role == string(model.DeviceRoleFirewall):
			return -2
		case n.Kind == KindDevice && b.center[n.ID]:
			return -1
		case n.Kind == KindDevice && n.Role == string(model.DeviceRoleFirewall):
			return 0
		case n.Kind == KindDevice && n.Role == string(model.DeviceRoleRouter):
			return 1
		case n.Kind == KindDevice && inside(n.Device):
			return 3 // below its host, however many containers it links
		case n.Kind == KindDevice:
			return 2
		case n.Kind == KindUnmanaged:
			return 3
		}
		return 4
	}
	ids := make([]string, 0, len(b.nodes))
	for id := range b.nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, c := b.nodes[ids[i]], b.nodes[ids[j]]
		if ra, rc := rank(a), rank(c); ra != rc {
			return ra < rc
		}
		if da, dc := len(adj[a.ID]), len(adj[c.ID]); da != dc {
			return da > dc
		}
		return a.ID < c.ID
	})
	return ids
}

func (b *builder) sortedIDs(kind NodeKind) []string {
	var ids []string
	for id, n := range b.nodes {
		if n.Kind == kind {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// ownIP is the first of the addresses seen for a MAC, skipping one leased to
// another MAC while this MAC has a lease of its own. A machine with two
// interfaces on one network (Wi-Fi and cable) answers ARP for both of its
// addresses from either interface (Linux "ARP flux"), so ARP alone would give
// both interfaces the same address. A MAC without a lease (a static address
// inside the pool) keeps what ARP says: that is a real duplicate.
func ownIP(m model.MACAddress, leaseIPs map[model.MACAddress]string, leased map[string]model.MACAddress, ips ...string) string {
	for _, ip := range ips {
		if ip == "" {
			continue
		}
		if owner, ok := leased[ip]; ok && owner != m && leaseIPs[m] != "" {
			continue
		}
		return ip
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
