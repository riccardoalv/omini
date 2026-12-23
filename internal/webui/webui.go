// Package webui detects whether a device has a web interface (router admin
// page, NAS, hypervisor...) so the UI can offer to open it in a new tab.
package webui

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Service is a web interface found on a device.
type Service struct {
	URL   string `json:"url"`
	Port  int    `json:"port"`
	Title string `json:"title,omitempty"` // <title> of the page, when present
	// Cert holds the names on the certificate the interface presented over
	// HTTPS (the network scan keeps them as identification evidence).
	Cert *Cert `json:"-"`
}

// Cert is what a TLS certificate says about its device: the names it was
// made for and who issued it. Only read, never verified.
type Cert struct {
	SubjectCN string
	DNSNames  []string
	IssuerCN  string
	IssuerOrg string
}

// Limits of what is kept from a certificate: a device chooses what it sends.
const (
	maxCertNames  = 16
	maxCertString = 253 // the longest DNS name
)

// CertNames reads the names of a leaf certificate; nil when it has none.
func CertNames(c *x509.Certificate) *Cert {
	if c == nil {
		return nil
	}
	clean := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		if len(s) > maxCertString {
			s = s[:maxCertString]
		}
		return s
	}
	out := &Cert{SubjectCN: clean(c.Subject.CommonName), IssuerCN: clean(c.Issuer.CommonName)}
	if len(c.Issuer.Organization) > 0 {
		out.IssuerOrg = clean(c.Issuer.Organization[0])
	}
	for _, n := range c.DNSNames {
		if n = clean(n); n != "" && !slices.Contains(out.DNSNames, n) && len(out.DNSNames) < maxCertNames {
			out.DNSNames = append(out.DNSNames, n)
		}
	}
	if out.SubjectCN == "" && out.IssuerCN == "" && out.IssuerOrg == "" && len(out.DNSNames) == 0 {
		return nil
	}
	return out
}

// Port is a TCP port to probe and the scheme to try first.
type Port struct {
	Number int
	HTTPS  bool
}

// DefaultPorts are common admin interfaces in homelabs.
var DefaultPorts = []Port{
	{443, true},
	{80, false},
	{8443, true},
	{8080, false},
	{8006, true},  // Proxmox VE
	{5001, true},  // Synology DSM (HTTPS)
	{5000, false}, // Synology DSM
	{8123, false}, // Home Assistant
	{8096, false}, // Jellyfin
	{9443, true},  // Portainer
}

// Prober finds web interfaces and caches the results per IP.
type Prober struct {
	Ports   []Port
	Timeout time.Duration // per port
	TTL     time.Duration // cache lifetime

	client *http.Client
	mu     sync.Mutex
	cache  map[string]cached
	now    func() time.Time
}

type cached struct {
	services []Service
	at       time.Time
}

func New() *Prober {
	p := &Prober{Ports: DefaultPorts, Timeout: 2 * time.Second, TTL: 10 * time.Minute}
	p.init()
	return p
}

// HTTPSHint reports whether a port usually speaks HTTPS (only the first scheme tried).
func HTTPSHint(port int) bool {
	for _, p := range DefaultPorts {
		if p.Number == port {
			return p.HTTPS
		}
	}
	return port == 443 || port == 8443 || port == 9443
}

// Titles probes only the given ports of ip (no cache) and returns what answered HTTP.
func Titles(ctx context.Context, ip string, ports []int) []Service {
	list := make([]Port, 0, len(ports))
	for _, p := range ports {
		list = append(list, Port{Number: p, HTTPS: HTTPSHint(p)})
	}
	p := &Prober{Ports: list, Timeout: 2 * time.Second}
	p.init()
	found, _ := p.Find(ctx, ip)
	return found
}

func (p *Prober) init() {
	if p.client != nil {
		return
	}
	p.cache = map[string]cached{}
	if p.now == nil {
		p.now = time.Now
	}
	p.client = &http.Client{
		Transport: &http.Transport{
			// Home devices almost always use self-signed certificates. Only the
			// page title is read; no credentials or data are ever sent.
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // see above
			DisableKeepAlives: true,
		},
		// Redirects (e.g. to /login) are fine: the interface exists.
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// Find returns the web interfaces of ip, from the cache when fresh.
func (p *Prober) Find(ctx context.Context, ip string) ([]Service, error) {
	if net.ParseIP(ip) == nil {
		return nil, fmt.Errorf("invalid IP %q", ip)
	}
	p.init()
	p.mu.Lock()
	if c, ok := p.cache[ip]; ok && p.now().Sub(c.at) < p.TTL {
		p.mu.Unlock()
		return c.services, nil
	}
	p.mu.Unlock()

	var (
		mu    sync.Mutex
		found []Service
		wg    sync.WaitGroup
	)
	for _, port := range p.Ports {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s, ok := p.probe(ctx, ip, port); ok {
				mu.Lock()
				found = append(found, s)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Keep the order of the configured ports (most typical first).
	order := map[int]int{}
	for i, port := range p.Ports {
		order[port.Number] = i
	}
	sort.Slice(found, func(i, j int) bool { return order[found[i].Port] < order[found[j].Port] })
	found = dedupe(found)

	p.mu.Lock()
	p.cache[ip] = cached{services: found, at: p.now()}
	p.mu.Unlock()
	return found, nil
}

func (p *Prober) probe(ctx context.Context, ip string, port Port) (Service, bool) {
	host := net.JoinHostPort(ip, fmt.Sprint(port.Number))
	// Cheap TCP check first, so closed ports cost nothing more.
	d := net.Dialer{Timeout: p.Timeout}
	conn, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return Service{}, false
	}
	conn.Close()

	schemes := []string{"http", "https"}
	if port.HTTPS {
		schemes = []string{"https", "http"}
	}
	var fallback *Service
	for _, scheme := range schemes {
		url := fmt.Sprintf("%s://%s/", scheme, host)
		pg, ok := p.fetch(ctx, url, ip)
		if !ok {
			continue
		}
		s := Service{URL: url, Port: port.Number, Title: pg.title, Cert: pg.cert}
		// A 400 often means "plain HTTP sent to an HTTPS port": try the other scheme first.
		if pg.status == http.StatusBadRequest && fallback == nil {
			fallback = &s
			continue
		}
		return s, true
	}
	if fallback != nil {
		return *fallback, true
	}
	return Service{}, false
}

var (
	titleRe    = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	errorTitle = regexp.MustCompile(`^(\d{3}\b|error\b|bad request|forbidden|not found|unauthorized)`)
)

// answer is what one request to a web interface answered.
type answer struct {
	title  string
	status int
	cert   *Cert // the device's certificate, when it answered over HTTPS
}

// fetch reports whether url answers HTTP, with the status, the page title
// and, over HTTPS, the names on the certificate the device presented in that
// same connection (only when the answer came from ip itself, not from a host
// it redirected to).
func (p *Prober) fetch(ctx context.Context, url, ip string) (answer, bool) {
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return answer{}, false
	}
	req.Header.Set("User-Agent", "Omini (web interface detection)")
	resp, err := p.client.Do(req)
	if err != nil {
		return answer{}, false // e.g. TLS handshake on a plain HTTP port
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	pg := answer{status: resp.StatusCode}
	if m := titleRe.FindSubmatch(body); m != nil {
		pg.title = strings.Join(strings.Fields(html.UnescapeString(string(m[1]))), " ")
		if len(pg.title) > 80 {
			pg.title = pg.title[:80]
		}
	}
	if errorTitle.MatchString(strings.ToLower(pg.title)) {
		pg.title = "" // e.g. "400 The plain HTTP request was sent to HTTPS port"
	}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 && resp.Request != nil && resp.Request.URL.Hostname() == ip {
		pg.cert = CertNames(resp.TLS.PeerCertificates[0])
	}
	return pg, true
}

// dedupe drops http://ip:80 when it only redirects to the same interface on
// https://ip:443 (same title), which is the common case for admin pages. The
// certificate of a dropped duplicate is kept on the one that stays.
func dedupe(services []Service) []Service {
	seen := map[string]int{}
	out := services[:0]
	for _, s := range services {
		key := s.Title
		if key == "" {
			key = s.URL
		}
		if i, ok := seen[key]; ok {
			if out[i].Cert == nil {
				out[i].Cert = s.Cert
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, s)
	}
	return out
}
