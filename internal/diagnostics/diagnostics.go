// Package diagnostics builds the file a tester attaches to a bug report: what
// Omini collected and drew, anonymized so it can be shared in public. MACs
// keep their vendor part, private IPv4 addresses stay (the networks' shape is
// what a bug needs), public addresses and names become stable placeholders,
// and secrets, configuration backups and integration settings are left out.
//
// Names are anonymized by value, not by field: every sensitive value found
// anywhere in the data (a name, an SSID, a host name, a serial, a MAC also
// written as 12 hex digits, a private image...) is replaced wherever it
// appears, inside any string (a Wi-Fi port "<ssid> · 2.4 GHz", a host name
// "Sonos-<mac>", a node ID, a map key), by the same placeholder.
package diagnostics

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/riccardoalv/omini/internal/logbuf"
)

// mode is the pass the anonymizer is in: the data is walked twice to learn
// the sensitive values, then once more to replace them.
type mode int

const (
	rewrite       mode = iota // replace what is known (the last pass)
	collectNames              // learn the names, SSIDs, host names, MACs...
	collectIfaces             // learn the interface names that are not generic
)

// Anonymizer replaces what identifies a network or a person, the same value
// always by the same placeholder, so the bundle stays consistent.
type Anonymizer struct {
	macs   map[string]string
	ips    map[netip.Addr]netip.Addr
	known  map[string]string // ASCII-lowercased sensitive value → placeholder
	words  map[string]bool   // known values matched only as whole words
	counts map[string]int    // placeholders given, per kind
	public map[string]bool   // ASCII-lowercased values that identify nobody (vendors, models, enums)
	sites  map[[6]byte]uint16
	iids   map[uint64]uint64
	n4     uint32 // public IPv4 addresses given so far
	n6     [2]uint16
	mode   mode
	index  map[byte][]string // known values by first byte, longest first
}

func NewAnonymizer() *Anonymizer {
	return &Anonymizer{
		macs: map[string]string{}, ips: map[netip.Addr]netip.Addr{}, known: map[string]string{},
		words: map[string]bool{}, counts: map[string]int{}, public: map[string]bool{},
		sites: map[[6]byte]uint16{}, iids: map[uint64]uint64{},
	}
}

// dropped keys never reach the bundle.
var dropped = map[string]bool{
	"password": true, "secret": true, "token": true, "community": true, "psk": true,
	"content": true, // configuration backups
	"note":    true, // the user's notes about devices (names, passwords)
	"config":  true, // integration settings (hosts, users)
	"layout":  true,
	"people":  true, // the people and their names (device owners)
	"person":  true,
}

// named keys hold names people choose: a device's, a network's, a port's.
var named = map[string]bool{
	"label": true, "hostname": true, "hostnames": true, "name": true, "ssid": true, "description": true,
	"serial": true, "remote_name": true, "domain": true, "dns_domain": true, "titles": true,
	"user": true, "username": true, "comment": true, "location": true, "contact": true,
	"sys_name": true, "author": true, "port_labels": true, "fqdn": true, "title": true,
	"mount": true, "sensor": true, // may carry the owner's names (/mnt/ricardo-photos)
	"owner_name": true, "owner": true, // a device owner's name
	// A web interface's certificate: made for the owner's names and domain,
	// often issued by the owner's own authority ("Silva Home CA").
	"subject_cn": true, "issuer_cn": true, "issuer_org": true,
}

// dnsKeys hold DNS names: their first label and their domain are names too.
var dnsKeys = map[string]bool{
	"hostname": true, "hostnames": true, "fqdn": true, "domain": true, "dns_domain": true,
	"dns_names": true, // a certificate's alternative names
}

// maybeDNS are named keys whose value is often a DNS name (a certificate's
// common names): anonymized as one when it looks like one.
var maybeDNS = map[string]bool{"subject_cn": true, "issuer_cn": true}

// publicKeys hold what identifies nobody and a bug needs: vendors, models,
// types and enum values. They are kept as they are, and a name equal to one
// of them is not a secret (a device labelled "Sony").
var publicKeys = map[string]bool{
	"vendor": true, "model": true, "manufacturer": true, "os": true, "brand": true, "product": true,
	"type": true, "role": true, "kind": true, "severity": true, "band": true, "icon": true,
	"security": true, "protocol": true, "format": true, "duplex": true, "media": true, "state": true,
	"status": true, "changes": true, "capabilities": true, "fs_type": true,
	"hardware": true, "device_types": true, // ONVIF: the model and the device's types
}

// ifaceKeys hold interface and port names (ether1, wlan0, "<ssid> · 5 GHz").
var ifaceKeys = map[string]bool{
	"interface": true, "port": true, "source_port": true, "target_port": true, "local_port": true,
	"remote_port": true, "iface": true, "radio": true, "members": true,
}

// ifaceMaps are maps keyed by interface or port names.
var ifaceMaps = map[string]bool{"traffic": true, "protected": true, "port_labels": true}

// safeParams are the alert parameters that never hold a name someone chose:
// ports, services, addresses (anonymized as text), times, versions. Every
// other string parameter (the device, its parent, an access point, a
// gateway, a sensor, a mount point...) becomes a placeholder, so a rule that
// adds a parameter cannot leak a name.
var safeParams = map[string]bool{
	"iface": true, "port": true, "lag": true, "service": true, "type": true, "network": true,
	"ip": true, "mac": true, "error": true, "at": true, "first_seen": true, "limits": true,
	"current": true, "latest": true,
}

// kept are the parents whose "name" is a port or interface name (igc0,
// ether1, Port 3), which a bug needs and which says nothing about the owner
// unless it is not generic (wg-<server>).
var kept = map[string]bool{"interfaces": true, "ports": true, "members": true, "lag": true, "vlans": true, "radios": true}

// versions look like IPv4 addresses (1.0.2.15) and stay as they are.
var versions = map[string]bool{"version": true, "os_version": true, "firmware": true, "latest": true, "current": true}

var (
	macRe   = regexp.MustCompile(`(?i)\b[0-9a-f]{2}(?:[:-][0-9a-f]{2}){5}\b`)
	ipv4Re  = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	ipv6Re  = regexp.MustCompile(`(?i)\b[0-9a-f]{0,4}(?::[0-9a-f]{0,4}){2,7}`) // also a network: 2001:db8:1::, …::/64
	devRe   = regexp.MustCompile(`^dev:(\d+):(.+)$`)                           // nodes keyed by an integration's own key
	dnsRe   = regexp.MustCompile(`(?i)^[a-z0-9_-]+(?:\.[a-z0-9_-]+)+\.?$`)
	placeRe = regexp.MustCompile(`\b(?:name|iface|image|stack)-\d+\b`)
	// genericToken is a word of a generic interface name: ether1, wlan0,
	// enp3s0, sfp-sfpplus1, br-lan, docker0, vlan10, Gi1/0/1, "2.4 GHz"...
	genericToken = regexp.MustCompile(`(?i)^(?:` +
		`eth|ether|ethernet|en|enp|eno|ens|enx|wlan|wl|wlp|wlx|ath|ra|rai|rax|apcli|wifi|wi|fi|radio|ssid|` +
		`br|bridge|virbr|docker|veth|cni|flannel|cali|vxlan|tun|tap|utun|wg|wireguard|tailscale|zt|` +
		`ovpn|ovpns|ovpnc|ipsec|gre|gif|enc|ppp|pppoe|l2tp|pptp|lo|loopback|vlan|bond|lag|lagg|team|` +
		`sfp|sfpplus|qsfp|qsfpplus|combo|ge|xe|et|te|gi|fa|gigabitethernet|tengigabitethernet|fastethernet|` +
		`port|lan|wan|opt|igb|igc|em|re|ix|ixl|ixgbe|vmx|vtnet|bge|mlx|mvneta|cpsw|switch|sw|cpu|` +
		`mgmt|management|guest|uplink|downlink|trunk|wireless|wired|ghz|mhz|lte|wwan|usb|dsl|vdsl|adsl|` +
		`ptm|atm|gpon|pon|veip|bat|mesh|wds|sta|ap|vap|phy|ifb|dummy|sit|vti|xfrm|tunnel|dmz|carp|` +
		`pflog|pfsync|ovs|internal|external|default|iot|main` +
		`)\d*(?:[a-z]\d+)*$|^(?:wlx|enx|veth|zt|br)?[0-9a-f]{8,}$|^\d+$|^[a-z]$`)
)

// stopwords are generic words that are no secret as names ("Router", "TV")
// and would wreck the file if replaced everywhere (node IDs "mac:...", "ip:...").
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`dev mac ip ips wan lan seg ap router switch firewall gateway modem nas tv
		printer phone server host client device unknown unmanaged wifi guest default home local localhost
		localdomain lan internet camera laptop desktop pc tablet speaker console iot vpn dns dhcp ntp admin
		root user test network bridge office main primary secondary mesh extender repeater controller hub
		ont onu olt box arpa fritz wlan uplink web app api db none null true false auto up down`) {
		stopwords[w] = true
	}
}

// Value anonymizes any JSON-encodable value.
func (a *Anonymizer) Value(v any) (any, error) {
	data, err := toAny(v)
	if err != nil {
		return nil, err
	}
	a.collectPublic(data, "")
	for _, m := range []mode{collectNames, collectIfaces} {
		a.mode = m
		a.walk(data, "", "")
	}
	a.mode = rewrite
	return a.walk(data, "", ""), nil
}

func toAny(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	return out, json.Unmarshal(raw, &out)
}

// collectPublic learns the values that identify nobody (see publicKeys), and
// the names of the public images (a container called "grafana").
func (a *Anonymizer) collectPublic(v any, key string) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if !dropped[strings.ToLower(k)] {
				a.collectPublic(x, k)
			}
		}
	case []any:
		for _, x := range t {
			a.collectPublic(x, key)
		}
	case string:
		switch {
		case publicKeys[key]:
			a.public[lower(t)] = true
		case key == "image" && publicImage(t):
			repo, _ := splitImage(t)
			for p := range strings.SplitSeq(repo, "/") {
				a.public[lower(p)] = true
			}
		}
	}
}

func (a *Anonymizer) walk(v any, key, parent string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			if dropped[strings.ToLower(k)] {
				continue
			}
			nk := a.addrs(k) // a field name: only addresses are replaced
			if ifaceMaps[key] {
				nk = a.iface(k)
			}
			if key == "port_labels" { // the user's port descriptions: keys are ports, values are names
				out[nk] = a.walk(x, "label", key)
				continue
			}
			out[nk] = a.walk(x, k, key)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = a.walk(x, key, parent)
		}
		return out
	case string:
		return a.String(t, key, parent)
	default:
		return v
	}
}

// String anonymizes one value found under key (inside parent).
func (a *Anonymizer) String(s, key, parent string) string {
	if s == "" || publicKeys[key] {
		return s
	}
	switch {
	case ifaceKeys[key] || key == "name" && kept[parent] && parent != "vlans":
		return a.iface(s)
	case key == "image":
		if publicImage(s) {
			return s
		}
		repo, _ := splitImage(s)
		a.placeholder(repo, "image")
		return a.Text(s)
	case key == "stack":
		return a.placeholder(s, "stack")
	case dnsKeys[key] || (key == "name" || maybeDNS[key]) && dnsRe.MatchString(s):
		return a.dnsName(s)
	case named[key] && (key != "name" || !kept[parent]) || key == "rule" && parent == "paused": // a firewall rule's name
		return a.Name(s)
	case versions[key]:
		return a.replaceKnown(s)
	case key == "url" || key == "xaddrs": // xaddrs: an ONVIF device's service addresses
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			if _, err := netip.ParseAddr(u.Hostname()); err != nil {
				u.Host = strings.Replace(u.Host, u.Hostname(), a.dnsName(u.Hostname()), 1)
			}
			u.User = nil
			return a.Text(u.String())
		}
	case key == "reasons": // the evidence behind a guess: "hostname:living-room-tv", "cert:nas.silva.home"
		if kind, v, ok := strings.Cut(s, ":"); ok && (kind == "hostname" || kind == "title" || kind == "cert" || kind == "onvif") {
			return kind + ":" + a.dnsName(v)
		}
	case key == "key" && parent == "device":
		return a.deviceKey(s)
	}
	if m := devRe.FindStringSubmatch(s); m != nil && !macRe.MatchString(s) {
		return "dev:" + m[1] + ":" + a.deviceKey(m[2])
	}
	return a.Text(s)
}

// Text replaces the known names, the MACs and the addresses inside free text
// (errors, alert parameters, node IDs).
func (a *Anonymizer) Text(s string) string {
	return a.addrs(a.replaceKnown(s))
}

// addrs replaces the MACs and addresses in s.
func (a *Anonymizer) addrs(s string) string {
	s = macRe.ReplaceAllStringFunc(s, a.MAC)
	s = ipv4Re.ReplaceAllStringFunc(s, a.ip)
	return ipv6Re.ReplaceAllStringFunc(s, a.ip)
}

// Name is a stable placeholder for a name. A generic name ("Router", a
// vendor, "Guest") is no secret and stays.
func (a *Anonymizer) Name(s string) string { return a.placeholder(s, "name") }

// placeholder gives s a placeholder of its kind (name-1, iface-2...), the
// one it already has if it has one, and remembers it so s is replaced
// wherever it appears.
func (a *Anonymizer) placeholder(s, kind string) string {
	k := lower(s)
	if p, ok := a.known[k]; ok {
		return p
	}
	if !a.sensitive(s) {
		return a.Text(s)
	}
	a.counts[kind]++
	p := fmt.Sprintf("%s-%d", kind, a.counts[kind])
	a.remember(k, p, len(k) < 5)
	return p
}

func (a *Anonymizer) remember(k, p string, word bool) {
	if _, ok := a.known[k]; ok {
		return
	}
	a.known[k] = p
	if word {
		a.words[k] = true
	}
	a.index = nil
}

// sensitive tells whether s may identify someone: not too short, not a
// number, an address or a MAC (those have their own placeholders), not a
// public value and not made of generic words only.
func (a *Anonymizer) sensitive(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 3 || !strings.ContainsFunc(s, unicode.IsLetter) || a.public[lower(s)] || macRe.FindString(s) == s {
		return false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return false
	}
	if _, err := netip.ParsePrefix(s); err == nil {
		return false
	}
	return !a.generic(s)
}

// generic tells whether every word of s is generic: an interface name
// (ether1, wlan0, Port 3), a number, a placeholder, a vendor or model, or a
// common word ("Guest", "Router").
func (a *Anonymizer) generic(s string) bool {
	s = placeRe.ReplaceAllString(s, " ")
	for _, t := range strings.FieldsFunc(s, func(r rune) bool { return !isWord(r) }) {
		l := lower(t)
		if !genericToken.MatchString(t) && !stopwords[l] && !a.public[l] {
			return false
		}
	}
	return true
}

// iface anonymizes an interface or port name: a generic one (ether1, wlan0,
// "<ssid> · 2.4 GHz" once the SSID is replaced) stays, any other
// (wg-<server>) becomes a placeholder.
func (a *Anonymizer) iface(s string) string {
	if a.mode == collectIfaces && !a.generic(a.Text(s)) {
		a.placeholder(s, "iface")
	}
	return a.Text(s)
}

// dnsName anonymizes a DNS name: the whole name, its first label
// (ricardos-macbook) and its domain (silva.home, not a generic .local or
// .lan) are each remembered, so they are replaced wherever they appear.
func (a *Anonymizer) dnsName(s string) string {
	labels := strings.Split(strings.TrimSuffix(s, "."), ".")
	if len(labels) > 1 {
		a.Name(labels[0])
		for i := len(labels) - 2; i >= 1; i-- {
			if d := strings.Join(labels[i:], "."); a.sensitive(d) {
				a.Name(d)
				break
			}
		}
	}
	return a.Name(s)
}

// replaceKnown replaces every known value inside s, ignoring ASCII case, the
// longest first; short values only as whole words.
func (a *Anonymizer) replaceKnown(s string) string {
	if len(a.known) == 0 || s == "" {
		return s
	}
	if a.index == nil {
		a.index = map[byte][]string{}
		for k := range a.known {
			a.index[k[0]] = append(a.index[k[0]], k)
		}
		for _, ks := range a.index {
			slices.SortFunc(ks, func(x, y string) int {
				if len(x) != len(y) {
					return len(y) - len(x)
				}
				return strings.Compare(x, y)
			})
		}
	}
	l := lower(s)
	var b strings.Builder
	last := 0
	for i := 0; i < len(l); {
		end := -1
		for _, k := range a.index[l[i]] {
			if strings.HasPrefix(l[i:], k) && (!a.words[k] || wordAt(l, i, i+len(k))) {
				end = i + len(k)
				b.WriteString(s[last:i])
				b.WriteString(a.known[k])
				last = end
				break
			}
		}
		if end < 0 {
			i++
		} else {
			i = end
		}
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// MAC keeps the vendor part (the first three bytes) of a universal MAC and
// replaces the rest; a locally administered (random) MAC is replaced whole.
// The MAC written as 12 hex digits (Sonos-<mac>) and its last 6 (PS5-<6
// hex>) are replaced too, wherever they appear.
func (a *Anonymizer) MAC(s string) string {
	norm := strings.ToLower(strings.ReplaceAll(s, "-", ":"))
	if p, ok := a.macs[norm]; ok {
		return p
	}
	n := len(a.macs) + 1
	tail := fmt.Sprintf("%02x:%02x:%02x", n>>16&0xff, n>>8&0xff, n&0xff)
	var b byte
	_, _ = fmt.Sscanf(norm[:2], "%02x", &b)
	p := norm[:8] + ":" + tail
	if b&0x02 != 0 {
		p = "02:00:00:" + tail
	}
	a.macs[norm] = p
	hex, ph := strings.ReplaceAll(norm, ":", ""), strings.ReplaceAll(p, ":", "")
	a.remember(hex, ph, false)
	if t := hex[6:]; t != "000000" && t != "ffffff" {
		a.remember(t, ph[6:], true)
	}
	return p
}

// ip keeps private, loopback and special IPv4 addresses (they show how the
// network is laid out); public IPv4 and every IPv6 address (they may carry a
// MAC or the provider's prefix) become documentation addresses.
func (a *Anonymizer) ip(s string) string {
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return s
	}
	if addr.Is4() && (addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() ||
		addr.IsMulticast() || addr == netip.AddrFrom4([4]byte{255, 255, 255, 255})) {
		return s
	}
	if addr.Is6() {
		if addr.IsLoopback() || addr.IsUnspecified() || addr.IsMulticast() || addr.Is4In6() {
			return s
		}
		return a.ip6(addr).String()
	}
	if p, ok := a.ips[addr]; ok {
		return p.String()
	}
	a.n4++
	p := netip.AddrFrom4([4]byte{203, 0, byte(113 + a.n4/254%3), byte(1 + a.n4%254)}) // TEST-NET-3 and around
	a.ips[addr] = p
	return p.String()
}

// ip6 maps an IPv6 address part by part, so a host and its network still
// line up: the site prefix (the first 48 bits, the provider's) becomes
// 2001:db8:N (fd00:0:N for a ULA; a link-local fe80:: stays), the subnet ID
// stays, and an interface ID that may carry a MAC or be random becomes
// a000::N (a small one, ::1 or ::10, and a network's zero stay).
func (a *Anonymizer) ip6(addr netip.Addr) netip.Addr {
	b := addr.As16()
	var out [16]byte
	if addr.IsLinkLocalUnicast() {
		copy(out[:8], b[:8])
	} else {
		site := [6]byte(b[:6])
		ula := 0
		if addr.IsPrivate() {
			ula = 1
		}
		n, ok := a.sites[site]
		if !ok {
			a.n6[ula]++
			n = a.n6[ula]
			a.sites[site] = n
		}
		if ula == 1 {
			out[0] = 0xfd
		} else {
			out[0], out[1], out[2], out[3] = 0x20, 0x01, 0x0d, 0xb8
		}
		binary.BigEndian.PutUint16(out[4:], n)
		copy(out[6:8], b[6:8])
	}
	iid := binary.BigEndian.Uint64(b[8:])
	if iid > 0xffff {
		p, ok := a.iids[iid]
		if !ok {
			p = 0xa000<<48 | uint64(len(a.iids)+1)
			a.iids[iid] = p
		}
		iid = p
	}
	binary.BigEndian.PutUint64(out[8:], iid)
	return netip.AddrFrom16(out)
}

// deviceKey anonymizes a device's key: its MAC or address, or a name the
// integration knows it by (a serial, a hostname).
func (a *Anonymizer) deviceKey(s string) string {
	if _, err := netip.ParseAddr(s); err == nil || macRe.MatchString(s) {
		return a.Text(s)
	}
	return a.Name(s)
}

// publicImage tells whether a container image is a public one from Docker
// Hub (nginx:1.27, grafana/grafana): no registry host. An image from any
// other registry (host:5000/..., ghcr.io/<owner>/...) may name the owner.
func publicImage(s string) bool {
	repo, _ := splitImage(s)
	first, _, ok := strings.Cut(repo, "/")
	if !ok {
		return true
	}
	if first == "docker.io" || first == "registry-1.docker.io" || first == "index.docker.io" {
		return true
	}
	return !strings.ContainsAny(first, ".:") && first != "localhost"
}

// splitImage splits an image into its repository and its tag or digest
// (host:5000/app:1.2 → host:5000/app, :1.2).
func splitImage(s string) (repo, tag string) {
	if i := strings.Index(s, "@"); i >= 0 {
		s, tag = s[:i], s[i:]
	}
	if i := strings.LastIndex(s, ":"); i > strings.LastIndex(s, "/") {
		return s[:i], s[i:] + tag
	}
	return s, tag
}

// lower lowercases ASCII letters only, so the length stays the same.
func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// wordAt tells whether s[i:end] is a whole word: no letter or digit right
// before or after it.
func wordAt(s string, i, end int) bool {
	if r, _ := utf8.DecodeLastRuneInString(s[:i]); i > 0 && isWord(r) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[end:])
	return end == len(s) || !isWord(r)
}

// Integration is an integration as the bundle shows it: no name, no settings.
type Integration struct {
	ID      int64  `json:"id"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
	// Plugin is the plugin's version, for plugin integrations.
	Plugin string `json:"plugin,omitempty"`
	Status any    `json:"status,omitempty"`
}

// Alert is an open alert without its key (it may hold an integration's own
// names).
type Alert struct {
	Rule     string         `json:"rule"`
	Severity string         `json:"severity"`
	NodeID   string         `json:"node_id,omitempty"`
	Params   map[string]any `json:"params,omitempty"`
}

// Input is what the bundle is made of.
type Input struct {
	Version      string
	GeneratedAt  string
	Integrations []Integration
	Alerts       []Alert
	Round        any
	Topology     any // the map: nodes (with what each integration reported) and links
	// Log is Omini's recent log (logbuf), newest first; DEBUG lines are left out.
	Log []logbuf.Entry
	// PluginSandbox is whether plugins run in their sandbox (sandbox.Status).
	PluginSandbox any
}

// Summary says what the file hides; the UI and docs say the same.
const Summary = "MACs keep their vendor part; public and IPv6 addresses (prefixes too), names, SSIDs, serials, " +
	"host names found by the scan, names on certificates, interface names that are not generic and private " +
	"container images are placeholders, the same one wherever the value appears (inside labels, ports, IDs, " +
	"host names; a MAC also as 12 or 6 hex digits); private IPv4 addresses stay. Passwords, integration " +
	"settings and configuration backups are left out. Omini's recent log (INFO and up) is included with the " +
	"same placeholders."

// Bundle is the anonymized file.
func Bundle(in Input) (map[string]any, error) {
	a := NewAnonymizer()
	integrations, err := toAny(in.Integrations)
	if err != nil {
		return nil, err
	}
	topo, err := toAny(in.Topology)
	if err != nil {
		return nil, err
	}
	params := make([]any, len(in.Alerts))
	for i, al := range in.Alerts {
		if params[i], err = toAny(al.Params); err != nil {
			return nil, err
		}
	}
	a.collectPublic(integrations, "")
	a.collectPublic(topo, "")
	pass := func() (any, []any, any) {
		alerts := make([]any, 0, len(in.Alerts))
		for i, al := range in.Alerts {
			alerts = append(alerts, a.alert(al, params[i]))
		}
		return a.walk(integrations, "", ""), alerts, a.walk(topo, "", "")
	}
	for _, m := range []mode{collectNames, collectIfaces} {
		a.mode = m
		pass()
	}
	a.mode = rewrite
	ints, alerts, t := pass()
	return map[string]any{
		"log":            a.log(in.Log),
		"omini_version":  in.Version,
		"generated_at":   in.GeneratedAt,
		"anonymized":     Summary,
		"integrations":   ints,
		"alerts":         alerts,
		"round":          in.Round,
		"topology":       t,
		"plugin_sandbox": in.PluginSandbox,
	}, nil
}

// log anonymizes the log lines: the message as free text, each value as
// the same key would be elsewhere in the file (a "name" is a placeholder).
func (a *Anonymizer) log(entries []logbuf.Entry) []map[string]any {
	out := []map[string]any{}
	for _, e := range entries {
		if e.Level == slog.LevelDebug.String() {
			continue
		}
		line := map[string]any{"time": e.Time, "level": e.Level, "component": e.Component, "message": a.Text(e.Message)}
		if len(e.Attrs) > 0 {
			attrs := make(map[string]string, len(e.Attrs))
			for _, at := range e.Attrs {
				key := at.Key[strings.LastIndexByte(at.Key, '.')+1:]
				attrs[at.Key] = a.String(at.Value, key, "log")
			}
			line["attrs"] = attrs
		}
		out = append(out, line)
	}
	return out
}

// alert anonymizes an alert (params: its parameters as JSON data): its
// string parameters become placeholders unless they are known to be safe
// (see safeParams).
func (a *Anonymizer) alert(al Alert, params any) map[string]any {
	out := map[string]any{"rule": al.Rule, "severity": al.Severity}
	if al.NodeID != "" {
		out["node_id"] = a.String(al.NodeID, "node_id", "")
	}
	in, _ := params.(map[string]any)
	if len(in) == 0 {
		return out
	}
	ps := make(map[string]any, len(in))
	for k, v := range in {
		s, ok := v.(string)
		switch {
		case ok && (k == "iface" || k == "port" || k == "lag"):
			ps[k] = a.iface(s)
		case ok && (s == "" || safeParams[k]):
			ps[k] = a.Text(s)
		case ok:
			ps[k] = a.Name(s)
		default:
			ps[k] = a.walk(v, k, "params")
		}
	}
	out["params"] = ps
	return out
}
