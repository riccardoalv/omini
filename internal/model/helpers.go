package model

import (
	"strings"
)

// NormMAC normalizes a textual MAC (aa-bb-cc-dd-ee-ff, aabb.ccdd.eeff,
// AABBCCDDEEFF...) to aa:bb:cc:dd:ee:ff. It returns "" if s is not a MAC.
// Use MACFromBytes for raw 6-byte values.
func NormMAC(s string) MACAddress {
	var hex strings.Builder
	for _, c := range strings.ToLower(s) {
		switch {
		case (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'):
			hex.WriteRune(c)
		case c == ':' || c == '-' || c == '.' || c == ' ':
		default:
			return "" // not a MAC (e.g. a hostname)
		}
	}
	h := hex.String()
	if len(h) != 12 {
		return ""
	}
	return MACAddress(h[0:2] + ":" + h[2:4] + ":" + h[4:6] + ":" + h[6:8] + ":" + h[8:10] + ":" + h[10:12])
}

// MACFromBytes formats 6 raw bytes as a MAC. It returns "" for other lengths
// and for the all-zero MAC.
func MACFromBytes(b []byte) MACAddress {
	if len(b) != 6 {
		return ""
	}
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 17)
	zero := true
	for i, x := range b {
		if i > 0 {
			out = append(out, ':')
		}
		if x != 0 {
			zero = false
		}
		out = append(out, digits[x>>4], digits[x&0x0f])
	}
	if zero {
		return ""
	}
	return MACAddress(out)
}

// IsGroup reports whether the MAC is a multicast/broadcast address.
func (m MACAddress) IsGroup() bool {
	if len(m) < 2 {
		return false
	}
	switch m[1] {
	case '1', '3', '5', '7', '9', 'b', 'd', 'f':
		return true
	}
	return false
}

// IsVirtualRouter reports whether the MAC is a VRRP/CARP virtual router's
// (00:00:5e:00:01:xx for IPv4, 00:00:5e:00:02:xx for IPv6): the address of a
// router pair's shared gateway, not a device of its own.
func (m MACAddress) IsVirtualRouter() bool {
	return strings.HasPrefix(string(m), "00:00:5e:00:01:") || strings.HasPrefix(string(m), "00:00:5e:00:02:")
}

// IsRandomized reports whether the MAC has the locally administered bit set,
// which is what phones use for private/randomized addresses.
func (m MACAddress) IsRandomized() bool {
	if len(m) < 2 {
		return false
	}
	second := m[1]
	return second == '2' || second == '6' || second == 'a' || second == 'e'
}

// Ptr returns a pointer to v. Handy for the optional fields of generated types.
func Ptr[T any](v T) *T { return &v }

// Deref returns *p, or the zero value when p is nil.
func Deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// Unresolved is true for a neighbor entry whose host did not answer (failed,
// incomplete): it maps no address to a MAC, so readers skip it.
func (a ArpEntry) Unresolved() bool {
	switch Deref(a.State) {
	case ArpEntryStateFailed, ArpEntryStateIncomplete:
		return true
	}
	return false
}

// ClusterName is true for a name inside a Kubernetes cluster's DNS: the
// default cluster.local domain, or a service or pod name of any cluster
// domain (<name>.<namespace>.svc.<domain>, <ip>.<namespace>.pod.<domain>).
// A DNS server running in a cluster (AdGuard Home in a pod) answers reverse
// lookups of LAN addresses with such names: they name a pod or a service,
// never the device on the network, so they never name a node.
func ClusterName(name string) bool {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if name == "cluster.local" || strings.HasSuffix(name, ".cluster.local") {
		return true
	}
	labels := strings.Split(name, ".")
	// svc or pod after at least a name and a namespace, before the domain.
	for i := 2; i < len(labels)-1; i++ {
		if labels[i] == "svc" || labels[i] == "pod" {
			return true
		}
	}
	return false
}
