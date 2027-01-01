# Alerts and notifications

After every collection round, Omini checks the map against a set of rules.
What a rule finds becomes an **alert**: it opens when the problem appears and
resolves by itself when the problem is gone. Alerts are shown in Omini and can
be sent to Telegram, e-mail, Slack, Discord, ntfy or any webhook.

- [Alert rules](#alert-rules)
- [Alert thresholds](#alert-thresholds)
- [Turning alert types off](#turning-alert-types-off)
- [Muting a device](#muting-a-device)
- [How an alert lives](#how-an-alert-lives)
- [The Alerts screen](#the-alerts-screen)
- [Popups and marks](#popups-and-marks)
- [Notifications](#notifications)
- [Webhook payload](#webhook-payload)

## Alert rules

Severities: **critical** (something is down), **warning** (something needs
attention) and **info** (worth knowing).

### Availability

| Rule | Severity | Opens when |
|---|---|---|
| `device_offline` | critical | A device read by an integration is offline: its integration failed **two rounds in a row** (one failed round, a device busy for a moment, shows it offline on the map but is no alert yet). The integration's error is shown. Devices that hang below another offline device of the same integration (a host's container networks and containers) raise no alert of their own: the one at the top speaks for them. When the host stays online through another source merged into it (SNMP, the network scan), its containers still alert one by one, and an alert already open stays open when the host goes offline after it. When the network sees the device at another address (DHCP gave it a new one: the router's ARP or leases have its MAC there), the alert says where it answers now and has a **Use <address>** button that updates the integration's address and collects it again (see [Troubleshooting](troubleshooting.md#a-device-got-another-address-from-dhcp)) |
| `integration_failed` | critical | An integration fails two rounds in a row and none of its devices is on the map yet |
| `wan_down` | critical | A WAN gateway is down. A gateway the router does not tie by name to one of its WAN interfaces is told on the router |
| `wan_degraded` | warning | A WAN gateway is degraded (loss or latency, as the router reports it); on the router too when it is not tied to a WAN interface |
| `device_rebooted` | warning | A device's uptime went back: it restarted. Stays open for 1 hour |
| `discovery_limited` | warning | The network scan is set up but cannot do everything where Omini runs (no host network, no multicast, no ping). See [What each method needs](discovery.md#what-each-method-needs) |
| `vpn_down` | warning | A VPN peer (tunnel) that was connected in the last 24 hours is not now. Peers that have not connected in the last 24 hours (a phone that connects now and then) are not told |

### Health

| Rule | Severity | Opens when |
|---|---|---|
| `high_cpu` | warning above 80 %, critical from 95 %¹ | CPU use of an online device, above the warning threshold in every reading for 5 minutes (a peak is not told) |
| `high_memory` | warning from 90 % | Memory use of an online device |
| `high_swap` | warning above 50 % | Swap use of an online device |
| `hot_cpu` | warning from 70 °C, critical from 85 °C¹ | The hottest CPU temperature sensor |
| `hot_sensor` | warning | A disk sensor above 55 °C or a board sensor above 80 °C (CPUs are `hot_cpu`'s) |
| `disk_full` | warning from 80 %, critical from 90 %¹ | Use of a disk or filesystem. Not for a file system mounted read only (a device's firmware, always full) |
| `update_pending` | warning | The device knows of a pending update (from its own last check; Omini never starts one) |
| `reboot_pending` | info | The device asks for a restart (to finish an update or a change), whether or not an update is pending |
| `dhcp_pool_full` | warning from 90 % | Addresses in use in a DHCP pool. A router that reports its networks' DHCP ranges but no pools is counted by Omini: its leases and reservations inside each range |
| `firewall_states_full` | warning from 90 % | Entries in the firewall's state table against its limit |
| `service_stopped` | warning | A service the device is configured to run (enabled) is not running |

### Links and ports

| Rule | Severity | Opens when |
|---|---|---|
| `slow_uplink` | warning | A wired link between two network devices (switches, access points, routers, segments) runs below 1 Gbps¹ |
| `fast_ethernet` | warning | A wired link to an end device runs at 100 Mbps or less (a Fast Ethernet port, a cable with a broken pair, a forced speed). Not for devices made with a 100 Mbps port: cameras, UPSes, air conditioning, badge readers and other smart home gear, appliances, solar inverters, desk phones |
| `saturated_link` | warning | A physical port uses more than 80 % of its speed, in either direction, averaged over the last collection |
| `interface_errors` | warning | A port's receive and transmit errors grew by 10 or more a minute over the last round, or a Wi-Fi radio's by 120 or more¹. A radio always counts some frames it could not read (neighbors, interference), so a few errors on Wi-Fi are no alert; on a cable any steady rate is suspect |
| `link_flapping` | warning | A port went up or down 3 or more times in the last hour (not counting the hour after Omini enabled or disabled it) |
| `half_duplex` | warning | A port that is up negotiated half duplex |
| `sfp_low_rx` | warning | An SFP module receives less than its low alarm threshold, or less than -20 dBm when it has none |
| `sfp_hot` | warning | An SFP module is at or above its high temperature alarm, or 70 °C when it has none |
| `lag_member_down` | warning | A port of a LAG (bond, aggregate) is down while the LAG is up: less bandwidth, no redundancy. A port turned off on purpose is not told |
| `stp_root_changed` | warning | The spanning tree root a switch sees changed (a new switch won the election, or the old root or its link went down). Stays open for 1 hour |
| `loop` | critical | A switching loop, found without relying on spanning tree, by any of: links between network devices that LLDP or CDP confirm (never inferred ones) form a ring on which no port is blocking or down, in a VLAN every link carries (a second cable between the same two switches counts; the cables of a LAG are one link; a router's routed ports close no ring, only the ports of one of its bridges do); a switch learns one of its own addresses on one of its edge ports; or a client's MAC is learned on two edge ports of a switch (not uplinks, LAGs or radios) in the same VLAN, two rounds in a row (a phone roaming or a VM migrating shows on both for a round at most). Virtual router addresses (VRRP, CARP) are left out. One alert per loop: a ring is one alert naming its devices, a switch on it raises none of its own. The alert names the cable to unplug: on a ring, walked from the routers, the one that closes it (everyone keeps their shortest way to the router) |
| `weak_wifi` | warning | A Wi-Fi client's signal is below -75 dBm¹ |
| `wifi_channel_conflict` | warning, or info when Omini can move none of them | Two access points are on the same or overlapping 2.4 GHz channels (less than 5 apart), or one is on a channel other than 1, 6 or 11 (with more than three access points, a channel holds more than its even share of the three). One alert for the network, listing the access points and their channels and those on automatic channel; every access point is taken to hear the others. **Resolve** on the alert moves them ([Wi-Fi channels](map.md#wi-fi-channels)) |

### Network and security

| Rule | Severity | Opens when |
|---|---|---|
| `duplicate_ip` | warning | Two online devices with different MAC addresses use the same IP: IPv4, or a global IPv6 address the routers see for both (never a link-local one) |
| `wifi_open` | warning, or info for a guest network | A Wi-Fi network has no password. Info when it puts its clients in a VLAN of their own (other than 1), the usual guest network. A controller that reports the same SSID on every access point gives one alert per SSID |
| `config_changed` | info | A device's configuration changed outside Omini: its new [backup](map.md#the-device-panel) differs and Omini made no change in between, on it or through its integration (a UniFi or Omada site keeps its settings in one device's backup, while Omini changes them through any of its devices). Stays open for 24 hours |
| `dns_bypass` | warning | With [Traffic flows](discovery.md#traffic-flows) and a DNS server Omini reads (AdGuard Home, Pi-hole or the router's), a device sent DNS queries (ports 53, 853) to servers on the internet in the last hour and they answered: your server's blocking and local names do not apply to it. Queries the router blocks (no answer) are not alerted. Routers, servers and DNS servers are left out |
| `upload_unusual` | warning | With Traffic flows, a device sent at least 200 MB to the internet in the last hour, and five times its usual hour (its average over the week before; needs a day of history). Routers, servers, NAS, hypervisors and VMs are left out |
| `lan_scan` | warning | With Traffic flows, a device reached 50 or more services (address and port) on your network within a minute in the last hour. Omini's own host and routers are left out; only traffic that crosses the router is seen |
| `infra_dynamic_ip` | info | A switch, access point, server, NAS, hypervisor, VM, printer or UPS gets its address by DHCP without a reservation, on a router Omini can reserve it on ([Reserve IPs](discovery.md#dns-and-dhcp-checks)) |
| `iot_with_trusted` | info | Once the network uses VLANs, IoT devices (cameras, TVs, media players, speakers, smart home gear, appliances, air conditioners, solar inverters) share a network with servers, NAS, hypervisors, VMs or computers: one alert per network, listing both. Printers, game consoles, desk phones and phones are left out; a type you corrected counts as corrected, hidden devices do not count |
| `dhcp_no_offer` | critical | The network scan asked for an address and no DHCP server answered. Not when a router serves DHCP and its server runs, nor on a network whose router says its DHCP is off |
| `dhcp_rogue` | critical | A second DHCP server answered that is not a router or a device known to serve DHCP |
| `dns_down` | critical | A DNS server of the network does not resolve the internet name of the check |
| `dns_slow` | warning | A DNS server took more than 500 ms to answer in two checks in a row (one slow answer is a name it had to look up again) |
| `dns_local` | warning | A DNS server the clients use (handed out by DHCP, or the gateway) resolves the internet name but not a local one |
| `vlan_unknown` | warning | A device has a VLAN that is not one of the network's (created on the device, not in Omini) |
| `port_forward` | info | A router forwards a port (or a range) from the internet to a device: one alert per enabled forward (protocol and external port), open while it exists, with where it goes (the device's name when Omini knows the address), who may use it and its description. The router's panel lists them under **Exposed to the internet**. Omini never changes them |
| `upnp_forward` | warning | Like `port_forward`, for a forward a device opened by itself through UPnP or NAT-PMP |
| `insecure_service` | warning; critical for the Docker API | A service that sends passwords in clear text or asks for none by default is open on a device: FTP (21), Telnet (23), IPMI (623), the Docker API without TLS (2375, critical: it is root on the host), VNC (5900, 5901), Redis (6379), TR-069 (7547), Elasticsearch (9200), Memcached (11211) or MongoDB (27017). One alert per device and port, each with its own fix (bind it to localhost, turn its password or TLS on, close the port, turn TR-069 off on the LAN side...). Also a network device whose admin page is served only over plain HTTP (no 443 or 8443). SMB, MQTT, RDP and SQL databases are left out: usual in a homelab, and they ask for a password. An open port does not prove the service lets anyone in (Redis's protected mode, for one, may still refuse), hence a warning. The network scan probes these ports by default; a list of your own in its **Ports to check** replaces them, so add them there to keep the alert (nmap finds them too) |
| `new_devices_burst` | warning | 5 or more devices never seen before appeared within 10 minutes |
| `new_device` | info | A device is seen for the first time. Shown for 24 hours. Devices found in the first 15 minutes after Omini started tracking are the existing network, not new; a VM or container its hypervisor or Docker host reports is the user's own, never new; a device known before under another key (a new network card) and the network scan's stand-in for a subnet are not new either |
| `integration_available` | warning | Omini identified a device (by product, brand or OS) that an integration in the store can read in full, and no integration of that type is set up |
| `unmanaged_switch` | info | Three or more devices sit behind one switch port where nothing is integrated: probably a small switch, an access point or a hypervisor. When one of them is a switch it is drawn in the segment's place and the alert is on it |
| `unknown_neighbor` | info | A device announces itself by LLDP, CDP or MNDP but no integration reads it |

¹ The default: you can change it in [Alert thresholds](#alert-thresholds).

Rules only look at what the integrations report: a rule about temperatures,
for example, needs an integration that reads them (an SNMP profile, the
OPNsense plugin...).

## Alert thresholds

**Settings → Alerts** sets when these rules alert. The values are
saved in Omini (the same for every user) and used from the next round; an
alert that no longer meets them resolves then. **Reset to defaults** puts
them all back (the alert types turned off stay off).

| Setting | Default | Range | Rule |
|---|---|---|---|
| Errors on a wired port | 10 errors/min | 0 (never) to 100000 | `interface_errors` on an interface that is not Wi-Fi |
| Errors on a Wi-Fi radio | 120 errors/min | 0 (never) to 100000 | `interface_errors` on an interface the device reports as wireless |
| Weak Wi-Fi signal below | -75 dBm | -95 to -50 | `weak_wifi` |
| Disk almost full from | 80 % warning, 90 % critical | 1 to 100 | `disk_full` |
| High CPU above | 80 % warning, 95 % critical | 1 to 100 | `high_cpu` (in every reading for 5 minutes) |
| Hot CPU from | 70 °C warning, 85 °C critical | 30 to 120 | `hot_cpu` |
| Slow uplink below | 1 Gbps | 100 Mbps, 1, 2.5 or 10 Gbps | `slow_uplink` |

A warning level must be below its critical one. Errors are counted between
two collections of the device (receive and transmit together) and divided by
the time between them, a round. A round run seconds after the last one (when
you save a setting, for example) is too short to judge: the alert keeps what
the last round found, so it neither opens nor resolves on a few seconds, and
the next round counts over the whole time since.

## Turning alert types off

Below the thresholds, **Settings → Alerts → Alert types** lists every type of
alert with a switch (a filter finds one by name; **Turn all on** undoes
everything). Each switch saves at once, for every user. A type turned off:

- is **never raised**: no alert opens for it, on any device;
- has its **open alerts resolved** on the next round, as when a threshold
  changes so they no longer meet it (they show among the resolved ones);
- is **never notified**: neither its openings nor those resolutions.

Turning it on again raises it from the next round; an alert that comes back
is a new one, and notified as such. The types are the alert rules above,
except that the internet check is two types (`wan_down`, `wan_degraded`) and
a forward opened by UPnP (`upnp_forward`) is a type apart from
`port_forward`.

## Muting a device

**Mute** in a device's panel on the map silences **every alert of that
device** for 1 hour, 8 hours, 24 hours, 7 days or until you unmute it. While
muted, as for a [type turned off](#turning-alert-types-off):

- none of its alerts is raised, and its open ones resolve on the next round;
- nothing about it is notified (neither those resolutions);
- the device has a small muted mark on the map, and its panel says "Muted
  until ..." (or "Muted") with **Unmute**.

When the time is over it unmutes by itself, from the next round: alerts that
come back are new ones, notified as usual (the 30-minute cooldown applies).
**Settings → Alerts → Muted devices** lists every muted device, to unmute it
from one place. A mute is kept across restarts, follows the device when its
id changes, and keeps a client from being
[forgotten](map.md#reading-the-map).

What counts as the device's alerts:

- every alert about the device itself, including those about its own ports
  and interfaces (errors, half duplex, a link going down, its optical
  modules...);
- an alert about a **link** names the device at its lower end but the port
  of the device above it (`slow_uplink`, `fast_ethernet`): it is muted when
  either of the two is;
- an **app** found on it (Jellyfin, Grafana...) is part of it;
- **not** its clients, nor the virtual machines and containers it runs, nor
  an unmanaged segment behind one of its ports: they are devices of their
  own, muted on their own;
- alerts about no device (a failing integration, a Wi-Fi channel plan, a
  burst of new devices) are not muted by any device.

## How an alert lives

Each alert has a stable **key**: the rule plus its subject (a device, a port,
a gateway). On every round:

- a new key **opens** an alert,
- a known key **refreshes** it (its severity and values may change),
- an open alert whose key is gone is **resolved**.

Resolved alerts are kept for 90 days. Alert texts are translated in the UI, so
switching language changes them too.

**Dismissing** an alert hides it until it resolves. If it comes back later,
it is a new alert and shows again. "Show again" undoes a dismissal.
**Dismiss all** hides, at once, every open alert the list shows (those of the
severity it is filtered to); each can be shown again one by one, so it asks
no confirmation.

## The Alerts screen

**Alerts** in the sidebar has two tabs.

**Alerts**

- open alerts, most severe first, each with what happened, a tip on what to
  do, since when, and **Show on the map** (opens the device's panel and
  centers it); a Wi-Fi channel conflict has **Resolve** ([Wi-Fi
  channels](map.md#wi-fi-channels)),
- a severity filter (all, critical, warning, info),
- **Dismiss all (N)**, when the list shows two or more open alerts not
  dismissed yet,
- **Show dismissed**,
- **Resolved in the last 7 days**.

**Timeline**

- every device that joined or left the network, grouped by day,
- **New devices only**: first sightings,
- **Load more** for older events (kept a year).

A device that disappears gets its "left" event (at the time it was last seen)
only after it has been missing for 5 minutes or three collection rounds
(the interval set in Settings), whichever is longer, so a phone that skips one round does not flap.

## Popups and marks

- **Popups.** Open critical and warning alerts pop up in a corner of every
  screen except Alerts: up to three at a time, then "N more alerts". Each has
  the tip, **Show on the map** and a close button. A closed popup stays closed
  (per browser) until its alert resolves and opens again.
- **Menu badge.** The Alerts entry in the sidebar counts open critical and
  warning alerts that are not dismissed.
- **On the map.** The "N alerts" chip in the top bar, and a red or yellow mark
  on each device with an open alert. The device panel lists its alerts.

## Notifications

Set up channels in **Settings → Notifications**. Each way of being told has
step-by-step instructions in the UI; add as many channels as you like, of any
kind.

| Channel | You need |
|---|---|
| **Telegram** | A bot token (talk to `@BotFather`, send `/newbot`) and the chat ID: send your bot a message, open `https://api.telegram.org/bot<token>/getUpdates` and copy the `id` inside `chat` (groups start with `-`) |
| **E-mail** | An SMTP server: host, port (587 by default), security (STARTTLS, TLS or none), optional username and password, From and To (several addresses separated by commas). Gmail and Outlook need an app password |
| **Slack** | An incoming webhook URL (`https://hooks.slack.com/services/...`) |
| **Discord** | A channel webhook URL (channel settings → Integrations → Webhooks) |
| **ntfy** | A topic URL, `https://ntfy.sh/<hard-to-guess-topic>` or your own server's |
| **Webhook** | Any URL that accepts a JSON `POST`: Home Assistant, n8n, Node-RED, your own script |

Slack, Discord and ntfy are webhooks with their own format. A Slack, Discord
or ntfy.sh address saved with the default `json` format gets its service's
format automatically.

Each channel has:

- **Send alerts from**: critical only, warning and critical (the default), or
  everything.
- **Also tell when an alert is resolved** (on by default). Events (a device
  restarted, new devices joined) are told when they happen, never as
  resolved: their alert just ends after a while.
- An on/off switch, **Send a test**, and when it last sent (or its last error).

Secrets (bot tokens, SMTP passwords, signing secrets) are encrypted in the
database and never shown again.

### What is sent

- **One message per channel per round.** All the alerts a round opened and
  resolved go together, most severe first.
- **A card per device.** Each card names the device and lists what
  happened to it, one line per alert ("Memory almost full: Memory at 98.3%").
  Under the alerts come the device's details as Omini knows them: type, make
  and model, IP and MAC address, where it is connected (switch and port, or
  access point and Wi-Fi network), its system, and since when it is offline.
  The card ends with **What to do** (the same tip as on the Alerts screen) and
  an **Open in Omini** link to the device on the map. The new devices go
  together on one card (name, make, address, where), and so do the resolved
  alerts. The subject sums it up: `Omini: 1 critical, 3 warnings, 2 new
  devices`, or `Omini: <the alert>` when there is only one.
- **Formats.** Each service shows the cards its own way, colored by severity,
  without emoji:
  - **Discord**: an embed per card (at most 10), with the details as fields,
    "Offline since" in the reader's time zone, and the title linking to the
    device;
  - **Slack**: an attachment per card, with the details as fields;
  - **Telegram**: formatted text (bold names, addresses in monospace, a link
    per device);
  - **E-mail**: an HTML message with a card per device and a button to open
    it, plus a plain-text version;
  - **ntfy**: Markdown, a priority and a tag by the worst severity; tapping
    the notification opens the device (or the map when there are several).
- **Links.** The links go to **Omini's address** (Settings → Notifications).
  Omini takes it from your browser the first time you add or test a channel.
  Set it yourself when you open Omini by another name (a domain, a reverse
  proxy). Without it, messages have no links.
- **Send a test** sends an example: a device with two alerts and a new
  device, so you see what the alerts will look like. It is marked as a test
  and carries no events.
- **Language.** Messages are written in the admin's language.
- **Cooldown.** An alert that opens again within 30 minutes of its last
  notification is not sent again, nor is its resolution: a flapping link sends
  one message, not dozens. The resolution of a dismissed alert is not sent,
and nothing is sent about a [type turned off](#turning-alert-types-off).

Delivery runs in the background with a 15-second timeout per channel; a
failed delivery is logged and shown on the channel.

## Webhook payload

With the `json` format, Omini sends a `POST` with
`Content-Type: application/json` and `User-Agent: Omini`:

```json
{
  "subject": "Omini: 1 warning, 1 new device",
  "text": "WARNING · nas-01\n  - Memory almost full: Memory at 94.2%\n  Type: NAS / storage\n  ...",
  "events": [
    {
      "opened": true,
      "alert": {
        "id": 412,
        "key": "high_memory|dev:00:11:32:4a:5b:6c",
        "rule": "high_memory",
        "severity": "warning",
        "node_id": "dev:00:11:32:4a:5b:6c",
        "params": { "node": "nas-01", "pct": 94.2 },
        "opened_at": "2026-10-08T14:02:11Z",
        "updated_at": "2026-10-08T14:02:11Z",
        "dismissed": false
      },
      "title": "Memory almost full on nas-01",
      "detail": "Memory at 94.2%."
    },
    {
      "opened": true,
      "alert": {
        "id": 413,
        "key": "new_device|mac:aa:bb:cc:dd:ee:ff",
        "rule": "new_device",
        "severity": "info",
        "node_id": "mac:aa:bb:cc:dd:ee:ff",
        "params": {
          "node": "Galaxy-S23",
          "first_seen": "2026-10-08T14:01:40Z",
          "mac": "aa:bb:cc:dd:ee:ff",
          "ip": "192.168.1.57",
          "vendor": "Samsung"
        },
        "opened_at": "2026-10-08T14:02:11Z",
        "updated_at": "2026-10-08T14:02:11Z",
        "dismissed": false
      },
      "title": "New device: Galaxy-S23",
      "detail": "Samsung aa:bb:cc:dd:ee:ff 192.168.1.57"
    }
  ],
  "groups": [
    {
      "severity": "warning",
      "title": "nas-01",
      "lines": ["Memory almost full: Memory at 94.2%"],
      "items": [{ "severity": "warning", "label": "Memory almost full", "detail": "Memory at 94.2%." }],
      "device": {
        "id": "dev:00:11:32:4a:5b:6c",
        "name": "nas-01",
        "type": "NAS / storage",
        "vendor": "Synology",
        "model": "DS920+",
        "ip": "192.168.1.20",
        "mac": "00:11:32:4a:5b:6c",
        "connected_to": "core-sw1 · Port 4",
        "online": true,
        "url": "http://omini.lan:8080/?node=dev%3A00%3A11%3A32%3A4a%3A5b%3A6c"
      },
      "tip": "See what uses the memory; a cache that frees itself is not a problem.",
      "url": "http://omini.lan:8080/?node=dev%3A00%3A11%3A32%3A4a%3A5b%3A6c"
    },
    {
      "severity": "info",
      "title": "1 new device",
      "lines": ["Galaxy-S23 · Samsung · 192.168.1.57 · ap-lobby · Home 5 GHz"],
      "tip": "If you do not know it, look at its vendor and where it is connected."
    }
  ],
  "url": "http://omini.lan:8080",
  "at": "2026-10-08T14:02:11Z",
  "locale": "en"
}
```

| Field | Meaning |
|---|---|
| `subject`, `text` | The message as plain text, in the admin's language |
| `events[]` | One per alert opened (`opened: true`) or resolved (`opened: false`) |
| `events[].alert.rule` | The rule (see [Alert rules](#alert-rules)); `params` holds its values (`node` is the device's name) |
| `events[].alert.key` | Stable across rounds: the same problem keeps the same key |
| `events[].alert.resolved_at` | Set on resolved alerts |
| `groups[]` | The message as cards; `severity` is `critical`, `warning`, `info` or `resolved` |
| `groups[].items[]` | The card's alerts: what happened (`label`) and the numbers (`detail`) |
| `groups[].device` | The device as Omini knows it (type, make, model, addresses, `connected_to`, `last_seen` when offline); absent when the map does not have it |
| `groups[].tip`, `groups[].url` | What to do, and the device on Omini's map (with Omini's address set) |
| `url`, `at` | Omini's map, and when the round ended |
| `test` | `true` on the example sent by "Send a test" (which has no `events`) |

Node ids (`node_id`) are Omini's internal ids; use them with
`/?node=<id>` to link to the device on the map.

### Checking the signature

With a **signing secret** set, each request carries
`X-Omini-Signature: sha256=<hex>`: the HMAC-SHA256 of the raw body with the
secret as key. Verify it before trusting the payload:

```python
import hashlib, hmac

def valid(body: bytes, header: str, secret: str) -> bool:
    expected = "sha256=" + hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(expected, header)
```
