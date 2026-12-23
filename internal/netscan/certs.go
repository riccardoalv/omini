package netscan

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/webui"
)

// certModel is the names of a web interface's certificate, as evidence.
func certModel(c *webui.Cert) *model.TlsCertificate {
	if c == nil {
		return nil
	}
	opt := func(s string) *string {
		if s == "" {
			return nil
		}
		return model.Ptr(s)
	}
	return &model.TlsCertificate{
		SubjectCn: opt(c.SubjectCN), DnsNames: slices.Clone(c.DNSNames),
		IssuerCn: opt(c.IssuerCN), IssuerOrg: opt(c.IssuerOrg),
	}
}

// realName reports whether a host name names the device (not a reverse-DNS
// placeholder or an address).
func realName(n string) bool {
	if n == "" || strings.HasSuffix(strings.ToLower(n), ".arpa") {
		return false
	}
	_, err := netip.ParseAddr(n)
	return err != nil
}

// certHostname is the first name a web interface's certificate was made for
// that can name the device: its subject, then its alternative names. It is
// only a hint, used when the host has no other name.
func certHostname(web []webui.Service) string {
	for _, svc := range web {
		if svc.Cert == nil {
			continue
		}
		for _, n := range append([]string{svc.Cert.SubjectCN}, svc.Cert.DNSNames...) {
			if n = strings.TrimSuffix(strings.ToLower(n), "."); usableCertName(n) {
				return n
			}
		}
	}
	return ""
}

// dnsNameRe is a full DNS name: two labels at least, no wildcard.
var dnsNameRe = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// genericCertNames are the names devices put on their certificates out of
// the box, the same on every unit: they name no device.
var genericCertNames = []string{
	"localhost.localdomain", "example.com", "www.example.com", "example.org", "example.net",
	"fritz.box", "myfritz.net", "router.asus.com", "routerlogin.net", "www.routerlogin.net",
	"routerlogin.com", "tplinkwifi.net", "tplinklogin.net", "tplinkrepeater.net", "tplinkap.net",
	"unifi.local", "unifi.ui.com", "setup.ui.com", "ui.com", "openwrt.lan", "pfsense.localdomain",
	"opnsense.localdomain", "synology.com", "find.synology.com", "router.synology.com",
}

// genericCertSuffixes end names that are not the device's own: shared
// wildcard domains of a vendor's service, reserved test domains.
var genericCertSuffixes = []string{
	".localhost", ".invalid", ".example", ".test", ".plex.direct", ".myfritz.net", ".ui.com",
}

// usableCertName reports whether a certificate name can name the device: a
// full DNS name (not "localhost", an address, a wildcard such as "*.local",
// a vendor's default, or a hex identifier).
func usableCertName(n string) bool {
	if !dnsNameRe.MatchString(n) || !realName(n) || slices.Contains(genericCertNames, n) {
		return false
	}
	for _, s := range genericCertSuffixes {
		if strings.HasSuffix(n, s) {
			return false
		}
	}
	first, _, _ := strings.Cut(n, ".")
	return first != "localhost" && first != "www" && !hexIdentifier(first)
}

// hexIdentifier reports whether s is a long hex/UUID string (a serial
// number or machine id) rather than a name.
func hexIdentifier(s string) bool {
	s = strings.ReplaceAll(s, "-", "")
	if len(s) < 16 {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return (r < '0' || r > '9') && (r < 'a' || r > 'f') })
}
