package webui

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
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// issue makes a certificate for cn and names, signed by a certificate
// authority of issuerOrg (as a NAS's own authority would).
func issue(t *testing.T, cn string, names []string, issuerOrg, issuerCN string) tls.Certificate {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: issuerCN, Organization: []string{issuerOrg}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ = x509.ParseCertificate(caDER)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: cn}, DNSNames: names,
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:   time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der, caDER}, PrivateKey: key}
}

func TestCertNames(t *testing.T) {
	c := issue(t, "nas.silva.home", []string{"nas.silva.home", "nas", "nas.silva.home", "*.silva.home"}, "Synology Inc.", "Synology Inc. CA")
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	got := CertNames(leaf)
	want := &Cert{
		SubjectCN: "nas.silva.home", DNSNames: []string{"nas.silva.home", "nas", "*.silva.home"},
		IssuerCN: "Synology Inc. CA", IssuerOrg: "Synology Inc.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CertNames = %+v, want %+v", got, want)
	}
	if CertNames(nil) != nil || CertNames(&x509.Certificate{}) != nil {
		t.Error("a certificate without names gives no evidence")
	}
}

// TestCertNamesAreCapped: a device chooses what its certificate says.
func TestCertNamesAreCapped(t *testing.T) {
	var names []string
	for i := range 100 {
		names = append(names, "host"+strings.Repeat("x", i)+".lan")
	}
	got := CertNames(&x509.Certificate{
		Subject: pkix.Name{CommonName: strings.Repeat("a", 1000)}, DNSNames: names,
	})
	if len(got.DNSNames) != maxCertNames || len(got.SubjectCN) != maxCertString {
		t.Errorf("kept %d names, a CN of %d bytes", len(got.DNSNames), len(got.SubjectCN))
	}
}

// TestHTTPSInterfaceHasItsCertificate: the certificate is read from the
// connection the title is fetched on.
func TestHTTPSInterfaceHasItsCertificate(t *testing.T) {
	srv := httptest.NewUnstartedServer(page("DiskStation"))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{issue(t, "nas.silva.home", []string{"nas.silva.home"}, "Synology Inc.", "Synology Inc. CA")}}
	srv.StartTLS()
	defer srv.Close()
	plain := httptest.NewServer(page("Router"))
	defer plain.Close()

	got := Titles(context.Background(), "127.0.0.1", []int{port(t, srv), port(t, plain)})
	if len(got) != 2 {
		t.Fatalf("services = %+v", got)
	}
	c := got[0].Cert
	if got[0].Title != "DiskStation" || c == nil || c.SubjectCN != "nas.silva.home" || c.IssuerOrg != "Synology Inc." {
		t.Errorf("HTTPS service = %+v, cert %+v", got[0], c)
	}
	if got[1].Cert != nil {
		t.Errorf("plain HTTP has no certificate: %+v", got[1].Cert)
	}
}

// TestDuplicateKeepsTheCertificate: http://ip:80 and https://ip:443 with the
// same title are one interface, and the certificate is not lost with the
// second.
func TestDuplicateKeepsTheCertificate(t *testing.T) {
	cert := &Cert{SubjectCN: "nas.lan"}
	got := dedupe([]Service{
		{URL: "http://ip:80/", Port: 80, Title: "NAS"},
		{URL: "https://ip:443/", Port: 443, Title: "NAS", Cert: cert},
	})
	if len(got) != 1 || got[0].Port != 80 || got[0].Cert != cert {
		t.Errorf("dedupe = %+v", got)
	}
}
