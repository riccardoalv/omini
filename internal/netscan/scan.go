// Package netscan implements the built-in "Network scan" integration: it
// finds every device on the local networks without any configuration on
// them, combining ARP, ICMP, TCP probes, reverse DNS, NetBIOS, mDNS, SSDP and
// ONVIF WS-Discovery.
package netscan

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/oui"
	"github.com/riccardoalv/omini/internal/snmp"
	"github.com/riccardoalv/omini/internal/webui"
)

// Integration is the network scanner. Zero values of the exported fields mean
// the production defaults; tests override them.
type Integration struct {
	ARPPath     string        // default /proc/net/arp
	RoutePath   string        // default /proc/net/route
	Ports       []int         // default CommonPorts
	PortTimeout time.Duration // default 700ms
	SettleTime  time.Duration // wait after the sweep for ARP/ICMP answers; default 1.5s
	DeepEvery   time.Duration // how often ports and names are re-checked per host; default 6h
	NoMulticast bool          // disable mDNS/SSDP/ONVIF (tests)
	NoPing      bool          // disable ICMP (tests)
	NoWebTitles bool          // disable web title detection (tests)
	OSRelease   string        // default /etc/os-release
	SNMPPort    int           // default 161 (tests use a fake agent)
	SNMPTimeout time.Duration // per SNMP request; default 2s
	Locals      func() []localNet
	// SNMPHostLimit bounds the SNMP read of one device, so one slow agent
	// cannot use up the scan; default 20s.
	SNMPHostLimit time.Duration
	// Fingerprints keeps the DHCP fingerprints across restarts (nil: memory only).
	Fingerprints FingerprintStore
	// ListenDHCP reads DHCP requests (default: a packet socket; tests replace it).
	ListenDHCP func(ctx context.Context, packet func([]byte)) error
	// ProbeDHCP and QueryDNS run the DHCP and DNS checks (tests replace them).
	ProbeDHCP func(ctx context.Context, iface string, mac net.HardwareAddr) ([]model.DhcpOffer, error)
	QueryDNS  func(ctx context.Context, server, name string) model.DnsQuery

	dhcp dhcpWatch
	mu   sync.Mutex
	deep map[string]deepInfo // per host (MAC, or IP when unknown)
	// SNMP devices read, by device key: where to send a change.
	agents map[string]agent
	// The last good SNMP read of each host (by address), told again for a
	// few rounds when a read fails (see collectSNMP).
	lastSNMP map[string]lastRead
	now      func() time.Time
	// ssdp browses SSDP (default browseSSDP; tests replace it).
	ssdp func(ctx context.Context, wait time.Duration, allowed func(netip.Addr) bool) map[netip.Addr]announce
	// onvif sends the ONVIF WS-Discovery probe (default browseONVIF; tests replace it).
	onvif func(ctx context.Context, wait time.Duration) map[netip.Addr]model.Onvif
	// alive checks over TCP an address that did not answer ARP or ping
	// (default tcpAlive on livenessPorts; tests replace it).
	alive func(ctx context.Context, ip netip.Addr) bool
	// readSNMP reads one device (default snmp.Collect; tests replace it).
	readSNMP func(ctx context.Context, t snmp.Target) (model.Device, error)
	// routed is where the TCP check of routed subnets is (see routedState).
	routed routedState
}

type deepInfo struct {
	ports   []int
	names   []string
	netbios string
	banner  string   // SSH version string
	titles  []string // web interface titles
	web     []webui.Service
	snmp    string // community the host's SNMP agent answered to; empty without SNMP
	at      time.Time
}

func New() *Integration { return &Integration{} }

func (*Integration) Info() integration.Info {
	return integration.Info{
		Type: "network",
		Name: "Network scan",
		Description: "Finds every device on your network with no setup on them: ARP, ping, open ports, " +
			"reverse DNS, NetBIOS, mDNS/Bonjour, UPnP and SNMP. Run Omini with host networking for best results.",
		Kind:   integration.KindCore,
		Single: true, // one scan covers every subnet: two would compete
		Fields: fields(),
		// Ports of SNMP devices, with a write community or a v3 user allowed to write.
		Changes: []model.ChangeKind{
			model.ChangeKindPortEnabled, model.ChangeKindPortVlans, model.ChangeKindVlanSet, model.ChangeKindVlanDelete,
		},
	}
}

func fields() []model.FormField {
	methods := model.Ptr("Methods")
	advanced := model.Ptr("Advanced")
	v3 := model.Ptr("SNMP v3")
	method := func(key, label, help string) model.FormField {
		return model.FormField{Key: key, Type: model.FormFieldTypeBool, Label: model.Ptr(label), Help: model.Ptr(help), Default: true, Group: methods}
	}
	return []model.FormField{
		{
			Key: "subnets", Type: model.FormFieldTypeString, Label: model.Ptr("Subnets"), Default: "auto",
			Help: model.Ptr(`"auto" scans the networks this server is connected to, or list them: 192.168.1.0/24, 10.0.20.0/24`),
		},
		{
			Key: "learned_subnets", Type: model.FormFieldTypeBool, Label: model.Ptr("Also scan the routers' networks"), Default: true,
			Help: model.Ptr(`With "auto": the private networks your routers and firewalls report (VLANs, other LANs, up to 16) are scanned too, through the router (ping and open ports; no MAC addresses).`),
		},
		method("arp", "ARP", "Finds every device on the local network, even ones that ignore everything else."),
		method("ping", "Ping (ICMP)", "Finds devices that answer ping; the reply also hints the operating system."),
		method("port_scan", "Open ports", "Checks common ports to identify services (web, SSH, SMB, printers, cameras...)."),
		method("dns", "Reverse DNS", "Asks this server's DNS and the router's DNS for device names."),
		method("netbios", "NetBIOS", "Asks Windows and Samba machines for their names."),
		method("mdns", "mDNS / Bonjour", "Listens to what devices announce: names, models and services (AirPlay, Chromecast, printers...)."),
		method("ssdp", "SSDP / UPnP", "Reads manufacturer and model from TVs, routers and media players, and the port mappings devices opened on the router through UPnP (only read, never changed)."),
		method("onvif", "ONVIF", "Asks IP cameras and video recorders to announce themselves (WS-Discovery): their model, and that they are cameras."),
		method("web_titles", "Web page titles", "Reads the title of web interfaces and the names on their HTTPS certificates to recognize apps (Proxmox, TrueNAS, Home Assistant...)."),
		method("ssh_banners", "SSH banners", "Reads the SSH version line, which often names the operating system."),
		method("dhcp", "DHCP fingerprints", "Watches the address requests devices send when they join the network: what they ask for tells their operating system (Android, Windows, Apple, Linux...). Only watches, never answers; sees this server's own network; needs raw sockets (root in Docker)."),
		method("dhcp_check", "DHCP check", "Every round, asks the network for an address (DHCPDISCOVER, never taking one) to check the DHCP server answers, and that no other one does. Needs raw sockets (root in Docker)."),
		method("dns_check", "DNS check", "Every round, each DNS server of the network resolves an external name and a local one, timed."),
		method("snmp", "SNMP", "Reads ports, traffic, neighbors (LLDP), MAC tables and ARP from managed switches, routers and firewalls that have SNMP (v2c or v3) enabled. With a write community (or a v3 user allowed to write) it can also enable and disable their ports and change their VLANs (Q-BRIDGE-MIB)."),
		{
			Key: "snmp_communities", Type: model.FormFieldTypeSecret, Label: model.Ptr("SNMP communities"), Default: "public", Group: methods,
			Help: model.Ptr(`Read-only communities to try, separated by commas (e.g. "public, homelab"). It is the "community" or "read community" set in the device's SNMP settings.`),
		},
		{
			Key: "snmp_write_community", Type: model.FormFieldTypeSecret, Label: model.Ptr("SNMP write community"), Group: methods,
			Help: model.Ptr(`To change SNMP devices from Omini (enable and disable ports, change VLANs): the "write" or "read-write" community of the device's SNMP settings. Empty: SNMP v2c devices are only read (a v3 user allowed to write also works).`),
		},
		{
			Key: "snmp_v3_user", Type: model.FormFieldTypeString, Label: model.Ptr("User"), Group: v3,
			Help: model.Ptr("Set it to also try SNMP v3 (tried before the communities). Leave empty for v2c only."),
		},
		{
			Key: "snmp_v3_auth", Type: model.FormFieldTypeSelect, Label: model.Ptr("Authentication"), Group: v3, Default: "sha",
			Options: []string{"none", "md5", "sha", "sha224", "sha256", "sha384", "sha512"},
		},
		{Key: "snmp_v3_auth_pass", Type: model.FormFieldTypeSecret, Label: model.Ptr("Authentication password"), Group: v3},
		{
			Key: "snmp_v3_priv", Type: model.FormFieldTypeSelect, Label: model.Ptr("Privacy (encryption)"), Group: v3, Default: "aes",
			Options: []string{"none", "des", "aes", "aes192", "aes256", "aes192c", "aes256c"},
		},
		{Key: "snmp_v3_priv_pass", Type: model.FormFieldTypeSecret, Label: model.Ptr("Privacy password"), Group: v3},
		{
			Key: "ports", Type: model.FormFieldTypeString, Label: model.Ptr("Ports to check"), Group: advanced,
			Help: model.Ptr("Empty uses the common homelab ports. Example: 22,80,443,8000-8100 (at most 1024 ports)."),
		},
		{
			Key: "dns_test_name", Type: model.FormFieldTypeString, Label: model.Ptr("External name for the DNS check"),
			Default: DefaultDNSName, Group: advanced,
			Help: model.Ptr("A name on the internet each DNS server must resolve."),
		},
		{
			Key: "deep_interval", Type: model.FormFieldTypeInt, Label: model.Ptr("Re-check ports and names every (hours)"),
			Default: 6, Group: advanced,
			Help: model.Ptr("Ports, names and banners are checked once per new device and again after this many hours."),
		},
	}
}

// options are the scan settings of one integration instance.
type options struct {
	arp, ping, ports, dns, netbios, mdns, ssdp, onvif, titles, banners, snmp, dhcp bool
	dhcpCheck, dnsCheck                                                            bool
	dnsName                                                                        string
	communities                                                                    []string
	writeCommunity                                                                 string
	v3                                                                             *snmp.V3
	portList                                                                       []int
	deepEvery                                                                      time.Duration
}

// Validate checks the settings before they are saved.
func (s *Integration) Validate(cfg integration.Config) error {
	if _, err := parseSubnetSpec(cfg.String("subnets")); err != nil {
		return err
	}
	_, err := s.options(cfg)
	return err
}

func (s *Integration) options(cfg integration.Config) (options, error) {
	s.mu.Lock()
	s.defaults()
	s.mu.Unlock()
	o := options{
		arp: cfg.Bool("arp", true), ping: cfg.Bool("ping", true) && !s.NoPing,
		ports: cfg.Bool("port_scan", true), dns: cfg.Bool("dns", true), netbios: cfg.Bool("netbios", true),
		mdns: cfg.Bool("mdns", true) && !s.NoMulticast, ssdp: cfg.Bool("ssdp", true) && !s.NoMulticast,
		onvif:  cfg.Bool("onvif", true) && !s.NoMulticast,
		titles: cfg.Bool("web_titles", true) && !s.NoWebTitles, banners: cfg.Bool("ssh_banners", true),
		snmp: cfg.Bool("snmp", true), dhcp: cfg.Bool("dhcp", true), portList: s.Ports, deepEvery: s.DeepEvery,
	}
	for _, c := range strings.Split(cfg.String("snmp_communities"), ",") {
		if c = strings.TrimSpace(c); c != "" && !slices.Contains(o.communities, c) {
			o.communities = append(o.communities, c)
		}
	}
	if len(o.communities) == 0 {
		o.communities = []string{"public"}
	}
	o.writeCommunity = strings.TrimSpace(cfg.String("snmp_write_community"))
	o.dhcpCheck, o.dnsCheck = cfg.Bool("dhcp_check", true), cfg.Bool("dns_check", true)
	o.dnsName = strings.TrimSpace(cfg.String("dns_test_name"))
	if o.dnsName == "" {
		o.dnsName = DefaultDNSName
	}
	if len(o.communities) > 10 {
		return o, fmt.Errorf("at most 10 SNMP communities")
	}
	if user := strings.TrimSpace(cfg.String("snmp_v3_user")); user != "" {
		o.v3 = &snmp.V3{
			User: user, Auth: cfg.String("snmp_v3_auth"), AuthPass: cfg.String("snmp_v3_auth_pass"),
			Priv: cfg.String("snmp_v3_priv"), PrivPass: cfg.String("snmp_v3_priv_pass"),
		}
		if err := o.v3.Check(); err != nil {
			return o, err
		}
	}
	if spec := strings.TrimSpace(cfg.String("ports")); spec != "" {
		list, err := parsePorts(spec)
		if err != nil {
			return o, err
		}
		o.portList = list
	}
	if h := cfg.Int("deep_interval", 0); h > 0 {
		if h > 24*30 {
			return o, fmt.Errorf("re-check interval must be at most 720 hours")
		}
		o.deepEvery = time.Duration(h) * time.Hour
	}
	return o, nil
}

// parsePorts parses "22,80,8000-8100".
func parsePorts(spec string) ([]int, error) {
	var out []int
	seen := map[int]bool{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		lo, hi, isRange := strings.Cut(part, "-")
		a, err1 := strconv.Atoi(strings.TrimSpace(lo))
		b := a
		var err2 error
		if isRange {
			b, err2 = strconv.Atoi(strings.TrimSpace(hi))
		}
		if err1 != nil || err2 != nil || a < 1 || b > 65535 || a > b {
			return nil, fmt.Errorf("invalid port or range %q (use e.g. 22,80,8000-8100)", part)
		}
		for p := a; p <= b; p++ {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
		if len(out) > 1024 {
			return nil, fmt.Errorf("too many ports (at most 1024)")
		}
	}
	return out, nil
}

func (s *Integration) Test(ctx context.Context, cfg integration.Config) (string, error) {
	prefixes, err := s.prefixes(ctx, cfg)
	if err != nil {
		return "", err
	}
	names := make([]string, len(prefixes))
	for i, p := range prefixes {
		names[i] = p.String()
	}
	return "Will scan " + strings.Join(names, ", "), nil
}

func (s *Integration) defaults() {
	if s.ARPPath == "" {
		s.ARPPath = "/proc/net/arp"
	}
	if s.RoutePath == "" {
		s.RoutePath = "/proc/net/route"
	}
	if s.Ports == nil {
		s.Ports = CommonPorts
	}
	if s.PortTimeout == 0 {
		s.PortTimeout = 700 * time.Millisecond
	}
	if s.SettleTime == 0 {
		s.SettleTime = 1500 * time.Millisecond
	}
	if s.DeepEvery == 0 {
		s.DeepEvery = 6 * time.Hour
	}
	if s.Locals == nil {
		s.Locals = localNetworks
	}
	if s.OSRelease == "" {
		s.OSRelease = "/etc/os-release"
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.SNMPTimeout == 0 {
		s.SNMPTimeout = 2 * time.Second
	}
	if s.SNMPHostLimit == 0 {
		s.SNMPHostLimit = 20 * time.Second
	}
	if s.alive == nil {
		s.alive = func(ctx context.Context, ip netip.Addr) bool {
			return tcpAlive(ctx, ip, livenessPorts, 400*time.Millisecond)
		}
	}
	if s.readSNMP == nil {
		s.readSNMP = snmp.Collect
	}
	if s.deep == nil {
		s.deep = map[string]deepInfo{}
	}
}

// MaxLearned is how many subnets learned from other integrations are scanned.
const MaxLearned = 16

func (s *Integration) prefixes(ctx context.Context, cfg integration.Config) ([]netip.Prefix, error) {
	s.mu.Lock()
	s.defaults()
	s.mu.Unlock()
	spec, err := parseSubnetSpec(cfg.String("subnets"))
	if err != nil {
		return nil, err
	}
	if spec == nil {
		var out []netip.Prefix
		for _, l := range s.Locals() {
			if !containsPrefix(out, l.Prefix) {
				out = append(out, l.Prefix)
			}
		}
		// Subnets the routers and firewalls report (VLANs, other LANs): scanned
		// too, routed (no ARP: ping and TCP find the hosts).
		if cfg.Bool("learned_subnets", true) {
			learned := 0
			for _, p := range integration.KnownSubnets(ctx) {
				if learned == MaxLearned || overlaps(out, p) {
					continue
				}
				out = append(out, p)
				learned++
			}
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("no private IPv4 network found on this server; list the subnets to scan")
		}
		return out, nil
	}
	return spec, nil
}

// overlaps reports whether p overlaps a subnet of the list.
func overlaps(list []netip.Prefix, p netip.Prefix) bool {
	for _, x := range list {
		if x.Overlaps(p) {
			return true
		}
	}
	return false
}

func containsPrefix(list []netip.Prefix, p netip.Prefix) bool {
	for _, x := range list {
		if x == p {
			return true
		}
	}
	return false
}

// hostAcc accumulates what every method learned about one address.
type hostAcc struct {
	ip  netip.Addr
	mac model.MACAddress
	ann announce
	src []string
	ttl int
	os  string
	// forwards are the UPnP port mappings of a gateway (its IGD service).
	forwards []model.PortForward
	// onvif is what the host answered to the ONVIF WS-Discovery probe.
	onvif *model.Onvif
}

func (s *Integration) Collect(ctx context.Context, cfg integration.Config) ([]model.Device, error) {
	prefixes, err := s.prefixes(ctx, cfg)
	if err != nil {
		return nil, err
	}
	opts, err := s.options(cfg)
	if err != nil {
		return nil, err
	}
	if opts.dhcp {
		s.watchDHCP(ctx)
	}
	// The scan stops a margin before the collector's limit and reports what
	// it found: a slow phase never costs the hosts already found (#59).
	parent := ctx
	cancel := context.CancelFunc(func() {})
	if end, ok := scanDeadline(ctx, time.Now()); ok {
		ctx, cancel = context.WithDeadline(ctx, end)
	}
	defer cancel()
	stoppedDuring := ""
	phase := func(name string) {
		if stoppedDuring == "" && ctx.Err() != nil && parent.Err() == nil {
			stoppedDuring = name
		}
	}

	locals := s.Locals()
	inScope := func(ip netip.Addr) bool {
		for _, p := range prefixes {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
	self := map[netip.Addr]localNet{}
	for _, l := range locals {
		self[l.Self] = l
	}

	var targets []netip.Addr
	for _, p := range prefixes {
		hs, err := hostsOf(p)
		if err != nil {
			return nil, err
		}
		for _, h := range hs {
			if _, mine := self[h]; !mine {
				targets = append(targets, h)
			}
		}
	}

	var (
		mu    sync.Mutex
		hosts = map[netip.Addr]*hostAcc{}
	)
	seen := func(ip netip.Addr, source string) *hostAcc {
		mu.Lock()
		defer mu.Unlock()
		h := hosts[ip]
		if h == nil {
			h = &hostAcc{ip: ip}
			hosts[ip] = h
		}
		h.src = appendUnique(h.src, source)
		return h
	}
	// This server is on the network too, and gets the deep scan like any
	// other host (ports, web pages, SSH banner, names): it is only left out
	// of the sweep, which would just prove it is alive.
	hostname, _ := os.Hostname()
	for _, l := range locals {
		if inScope(l.Self) {
			h := seen(l.Self, "self")
			h.mac, h.os = l.MAC, localOS(s.OSRelease)
			h.ann.merge(announce{Hostnames: []string{hostname}, Services: []string{"omini"}})
		}
	}

	// Multicast discovery runs during the sweep.
	var (
		wg               sync.WaitGroup
		mdnsRes, ssdpRes map[netip.Addr]announce
	)
	if opts.mdns {
		wg.Add(1)
		go func() { defer wg.Done(); mdnsRes = browseMDNS(ctx, 3*time.Second) }()
	}
	if opts.ssdp {
		wg.Add(1)
		browse := s.ssdp
		if browse == nil {
			browse = browseSSDP
		}
		go func() { defer wg.Done(); ssdpRes = browse(ctx, 3*time.Second, inScope) }()
	}
	var onvifRes map[netip.Addr]model.Onvif
	if opts.onvif {
		wg.Add(1)
		browse := s.onvif
		if browse == nil {
			browse = browseONVIF
		}
		go func() { defer wg.Done(); onvifRes = browse(ctx, 3*time.Second) }()
	}
	var dhcpRes map[string]model.DhcpCheck
	if opts.dhcpCheck {
		wg.Add(1)
		go func() { defer wg.Done(); dhcpRes = s.checkDHCP(ctx, locals) }()
	}

	// Sweep: every address gets one UDP datagram (forces ARP) and an ICMP echo.
	var ping *pinger
	if opts.ping {
		if p, err := newPinger(); err == nil {
			ping = p
			defer p.close()
		} else {
			slog.Debug("icmp unavailable, using ARP and TCP only", "err", err)
		}
	}
	sweep(ctx, targets, 128, func(ip netip.Addr) {
		if opts.arp {
			triggerARP(ip)
		}
		if ping != nil {
			ping.send(ip, 1)
		}
	})
	sleep(ctx, s.SettleTime)

	// ARP cache: every device that answered ARP, even if it ignores everything else.
	arpOK := false
	if entries, err := readARP(s.ARPPath); opts.arp && err == nil {
		arpOK = true
		for _, e := range entries {
			if inScope(e.IP) && !e.MAC.IsGroup() {
				seen(e.IP, "arp").mac = e.MAC
			}
		}
	}
	if ping != nil {
		for ip, ttl := range ping.replies() {
			if inScope(ip) {
				seen(ip, "icmp").ttl = ttl
			}
		}
	}

	// Addresses outside directly connected networks have no ARP: check them over TCP.
	direct := func(ip netip.Addr) bool {
		for _, l := range locals {
			if l.Prefix.Contains(ip) {
				return true
			}
		}
		return false
	}
	var localTCP, routedTCP []netip.Addr
	mu.Lock()
	for _, ip := range targets {
		switch {
		case hosts[ip] != nil:
		case !direct(ip):
			routedTCP = append(routedTCP, ip)
		case !arpOK:
			localTCP = append(localTCP, ip)
		}
	}
	mu.Unlock()
	probe := func(ctx context.Context) func(netip.Addr) bool {
		return func(ip netip.Addr) bool {
			if s.alive(ctx, ip) {
				seen(ip, "tcp")
				return true
			}
			return ctx.Err() == nil // false: the check was cut short
		}
	}
	// The directly connected networks first, whole; then the routed ones
	// in rotation, within a share of the time left: each silent address
	// costs about 2 s there, and several firewalled subnets would not fit.
	sweepOrdered(ctx, localTCP, 64, probe(ctx))
	phase("the sweep of the local subnets")
	// The local subnets were swept whole over ARP only when the sweep and its
	// settle time ran to the end and the ARP table was read: then an address
	// missing from the hosts did not answer (the topology trusts that silence
	// over a router's old neighbor entries).
	sweptWhole := opts.arp && arpOK && ctx.Err() == nil
	s.mu.Lock()
	order, nKnown := s.routed.routedOrder(routedTCP)
	s.mu.Unlock()
	routedCtx, cancelRouted := ctx, context.CancelFunc(func() {})
	if end, ok := ctx.Deadline(); ok {
		routedCtx, cancelRouted = context.WithDeadline(ctx, time.Now().Add(time.Until(end)/routedShare))
	}
	checked := sweepOrdered(routedCtx, order, 64, probe(routedCtx))
	cancelRouted()
	phase("the routed subnets' TCP check")
	pending := pendingSubnets(prefixes, order, checked)
	if pending != "" {
		slog.Debug("network scan: routed subnets checked in rotation, continuing next round", "pending", pending)
	}

	wg.Wait()
	for src, res := range map[string]map[netip.Addr]announce{"mdns": mdnsRes, "ssdp": ssdpRes} {
		for ip, a := range res {
			// What this server announces describes it too: merged into its host.
			if inScope(ip) {
				seen(ip, src).ann.merge(a)
			}
		}
	}

	for ip, o := range onvifRes {
		if inScope(ip) {
			if _, mine := self[ip]; !mine {
				h := seen(ip, "onvif")
				h.onvif = &o
			}
		}
	}

	phase("mDNS, SSDP and ONVIF")
	s.rememberRouted(hosts, order, nKnown, checked, func(ip netip.Addr) bool { return inScope(ip) && !direct(ip) })

	// Ports and names: once per new host, then every DeepEvery; the local
	// networks' hosts first.
	var list []*hostAcc
	for _, h := range hosts {
		list = append(list, h)
	}
	slices.SortFunc(list, func(a, b *hostAcc) int {
		if da, db := direct(a.ip), direct(b.ip); da != db {
			if da {
				return -1
			}
			return 1
		}
		return a.ip.Compare(b.ip)
	})
	gateway, _, _ := defaultGateway(s.RoutePath)
	if gw := hosts[gateway]; gw != nil && gw.ann.IGD != (igd{}) {
		gw.forwards = readPortMappings(ctx, gw.ann.IGD)
	}
	sweepHosts(ctx, list, 32, func(h *hostAcc) {
		d := s.deepScan(ctx, h, gateway, opts)
		if len(d.ports) > 0 {
			h.src = appendUnique(h.src, "tcp")
		}
		if len(d.names) > 0 {
			h.src = appendUnique(h.src, "dns")
		}
		if d.netbios != "" {
			h.src = appendUnique(h.src, "netbios")
		}
	})
	phase("ports and names")

	// Managed devices: a full SNMP read every run (traffic needs fresh counters).
	var managed []model.Device
	if opts.snmp {
		managed = s.collectSNMP(ctx, list, opts.v3)
	}
	phase("SNMP")

	var dnsRes []model.DnsCheck
	if opts.dnsCheck {
		dnsRes = s.checkDNS(ctx, opts.dnsName, dhcpRes, gateway, list)
	}
	phase("the DNS check")

	if errors.Is(parent.Err(), context.Canceled) {
		return nil, parent.Err() // shutting down
	}
	if stoppedDuring != "" {
		// What was found is reported; what did not finish goes on next round.
		attrs := []any{"stopped_during", stoppedDuring, "hosts", len(hosts)}
		if pending != "" {
			attrs = append(attrs, "routed_subnets_not_checked", pending)
		}
		slog.Warn("network scan reached its time limit; reporting the hosts found so far", attrs...)
	}
	devices := s.devices(prefixes, hosts)
	attachChecks(devices, prefixes, locals, dhcpRes, dnsRes)
	if sweptWhole {
		markSwept(devices, prefixes, locals)
	}
	return append(devices, managed...), nil
}

// attachChecks puts each local network's DHCP check on its device (one per
// prefix, in order), and the DNS checks on the first local network's.
func attachChecks(devices []model.Device, prefixes []netip.Prefix, locals []localNet,
	dhcp map[string]model.DhcpCheck, dns []model.DnsCheck,
) {
	first := true
	for _, l := range locals {
		i := slices.IndexFunc(prefixes, func(p netip.Prefix) bool { return p.Contains(l.Self) })
		if i < 0 || i >= len(devices) {
			continue
		}
		if c, ok := dhcp[l.Iface]; ok {
			devices[i].DhcpChecks = append(devices[i].DhcpChecks, c)
		}
		if first {
			devices[i].DnsChecks, first = dns, false
		}
	}
}

// markSwept lists, on each scanned network's device (one per prefix, in
// order), its subnet when it is directly connected: swept whole over ARP.
// Routed subnets are checked over TCP, often in rotation: their silence
// proves nothing.
func markSwept(devices []model.Device, prefixes []netip.Prefix, locals []localNet) {
	for i, p := range prefixes {
		if i >= len(devices) {
			return
		}
		p = p.Masked()
		if slices.ContainsFunc(locals, func(l localNet) bool {
			return l.Prefix.Bits() <= p.Bits() && l.Prefix.Contains(p.Addr())
		}) {
			devices[i].SweptSubnets = append(devices[i].SweptSubnets, p.String())
		}
	}
}

// snmpTarget is a host's agent with the credential it answered to (a
// community, or snmp.V3Credential for the v3 user).
func (s *Integration) snmpTarget(ip netip.Addr, credential string, v3 *snmp.V3) snmp.Target {
	t := snmp.Target{Host: ip.String(), Port: s.SNMPPort, Community: credential, Timeout: s.SNMPTimeout}
	if credential == snmp.V3Credential {
		t.Community, t.V3 = "", v3
	}
	return t
}

// keepSNMPRounds is how many rounds in a row a host's last good SNMP read
// stands in for reads that failed.
const keepSNMPRounds = 3

type lastRead struct {
	device model.Device
	misses int
}

// withoutCounters is a device read earlier, told again: its interfaces'
// byte and error counters are left out, so no traffic is computed from
// numbers that did not move (the next read measures over the whole time).
func withoutCounters(d model.Device) model.Device {
	d.Interfaces = slices.Clone(d.Interfaces)
	for i := range d.Interfaces {
		d.Interfaces[i].RxBytes, d.Interfaces[i].TxBytes = nil, nil
		d.Interfaces[i].RxErrors, d.Interfaces[i].TxErrors = nil, nil
	}
	return d
}

// collectSNMP reads every host whose SNMP agent answered during the deep
// scan. A host whose read fails (a busy agent timing out) is told with its
// last good read for up to keepSNMPRounds rounds: one missed read must not
// resolve its alerts and open them again on the next round.
func (s *Integration) collectSNMP(ctx context.Context, hosts []*hostAcc, v3 *snmp.V3) []model.Device {
	var (
		mu  sync.Mutex
		out []model.Device
	)
	sweepHosts(ctx, hosts, 8, func(h *hostAcc) {
		credential := s.cached(h).snmp
		if credential == "" || (credential == snmp.V3Credential && v3 == nil) {
			return
		}
		// One slow agent (it answers the probe, then times out on every
		// table) must not use up the scan: each read has its own limit.
		hctx, cancel := context.WithTimeout(ctx, s.SNMPHostLimit)
		d, err := s.readSNMP(hctx, s.snmpTarget(h.ip, credential, v3))
		cancel()
		if err != nil {
			if ctx.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, snmp.ErrNotAnswering)) {
				slog.Warn("snmp read of a slow agent stopped", "host", h.ip, "limit", s.SNMPHostLimit, "err", err)
			} else {
				slog.Debug("snmp read failed", "host", h.ip, "err", err)
			}
			if ctx.Err() != nil {
				return // the scan itself stopped: nothing to stand in for
			}
			s.mu.Lock()
			last, ok := s.lastSNMP[h.ip.String()]
			if ok && last.misses < keepSNMPRounds {
				last.misses++
				s.lastSNMP[h.ip.String()] = last
			} else {
				ok = false
				delete(s.lastSNMP, h.ip.String())
			}
			s.mu.Unlock()
			if ok {
				mu.Lock()
				h.src = appendUnique(h.src, "snmp")
				out = append(out, withoutCounters(last.device))
				mu.Unlock()
			}
			return
		}
		mu.Lock()
		h.src = appendUnique(h.src, "snmp")
		out = append(out, d)
		mu.Unlock()
		s.mu.Lock()
		if s.agents == nil {
			s.agents = map[string]agent{}
		}
		s.agents[d.Key] = agent{ip: h.ip, credential: credential}
		if s.lastSNMP == nil {
			s.lastSNMP = map[string]lastRead{}
		}
		s.lastSNMP[h.ip.String()] = lastRead{device: d}
		s.mu.Unlock()
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// deepScan returns cached port/name results, refreshing them when stale.
func (s *Integration) deepScan(ctx context.Context, h *hostAcc, gateway netip.Addr, opts options) deepInfo {
	key := string(h.mac)
	if key == "" {
		key = h.ip.String()
	}
	s.mu.Lock()
	d, ok := s.deep[key]
	s.mu.Unlock()
	if ok && s.now().Sub(d.at) < opts.deepEvery && !integration.Forced(ctx) {
		return d
	}
	remembered := d.snmp
	d = deepInfo{at: s.now()}
	if opts.ports {
		d.ports = scanPorts(ctx, h.ip, opts.portList, s.PortTimeout)
		sort.Ints(d.ports)
	}
	if opts.dns {
		d.names = reverseDNS(ctx, h.ip, gateway, 2*time.Second)
	}
	if opts.netbios {
		d.netbios = netbiosName(h.ip, 800*time.Millisecond)
	}
	if opts.snmp {
		probe := s.snmpTarget(h.ip, "", nil)
		probe.V3 = opts.v3
		var ok bool
		d.snmp, ok = snmp.Probe(ctx, probe, opts.communities)
		// A probe that got no answer (lost packets, a busy agent) keeps the
		// credential the host answered to before, while it is still set:
		// forgetting it would hide the device until the next deep scan.
		if !ok && stillConfigured(remembered, opts) {
			d.snmp = remembered
		}
	}
	if opts.banners && slices.Contains(d.ports, 22) {
		d.banner = sshBanner(ctx, h.ip, 1500*time.Millisecond)
	}
	if opts.titles {
		var web []int
		for _, p := range d.ports {
			if !notWeb[p] {
				web = append(web, p)
			}
		}
		if len(web) > 0 {
			d.web = webui.Titles(ctx, h.ip.String(), web)
			for _, svc := range d.web {
				d.titles = appendUnique(d.titles, svc.Title)
			}
		}
	}
	if ctx.Err() == nil {
		s.mu.Lock()
		s.deep[key] = d
		s.mu.Unlock()
	}
	return d
}

// stillConfigured reports whether a remembered SNMP credential is still in
// the settings (a community listed, or the v3 user set).
func stillConfigured(credential string, opts options) bool {
	if credential == snmp.V3Credential {
		return opts.v3 != nil
	}
	return credential != "" && slices.Contains(opts.communities, credential)
}

func (s *Integration) cached(h *hostAcc) deepInfo {
	key := string(h.mac)
	if key == "" {
		key = h.ip.String()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deep[key]
}

// devices groups hosts under their gateway (the router) or, without one, under
// a device standing for the scanned network.
func (s *Integration) devices(prefixes []netip.Prefix, hosts map[netip.Addr]*hostAcc) []model.Device {
	gwIP, _, gwErr := defaultGateway(s.RoutePath)

	byPrefix := map[netip.Prefix][]model.Host{}
	var gateway *model.Host
	var forwards []model.PortForward
	for _, h := range hosts {
		mh := s.toHost(h)
		if gwErr == nil && h.ip == gwIP {
			gateway, forwards = &mh, h.forwards
			continue
		}
		for _, p := range prefixes {
			if p.Contains(h.ip) {
				byPrefix[p] = append(byPrefix[p], mh)
				break
			}
		}
	}

	var out []model.Device
	for _, p := range prefixes {
		list := byPrefix[p]
		sort.Slice(list, func(i, j int) bool {
			return netip.MustParseAddr(list[i].IP).Less(netip.MustParseAddr(list[j].IP))
		})
		if gateway != nil && p.Contains(gwIP) {
			d := gatewayDevice(*gateway, list)
			d.PortForwards = forwards
			out = append(out, d)
			continue
		}
		out = append(out, model.Device{
			Key:   "net:" + p.String(),
			Name:  "Network " + p.String(),
			Role:  model.Ptr(model.DeviceRoleUnknown),
			Hosts: list,
		})
	}
	return out
}

func gatewayDevice(gw model.Host, hosts []model.Host) model.Device {
	d := model.Device{
		Key:   "gw:" + gw.IP,
		Name:  "Gateway",
		Host:  model.Ptr(gw.IP),
		Role:  model.Ptr(model.DeviceRoleRouter),
		IPs:   []string{gw.IP},
		Hosts: hosts,
	}
	if gw.MAC != nil {
		d.Key = string(*gw.MAC)
		d.MACs = []model.MACAddress{*gw.MAC}
	}
	if len(gw.Hostnames) > 0 {
		d.Name = gw.Hostnames[0]
	}
	d.Vendor = gw.Manufacturer
	if d.Vendor == nil {
		d.Vendor = gw.Vendor
	}
	d.Model = gw.Model
	// Keep what was learned about the gateway itself (ports, services) for classification.
	d.Hosts = append([]model.Host{gw}, d.Hosts...)
	return d
}

func (s *Integration) toHost(h *hostAcc) model.Host {
	d := s.cached(h)
	mh := model.Host{IP: h.ip.String(), Sources: h.src}
	if h.mac != "" {
		mac := h.mac
		mh.MAC = &mac
		if v := oui.Lookup(string(mac)); v != "" {
			mh.Vendor = model.Ptr(v)
		}
	}
	names := appendUnique(nil, d.names...)
	if fp, ok := s.dhcp.fingerprint(h.mac); ok && h.mac != "" {
		mh.Dhcp = &fp
		if fp.Hostname != nil {
			names = appendUnique(names, *fp.Hostname)
		}
	}
	names = appendUnique(names, d.netbios)
	names = appendUnique(names, h.ann.Hostnames...)
	if h.ann.Name != "" {
		names = appendUnique(names, h.ann.Name)
	}
	if !slices.ContainsFunc(names, realName) {
		// Last resort: the name a web interface's certificate was made for.
		names = appendUnique(names, certHostname(d.web))
	}
	mh.Hostnames = names
	mh.Services = h.ann.Services
	if h.ann.Manufacturer != "" {
		mh.Manufacturer = model.Ptr(h.ann.Manufacturer)
	}
	if h.ann.Model != "" {
		mh.Model = model.Ptr(h.ann.Model)
	}
	for _, p := range d.ports {
		mh.OpenPorts = append(mh.OpenPorts, uint16(p))
	}
	mh.Titles = d.titles
	for _, svc := range d.web {
		ws := model.WebService{Port: uint16(svc.Port), URL: svc.URL}
		if svc.Title != "" {
			ws.Title = model.Ptr(svc.Title)
		}
		ws.Cert = certModel(svc.Cert)
		mh.Web = append(mh.Web, ws)
	}
	if h.onvif != nil {
		o := *h.onvif
		mh.Onvif = &o
		if mh.Model == nil && o.Hardware != nil {
			mh.Model = model.Ptr(*o.Hardware)
		}
		if mh.Manufacturer == nil && o.Manufacturer != nil {
			mh.Manufacturer = model.Ptr(*o.Manufacturer)
		}
	}
	if d.banner != "" {
		mh.Banners = []string{d.banner}
	}
	if h.ttl > 0 {
		mh.TTL = model.Ptr(uint8(h.ttl))
	}
	if h.os != "" {
		mh.OS = model.Ptr(h.os)
	}
	return mh
}

// sweep runs fn for every address with bounded concurrency.
func sweep(ctx context.Context, ips []netip.Addr, workers int, fn func(netip.Addr)) {
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, ip := range ips {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			fn(ip)
		}()
	}
	wg.Wait()
}

func sweepHosts(ctx context.Context, hosts []*hostAcc, workers int, fn func(*hostAcc)) {
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, h := range hosts {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			fn(h)
		}()
	}
	wg.Wait()
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
