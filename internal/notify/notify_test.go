package notify

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/insights"
	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/secret"
	"github.com/riccardoalv/omini/internal/store"
)

func alert(rule, sev string, params map[string]any) store.Alert {
	return store.Alert{Key: rule + "|x", Rule: rule, Severity: sev, NodeID: "dev:x", Params: params}
}

func TestCompose(t *testing.T) {
	m := Compose([]store.AlertChange{
		{Alert: alert("high_cpu", "warning", map[string]any{"node": "fw", "pct": 91.0})},
		{Alert: alert("slow_uplink", "warning", map[string]any{"node": "AP", "from": "sw", "port": "Port 3", "speed_mbps": uint64(100)}), Opened: true},
		{Alert: alert("device_offline", "critical", map[string]any{"node": "Switch", "error": "timeout"}), Opened: true},
	}, "en")
	if m.Subject != "Omini: 1 critical, 1 warning, 1 resolved" {
		t.Fatalf("subject: %q", m.Subject)
	}
	want := "CRITICAL · Switch\n  - Offline: Its integration could not reach it. timeout\n" +
		"  What to do: Check that it is powered and connected; if it is, check the integration's address and credentials.\n\n" +
		"WARNING · AP\n  - Slow uplink: The link from sw (Port 3) runs at 100M: below 1 Gbps\n" +
		"  What to do: Check the cable (all 8 wires) and both ports: they should reach 1 Gbps.\n\n" +
		"Resolved\n  - High CPU on fw"
	if m.Text != want {
		t.Fatalf("text:\n%s\nwant:\n%s", m.Text, want)
	}
	one := Compose([]store.AlertChange{{Alert: alert("disk_full", "critical", map[string]any{"node": "NAS", "mount": "/", "pct": 93.25}), Opened: true}}, "pt-BR")
	if one.Subject != "Omini: Disco quase cheio em NAS" || !strings.Contains(one.Text, "/ está 93.2% cheio") {
		t.Fatalf("pt-BR: %+v", one)
	}
}

// A loop is worded by how it was found, and names the cable to unplug.
func TestDescribeLoop(t *testing.T) {
	ring := store.Alert{Rule: "loop", Params: map[string]any{
		"signal": "ring", "node": "sw2", "port": "p2", "peer": "sw3", "peer_port": "p7", "switches": "sw2, sw1, sw3",
	}}
	if title, detail := Describe(ring, "en"); title != "Network loop on sw2" ||
		detail != "sw2, sw1, sw3 are cabled in a ring and spanning tree blocks none of its ports: frames go round it without end. Unplug the cable from sw3 p7 to sw2 p2." {
		t.Fatalf("ring: %q %q", title, detail)
	}
	own := store.Alert{Rule: "loop", Params: map[string]any{"signal": "own_mac", "node": "sw1", "mac": "02:00:00:00:00:01", "ports": "p3", "port": "p3"}}
	if _, detail := Describe(own, "pt-BR"); detail != "Ele aprende o próprio endereço 02:00:00:00:00:01 em p3: o que ele envia volta para ele. Desconecte o cabo em sw1 p3." {
		t.Fatalf("own MAC: %q", detail)
	}
	client := store.Alert{Rule: "loop", Params: map[string]any{"signal": "client_mac", "node": "sw1", "mac": "aa:bb:cc:00:00:01", "ports": "p3, p4", "port": "p4"}}
	if _, detail := Describe(client, "en"); detail != "aa:bb:cc:00:00:01 is learned on p3, p4 at once, two rounds in a row: those ports are joined outside the switch. Unplug the cable on sw1 p4." {
		t.Fatalf("client MAC: %q", detail)
	}
}

// Every alert type the rules raise (those the user may turn off) has texts.
func TestEveryAlertTypeHasTexts(t *testing.T) {
	for _, locale := range []string{"en", "pt-BR"} {
		for _, kind := range insights.Kinds() {
			if _, ok := texts[locale][kind]; !ok {
				t.Errorf("%s: no text for %s", locale, kind)
			}
		}
	}
}

func TestEveryRuleHasTexts(t *testing.T) {
	for _, locale := range []string{"en", "pt-BR"} {
		for _, rule := range []string{
			"device_offline", "integration_failed", "wan_down", "wan_degraded", "duplicate_ip", "update_pending",
			"disk_full", "hot_cpu", "high_cpu", "high_memory", "slow_uplink", "interface_errors", "weak_wifi",
			"saturated_link", "unmanaged_switch", "unknown_neighbor", "new_device",
			"fast_ethernet", "integration_available", "link_flapping", "half_duplex", "device_rebooted", "sfp_low_rx",
			"dhcp_pool_full", "firewall_states_full", "insecure_service", "new_devices_burst", "discovery_limited", "infra_dynamic_ip", "iot_with_trusted", "high_swap", "hot_sensor", "wifi_open", "reboot_pending", "vpn_down", "service_stopped", "sfp_hot", "lag_member_down", "stp_root_changed", "config_changed", "dns_bypass", "upload_unusual", "lan_scan",
			"dhcp_pool_full", "firewall_states_full", "insecure_service", "new_devices_burst", "discovery_limited", "infra_dynamic_ip", "iot_with_trusted", "wifi_channel_conflict", "port_forward", "upnp_forward", "sfp_hot", "lag_member_down", "stp_root_changed", "config_changed", "dns_bypass", "upload_unusual", "lan_scan",
			"dhcp_no_offer", "dhcp_rogue", "dns_down", "dns_slow", "dns_local", "vlan_unknown", "loop", "loop_own_mac", "loop_client_mac",
		} {
			if _, ok := texts[locale][rule]; !ok {
				t.Errorf("%s: no text for %s", locale, rule)
			}
		}
	}
}

func TestWebhookFormats(t *testing.T) {
	var (
		mu   sync.Mutex
		got  []*http.Request
		body []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got, body = append(got, r), append(body, string(b))
		mu.Unlock()
	}))
	defer srv.Close()
	m := Message{Subject: "Omini: test", Text: "hello"}
	for _, format := range []string{"json", "slack", "discord", "ntfy"} {
		cfg := integration.Config{"url": srv.URL, "format": format, "secret": "s3"}
		if err := SendWith(context.Background(), "webhook", cfg, nil, m); err != nil {
			t.Fatalf("%s: %v", format, err)
		}
	}
	var j Message
	if err := json.Unmarshal([]byte(body[0]), &j); err != nil || j.Text != "hello" {
		t.Fatalf("json: %s", body[0])
	}
	mac := hmac.New(sha256.New, []byte("s3"))
	mac.Write([]byte(body[0]))
	if got[0].Header.Get("X-Omini-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("signature")
	}
	if body[1] != `{"text":"*Omini: test*\nhello"}` || body[2] != `{"content":"**Omini: test**\nhello","username":"Omini"}` {
		t.Fatalf("slack/discord: %s %s", body[1], body[2])
	}
	if body[3] != "hello" || got[3].Header.Get("Title") != "Omini: test" {
		t.Fatalf("ntfy: %s %v", body[3], got[3].Header)
	}
	if err := SendWith(context.Background(), "webhook", integration.Config{"url": "ftp://x"}, nil, m); err == nil {
		t.Fatal("ftp accepted")
	}
}

func TestWebhookErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "invalid token", http.StatusForbidden)
	}))
	defer srv.Close()
	err := SendWith(context.Background(), "webhook", integration.Config{"url": srv.URL}, nil, Message{})
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "invalid token") {
		t.Fatalf("err = %v", err)
	}
}

func TestUnreachableWebhookHidesItsURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	addr := srv.URL
	srv.Close() // nothing listens there now
	err := SendWith(context.Background(), "webhook",
		integration.Config{"url": addr + "/api/webhooks/123/s3cr3t-token"}, nil, Message{})
	if err == nil || strings.Contains(err.Error(), "s3cr3t") || !strings.Contains(err.Error(), "could not reach") {
		t.Fatalf("err = %v", err)
	}
}

func TestTelegramHidesTheToken(t *testing.T) {
	var form string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = r.URL.Path + "?" + r.PostForm.Encode()
		if r.PostForm.Get("chat_id") == "bad" {
			http.Error(w, `{"ok":false,"description":"chat not found"}`, http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	old := TelegramAPI
	TelegramAPI = srv.URL
	defer func() { TelegramAPI = old }()
	cfg := integration.Config{"token": "123:SECRET", "chat_id": "42"}
	if err := SendWith(context.Background(), "telegram", cfg, nil, Message{Subject: "S", Text: "T"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(form, "/bot123:SECRET/sendMessage?") || !strings.Contains(form, "chat_id=42") || !strings.Contains(form, "text=%3Cb%3ES%3C%2Fb%3E%0A%0AT") || !strings.Contains(form, "parse_mode=HTML") {
		t.Fatalf("request: %s", form)
	}
	cfg["chat_id"] = "bad"
	err := SendWith(context.Background(), "telegram", cfg, nil, Message{})
	if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("err = %v", err)
	}
}

// fakeSMTP answers like a mail server without TLS and records the message.
func fakeSMTP(t *testing.T) (addr string, received chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	received = make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		w := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		w("220 test ESMTP")
		var data strings.Builder
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if inData {
				if line == ".\r\n" {
					inData = false
					w("250 queued")
					received <- data.String()
					continue
				}
				data.WriteString(line)
				continue
			}
			switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
			case strings.HasPrefix(cmd, "EHLO"):
				w("250 test")
			case strings.HasPrefix(cmd, "DATA"):
				inData = true
				w("354 go")
			case strings.HasPrefix(cmd, "QUIT"):
				w("221 bye")
				return
			default:
				w("250 ok")
			}
		}
	}()
	return ln.Addr().String(), received
}

func TestEmail(t *testing.T) {
	addr, received := fakeSMTP(t)
	host, port, _ := net.SplitHostPort(addr)
	cfg := integration.Config{
		"host": host, "port": mustFloat(port), "security": "none",
		"from": "Omini <omini@example.org>", "to": "admin@example.org, ops@example.org",
	}
	err := SendWith(context.Background(), "email", cfg, nil, Message{Subject: "Omini: Memória quase cheia", Text: "line 1\nline 2"})
	if err != nil {
		t.Fatal(err)
	}
	msg := <-received
	for _, want := range []string{"To: <admin@example.org>, <ops@example.org>", "Subject: =?utf-8?q?", "line 1\r\nline 2"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message lacks %q:\n%s", want, msg)
		}
	}
	if _, err := New("email", integration.Config{"host": "x", "from": "nope", "to": "a@b.c"}, nil); err == nil {
		t.Fatal("bad sender accepted")
	}
}

func TestDispatcher(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "omini.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, _ := secret.New(make([]byte, 32))
	var (
		mu       sync.Mutex
		messages []Message
	)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var m Message
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		messages = append(messages, m)
		mu.Unlock()
	}))
	defer srv.Close()
	kind, _ := KindOf("webhook")
	sealed, _ := integration.SealSecrets(box, kind.Fields, integration.Config{"url": srv.URL, "secret": "x"})
	n, err := st.CreateNotifier(ctx, store.Notifier{Type: "webhook", Config: sealed, MinSeverity: "warning", NotifyResolved: true, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.CreateNotifier(ctx, store.Notifier{Type: "webhook", Config: sealed, MinSeverity: "critical", Enabled: false})

	now := time.Unix(1_790_000_000, 0)
	d := &Dispatcher{Store: st, Box: box, Now: func() time.Time { return now }}
	cpu := alert("high_cpu", "warning", map[string]any{"node": "fw", "pct": 91.0})
	d.Handle([]store.AlertChange{
		{Alert: cpu, Opened: true},
		{Alert: alert("unmanaged_switch", "info", map[string]any{"parent": "sw"}), Opened: true}, // below warning
	})
	d.Wait()
	// It flaps: resolved and opened again within the cooldown — nothing sent.
	now = now.Add(5 * time.Minute)
	d.Handle([]store.AlertChange{{Alert: cpu}})
	d.Handle([]store.AlertChange{{Alert: cpu, Opened: true}})
	d.Wait()
	// Resolved for good, later.
	now = now.Add(time.Hour)
	d.Handle([]store.AlertChange{{Alert: cpu}})
	d.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(messages) != 2 || len(messages[0].Events) != 1 || !messages[0].Events[0].Opened || messages[1].Events[0].Opened {
		t.Fatalf("messages: %+v", messages)
	}
	got, _ := st.GetNotifier(ctx, n.ID)
	if got.LastSentAt == nil || got.LastError != "" {
		t.Fatalf("delivery not recorded: %+v", got)
	}
}

// A restart (an event) is notified when it happens, not when its alert ends.
func TestEventsAreNotNotifiedAsResolved(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "omini.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, _ := secret.New(make([]byte, 32))
	var (
		mu   sync.Mutex
		sent int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		sent++
		mu.Unlock()
	}))
	defer srv.Close()
	kind, _ := KindOf("webhook")
	sealed, _ := integration.SealSecrets(box, kind.Fields, integration.Config{"url": srv.URL})
	_, _ = st.CreateNotifier(ctx, store.Notifier{Type: "webhook", Config: sealed, MinSeverity: "info", NotifyResolved: true, Enabled: true})
	now := time.Unix(1_790_000_000, 0)
	d := &Dispatcher{Store: st, Box: box, Now: func() time.Time { return now }}
	reboot := alert("device_rebooted", "warning", map[string]any{"node": "sw"})
	d.Handle([]store.AlertChange{{Alert: reboot, Opened: true}})
	d.Wait()
	now = now.Add(2 * time.Hour)
	d.Handle([]store.AlertChange{{Alert: reboot}})
	d.Wait()
	mu.Lock()
	defer mu.Unlock()
	if sent != 1 {
		t.Fatalf("sent %d messages, want the restart only", sent)
	}
}

func mustFloat(s string) float64 {
	var f float64
	_ = json.Unmarshal([]byte(s), &f)
	return f
}

// A Discord, Slack or ntfy.sh address saved with the default "json" format
// still gets the format its service needs (Discord refused Omini's events
// with "Cannot send an empty message").
func TestWebhookFormatFromTheAddress(t *testing.T) {
	for address, want := range map[string]string{
		"https://discord.com/api/webhooks/1/abc":        "discord",
		"https://discordapp.com/api/webhooks/1/abc":     "discord",
		"https://hooks.slack.com/services/T/B/x":        "slack",
		"https://ntfy.sh/omini-home":                    "ntfy",
		"https://homeassistant.local/api/webhook/omini": "json",
	} {
		s, err := newWebhook(integration.Config{"url": address, "format": "json"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.(*webhook).format; got != want {
			t.Errorf("%s: format %q, want %q", address, got, want)
		}
	}
	// A format picked on purpose is kept.
	s, _ := newWebhook(integration.Config{"url": "https://ntfy.sh/x", "format": "slack"}, nil)
	if s.(*webhook).format != "slack" {
		t.Error("a chosen format was replaced")
	}
}

// A round with several alerts on one device and new devices: a card per
// device, the new devices together, a summary for a subject.
func TestComposeGroupsByDevice(t *testing.T) {
	on := func(id, rule, sev string, p map[string]any) store.AlertChange {
		return store.AlertChange{Alert: store.Alert{Key: rule + "|" + id, Rule: rule, Severity: sev, NodeID: id, Params: p}, Opened: true}
	}
	m := Compose([]store.AlertChange{
		on("pve", "high_memory", "warning", map[string]any{"node": "proxmox", "pct": 98.3}),
		on("pve", "update_pending", "warning", map[string]any{"node": "proxmox", "latest": "9.2.20", "updates": 258.0}),
		on("vm1", "new_device", "info", map[string]any{"node": "haos", "vendor": "Proxmox Server Solutions", "mac": "bc:24:11:5a:a5:b2"}),
		on("vm2", "new_device", "info", map[string]any{"node": "master", "vendor": "Proxmox Server Solutions", "mac": "bc:24:11:8d:d7:e5"}),
	}, "en")
	if m.Subject != "Omini: 2 warnings, 2 new devices" {
		t.Fatalf("subject: %q", m.Subject)
	}
	if len(m.Groups) != 2 || m.Groups[0].Title != "proxmox" || len(m.Groups[0].Lines) != 2 ||
		m.Groups[0].Lines[0] != "Memory almost full: Memory at 98.3%" ||
		m.Groups[1].Title != "2 new devices" || m.Groups[1].Lines[0] != "haos · Proxmox Server Solutions bc:24:11:5a:a5:b2" {
		t.Fatalf("groups: %+v", m.Groups)
	}

	d := discordPayload(m)
	embeds := d["embeds"]
	b, _ := json.Marshal(embeds)
	if !strings.Contains(string(b), `"title":"proxmox"`) || !strings.Contains(string(b), `"color":13801762`) ||
		d["content"] != "**Omini: 2 warnings, 2 new devices**" {
		t.Fatalf("discord: %v %s", d["content"], b)
	}
	s := slackPayload(m)
	if atts := s["attachments"].([]map[string]any); len(atts) != 2 || atts[0]["color"] != "#d29922" {
		t.Fatalf("slack: %+v", s)
	}

	pt := Compose([]store.AlertChange{
		on("pve", "high_memory", "warning", map[string]any{"node": "proxmox", "pct": 98.3}),
		on("vm1", "new_device", "info", map[string]any{"node": "haos"}),
	}, "pt-BR")
	if pt.Subject != "Omini: 1 aviso, 1 dispositivo novo" || pt.Groups[0].Lines[0] != "Memória quase cheia: Memória em 98.3%" {
		t.Fatalf("pt-BR: %q %+v", pt.Subject, pt.Groups)
	}
}

func TestEveryRuleHasAShortName(t *testing.T) {
	for _, locale := range []string{"en", "pt-BR"} {
		for rule := range texts["en"] {
			if strings.HasPrefix(rule, "_") || strings.HasSuffix(rule, "_count") || strings.HasSuffix(rule, "_latest") || strings.HasSuffix(rule, "_auto") || strings.HasSuffix(rule, "_moved") || strings.HasPrefix(rule, "insecure_service_") || strings.HasPrefix(rule, "loop_") || rule == "new_device" || rule == "new_devices_burst" {
				continue
			}
			if short[locale][rule] == "" {
				t.Errorf("%s: no short name for %s", locale, rule)
			}
		}
	}
}

func TestUpdateWithoutVersion(t *testing.T) {
	_, detail := Describe(alert("update_pending", "warning", map[string]any{"node": "bkp-01", "updates": 7.0}), "en")
	if detail != "7 updates available." {
		t.Fatalf("detail: %q", detail)
	}
}

func TestUpdateWithoutCount(t *testing.T) {
	_, detail := Describe(alert("update_pending", "warning", map[string]any{"node": "br-ap02", "latest": "1.1.6"}), "en")
	if detail != "1.1.6 is available." {
		t.Fatalf("detail: %q", detail)
	}
}

func TestWifiChannelConflictTellsTheAutoOnes(t *testing.T) {
	_, detail := Describe(alert("wifi_channel_conflict", "warning", map[string]any{"aps": "hall (6), office (6)"}), "en")
	if detail != "On 2.4 GHz: hall (6), office (6)." {
		t.Fatalf("detail: %q", detail)
	}
	_, detail = Describe(alert("wifi_channel_conflict", "warning", map[string]any{"aps": "hall (6), attic (6)", "auto_aps": "attic"}), "pt-BR")
	if detail != "Em 2,4 GHz: hall (6), attic (6). Em canal automático (deixados com a controladora): attic." {
		t.Fatalf("detail: %q", detail)
	}
}

func TestPortForwardTexts(t *testing.T) {
	title, detail := Describe(alert("upnp_forward", "warning", map[string]any{
		"node": "gw", "ports": "27015-27020", "protocol": "udp", "target": "xbox", "internal": "192.168.1.50:27015-27020", "description": "",
	}), "en")
	if title != "xbox opened port 27015-27020/udp by itself" || detail != "Through UPnP or NAT-PMP on gw, to 192.168.1.50:27015-27020." {
		t.Fatalf("%q %q", title, detail)
	}
}

func TestOfflineDeviceThatMovedTexts(t *testing.T) {
	moved := map[string]any{"node": "Horaco switch", "error": "no route to host", "moved_from": "192.168.1.96", "moved_to": "192.168.1.110", "integration_id": 3}
	_, detail := Describe(alert("device_offline", "critical", moved), "en")
	if detail != "Its integration could not reach it at 192.168.1.96: it answers at 192.168.1.110 now. Update the integration's address." {
		t.Fatalf("detail: %q", detail)
	}
	_, detail = Describe(alert("integration_failed", "critical", map[string]any{"integration": "Horaco", "moved_from": "192.168.1.96", "moved_to": "192.168.1.110"}), "pt-BR")
	if detail != "Ela não alcança 192.168.1.96: o equipamento agora responde em 192.168.1.110. Atualize o endereço da integração." {
		t.Fatalf("detail: %q", detail)
	}
	// The normal case keeps its text and tip.
	_, detail = Describe(alert("device_offline", "critical", map[string]any{"node": "NAS", "error": "timeout"}), "en")
	if detail != "Its integration could not reach it. timeout" {
		t.Fatalf("detail: %q", detail)
	}
	m := Compose([]store.AlertChange{{Alert: alert("device_offline", "critical", moved), Opened: true}}, "en")
	if len(m.Groups) != 1 || !strings.Contains(m.Groups[0].Tip, `press "Use 192.168.1.110"`) {
		t.Fatalf("tip: %+v", m.Groups)
	}
	m = Compose([]store.AlertChange{{Alert: alert("device_offline", "critical", map[string]any{"node": "NAS"}), Opened: true}}, "en")
	if !strings.HasPrefix(m.Groups[0].Tip, "Check that it is powered") {
		t.Fatalf("tip: %+v", m.Groups)
	}
	for _, locale := range []string{"en", "pt-BR"} {
		for _, k := range []string{"device_offline", "integration_failed"} {
			if texts[locale][k+"_moved"][1] == "" || movedTips[locale][k] == "" {
				t.Errorf("%s: no text or tip for %s", locale, k)
			}
		}
	}
}

func TestInterfaceErrorsTellTheRate(t *testing.T) {
	p := map[string]any{"node": "sw", "iface": "ether2", "rx_errors": 12.0, "tx_errors": 0.0, "per_min": 24.0, "limit": 10.0}
	if _, detail := Describe(alert("interface_errors", "warning", p), "en"); detail != "24 errors a minute in the last round (12 receive, 0 transmit); the limit is 10." {
		t.Fatalf("detail: %q", detail)
	}
	// An alert opened before the rate existed.
	old := map[string]any{"node": "sw", "iface": "ether2", "rx_errors": 4.0, "tx_errors": 0.0}
	if _, detail := Describe(alert("interface_errors", "warning", old), "pt-BR"); detail != "4 erros de recepção e 0 de transmissão na última coleta." {
		t.Fatalf("old: %q", detail)
	}
}

func TestSlowUplinkTellsTheThreshold(t *testing.T) {
	p := map[string]any{"node": "ap", "from": "sw", "port": "3", "speed_mbps": 1000.0, "limit_mbps": 2500.0}
	if _, detail := Describe(alert("slow_uplink", "warning", p), "en"); detail != "The link from sw (3) runs at 1G: below 2.5 Gbps." {
		t.Fatalf("detail: %q", detail)
	}
}

func TestErrorRateUsesTheDecimalComma(t *testing.T) {
	p := map[string]any{"node": "sw", "iface": "ether2", "rx_errors": 49.0, "tx_errors": 0.0, "per_min": 24.5, "limit": 7.5}
	if _, detail := Describe(alert("interface_errors", "warning", p), "pt-BR"); detail != "24,5 erros por minuto na última coleta (49 de recepção, 0 de transmissão); o limite é 7,5." {
		t.Fatalf("pt-BR: %q", detail)
	}
	if _, detail := Describe(alert("interface_errors", "warning", p), "en"); detail != "24.5 errors a minute in the last round (49 receive, 0 transmit); the limit is 7.5." {
		t.Fatalf("en: %q", detail)
	}
}

// Each insecure service has its own fix and the detail its kind says, in both
// languages; an alert from before the services were told apart keeps the
// general texts.
func TestInsecureServiceTexts(t *testing.T) {
	for _, locale := range []string{"en", "pt-BR"} {
		for _, key := range []string{"ftp", "telnet", "http", "vnc", "docker", "redis", "memcached", "elasticsearch", "mongodb", "ipmi", "tr069"} {
			if tips[locale]["insecure_service_"+key] == "" {
				t.Errorf("%s: no tip for %s", locale, key)
			}
		}
	}
	p := map[string]any{"node": "srv", "service": "Docker API", "port": 2375.0, "key": "docker", "kind": "noauth"}
	if got := tipOf(tips["en"], movedTips["en"], alert("insecure_service", "critical", p), "en"); !strings.Contains(got, "close port 2375") {
		t.Fatalf("docker tip: %q", got)
	}
	if title, detail := Describe(alert("insecure_service", "critical", p), "en"); title != "Docker API open on srv" || !strings.Contains(detail, "asks for no password") {
		t.Fatalf("docker: %q %q", title, detail)
	}
	p["kind"], p["key"], p["service"], p["port"] = "weak", "tr069", "TR-069", 7547.0
	if _, detail := Describe(alert("insecure_service", "warning", p), "pt-BR"); detail != "Porta 7547: gerência remota cuja senha muitas vezes é contornada." {
		t.Fatalf("tr069: %q", detail)
	}
	old := map[string]any{"node": "cam", "service": "Telnet", "port": 23.0}
	if got := tipOf(tips["pt-BR"], movedTips["pt-BR"], alert("insecure_service", "warning", old), "pt-BR"); got != tips["pt-BR"]["insecure_service"] {
		t.Fatalf("old tip: %q", got)
	}
	if _, detail := Describe(alert("insecure_service", "warning", old), "en"); detail != "Port 23: passwords and data travel unencrypted." {
		t.Fatalf("old detail: %q", detail)
	}
}

func TestTipsFollowTheAlert(t *testing.T) {
	tip := func(rule, locale string, p map[string]any) string {
		return tipOf(localeOf(tips, locale), localeOf(movedTips, locale), alert(rule, "warning", p), locale)
	}
	// A slow uplink should reach the speed the user set, not always 1 Gbps.
	if got := tip("slow_uplink", "en", map[string]any{"speed_mbps": 1000.0, "limit_mbps": 2500.0}); !strings.HasSuffix(got, "they should reach 2.5 Gbps.") {
		t.Fatalf("slow uplink: %q", got)
	}
	if got := tip("slow_uplink", "pt-BR", map[string]any{"speed_mbps": 100.0}); !strings.HasSuffix(got, "devem chegar a 1 Gbps.") {
		t.Fatalf("slow uplink before the threshold: %q", got)
	}
	// A radio's errors are interference, not a cable.
	if got := tip("interface_errors", "en", map[string]any{"radio": true}); !strings.Contains(got, "interference") {
		t.Fatalf("radio: %q", got)
	}
	for _, p := range []map[string]any{{"radio": false}, {}} {
		if got := tip("interface_errors", "pt-BR", p); !strings.Contains(got, "troque o cabo") {
			t.Fatalf("cable %v: %q", p, got)
		}
	}
	for _, locale := range []string{"en", "pt-BR"} {
		if tips[locale]["interface_errors_radio"] == "" {
			t.Errorf("%s: no radio tip", locale)
		}
	}
}
