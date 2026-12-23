package netscan

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/webui"
)

func TestUsableCertName(t *testing.T) {
	for name, want := range map[string]bool{
		"nas.silva.home":           true,
		"pve.lan":                  true,
		"camera-1.home.arpa":       false, // a reverse-DNS zone, not a name
		"nas.local":                true,
		"*.local":                  false,
		"*.silva.home":             false,
		"localhost":                false,
		"localhost.localdomain":    false,
		"synology":                 false, // one label: a vendor default more often than not
		"192.168.1.10":             false,
		"fritz.box":                false,
		"router.asus.com":          false,
		"abc.plex.direct":          false,
		"www.example.com":          false,
		"0123456789abcdef0123.lan": false, // a serial or machine id
		"nas silva":                false,
		"":                         false,
	} {
		if got := usableCertName(name); got != want {
			t.Errorf("usableCertName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestCertHostname(t *testing.T) {
	web := []webui.Service{
		{Port: 80},
		{Port: 443, Cert: &webui.Cert{SubjectCN: "localhost", DNSNames: []string{"*.home", "NAS.Silva.Home."}}},
		{Port: 8443, Cert: &webui.Cert{SubjectCN: "other.silva.home"}},
	}
	if got := certHostname(web); got != "nas.silva.home" {
		t.Errorf("certHostname = %q", got)
	}
	if got := certHostname([]webui.Service{{Cert: &webui.Cert{SubjectCN: "localhost", IssuerCN: "nas.silva.home"}}}); got != "" {
		t.Errorf("the issuer names no device: %q", got)
	}
}

// selfSigned makes a self-signed certificate (issuer = subject) for cn.
func selfSigned(t *testing.T, cn, org string, names ...string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: cn, Organization: []string{org}}, DNSNames: names,
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:   time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// TestCollectReadsCertificates: the HTTPS interface's certificate is kept
// with the web service, and names a host that has no other name.
func TestCollectReadsCertificates(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<title>Login</title>"))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{selfSigned(t, "nas.silva.home", "Synology Inc.", "nas.silva.home")}}
	srv.StartTLS()
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	s := &Integration{
		ARPPath: "testdata/arp", RoutePath: "testdata/route",
		Ports: []int{port}, PortTimeout: 500 * time.Millisecond, SettleTime: 10 * time.Millisecond,
		NoMulticast: true, NoPing: true, SNMPTimeout: 100 * time.Millisecond,
		Locals: func() []localNet { return nil },
	}
	devices, err := s.Collect(context.Background(), integration.Config{
		"subnets": "127.0.0.0/30", "snmp": false, "dns": false, "netbios": false,
		"dhcp": false, "dhcp_check": false, "dns_check": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || len(devices[0].Hosts) == 0 || devices[0].Hosts[0].IP != "127.0.0.1" {
		t.Fatalf("devices = %s", dump(devices))
	}
	h := devices[0].Hosts[0]
	if len(h.Web) != 1 || h.Web[0].Cert == nil {
		t.Fatalf("web = %s", dump(h.Web))
	}
	c := h.Web[0].Cert
	if model.Deref(c.SubjectCn) != "nas.silva.home" || model.Deref(c.IssuerOrg) != "Synology Inc." ||
		len(c.DnsNames) != 1 || c.DnsNames[0] != "nas.silva.home" {
		t.Errorf("cert = %s", dump(c))
	}
	if len(h.Hostnames) != 1 || h.Hostnames[0] != "nas.silva.home" {
		t.Errorf("hostnames = %v, want the certificate's name as the only one", h.Hostnames)
	}
}
