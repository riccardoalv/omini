<p align="center">
  <img src="docs/assets/banner.png" alt="Omini: see your whole network, live, self-hosted" width="100%">
</p>

<p align="center">
  <a href="https://github.com/riccardoalv/omini/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/riccardoalv/omini?sort=semver"></a>
  <a href="https://hub.docker.com/r/riccardoalv/omini"><img alt="Docker Hub" src="https://img.shields.io/docker/pulls/riccardoalv/omini?logo=docker&logoColor=white"></a>
  <a href="https://github.com/riccardoalv/omini/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/riccardoalv/omini/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-blue"></a>
</p>

**Omini** is a self-hosted, open source network map for homelabs and small networks. Start it and, within a minute, it finds every device on your network, recognizes what each one is, and draws a **live map** of what is plugged into what: ports, link speeds, traffic, Wi-Fi clients, VMs and the apps running on them. Connect your firewall, switches, access points and hypervisors in a few clicks and the map gets sharper, with health data and alerts sent to Telegram, Discord, Slack, ntfy or e-mail.

It runs as one small container (amd64 and arm64, a Raspberry Pi is enough) and keeps everything in an embedded database. Where an integration supports it, you can also **change your devices from the map**: disable a switch port with one click, with Omini guarding the links it needs to reach them.

<p align="center">
  <img src="docs/assets/omini-map.gif" alt="The Omini map: zooming into a core switch with live traffic, opening its panel with the ports, and filtering one VLAN" width="100%">
</p>

<p align="center">
  <a href="https://riccardoalv.github.io/omini/demo/"><b>Try the live demo</b></a> (a fictional network, in your browser) ·
  <a href="https://riccardoalv.github.io/omini/">Website</a>
</p>

> **Omini is young and looking for testers.** It has run on few networks so far,
> and every network finds something new. If you have UniFi, Omada, MikroTik,
> pfSense, OpenWrt or Proxmox (or just a home router), [Testing Omini](docs/testing.md)
> shows how to try it safely with read-only accounts and how to report what you
> find, in about fifteen minutes. Blunt feedback is welcome in
> [Discussions](https://github.com/riccardoalv/omini/discussions).

## Features

- **Zero-config discovery.** ARP, ping, common ports, reverse DNS, NetBIOS, mDNS, SSDP/UPnP, ONVIF and SNMP (v2c and v3), plus optional nmap for operating systems and service versions. The networks behind your routers are scanned too.
- **Device identification.** Type, operating system, brand, model and self-hosted apps (2,600+ recognized) with the evidence behind each guess, shown with their own icons. You can correct anything by hand.
- **A topology map that builds itself.** LLDP neighbors, MAC tables, ARP, DHCP leases and Wi-Fi client lists are cross-referenced to work out each device's switch port or access point. Devices without an API (unmanaged switches, APs in bridge mode) are inferred from what the others see.
- **Live traffic.** Every device shows its current download and upload, every link its port and speed. Click a link or port for its history (per minute for a day, hourly for a year). With NetFlow, IPFIX or sFlow from your router, the **Internet** screen shows your usage over time, a world map of where it goes, the networks it goes to (Google, Netflix...) and who uses it most; each device shows where it goes, by name when AdGuard Home or Pi-hole saw the lookup. IP geolocation by [DB-IP](https://db-ip.com).
- **A device panel.** CPU, memory, temperatures, disks, pending updates, a front view of the ports (RJ45 and SFP, colored by speed, with optics readings), VLANs, VPN peers, services, DHCP pools, the devices it talks to, and its presence timeline.
- **Alerts that matter.** 52 rules: device offline, WAN gateway down, duplicate IP, links that fell to 100 Mbps or half duplex, flapping ports, low SFP signal or a hot module, a LAG member down, a new spanning tree root, full disks, hot CPUs or disks, heavy swap, a stopped service, a VPN tunnel down, a pending restart, an open Wi-Fi network, insecure services, full DHCP pools, a burst of new devices, infrastructure without a fixed IP, a configuration changed outside Omini, a device going around your DNS server, an unusual upload, a network scan, cameras and TVs on the same network as your servers, access points on overlapping Wi-Fi channels, ports open to the internet (by hand or by UPnP), and more. Each comes with a hint on what to do.
- **VLANs for the whole network.** Omini keeps the network's VLANs and applies them to your switches: put a port in a VLAN and it creates the VLAN and tags it on every switch up to the router, showing first what changes on each.
- **DNS & DHCP.** A tab in the map's menu with the DHCP servers, pools and leases and each DNS server's answers, checked every round: no DHCP answer, a rogue DHCP server, a DNS server down, slow or not resolving local names are alerts.
- **Notifications.** Telegram, e-mail, generic webhooks (signed with HMAC), Slack, Discord and ntfy, grouped per device and never repeated while an alert flaps.
- **Your map, your way.** Left-to-right or top-down layout, named and colored areas, fold any node's children into a bubble, VLAN and subnet filter, hide devices. Export to PNG, SVG, draw.io or JSON.
- **Homelab tools on every device.** Fix the IP of every switch, access point and server in one click; each device with a fixed IP gets a local DNS name on your router, AdGuard Home or Pi-hole; wake a device (Wake-on-LAN) or pause its internet from its panel; every device's configuration is backed up daily and after each change, with the differences between versions.
- **Integrations and a plugin store.** One-click plugins for OPNsense, pfSense, MikroTik, UniFi, Omada, OpenWrt, Proxmox (clusters included), Mercusys Halo, Horaco switches, AdGuard Home, Pi-hole, Docker, TrueNAS, Synology DSM and ZTE fiber ONTs. Any GitHub repository can be installed too, and plugins are short Python scripts.
- **Built for your server.** Single admin login, credentials encrypted at rest, dark and light themes, English and Brazilian Portuguese.

## Screenshots

| | |
|---|---|
| ![Device panel with CPU, memory, ports and traffic](docs/assets/screens/panel.png) | ![VLAN filter highlighting one network](docs/assets/screens/vlan-filter.png) |
| **Device panel**: health, a front view of the ports, traffic and alerts | **VLAN and subnet filter**: what belongs to a network, framed |
| ![Alerts screen](docs/assets/screens/alerts.png) | ![Device inventory](docs/assets/screens/devices.png) |
| **Alerts**: with hints, popups and a presence timeline | **Inventory**: every device ever seen, where it is connected |
| ![Integrations](docs/assets/screens/integrations.png) | ![Notifications settings](docs/assets/screens/notifications.png) |
| **Integrations**: built-in scans and plugins from the store | **Notifications**: Telegram, e-mail, Discord, Slack, ntfy, webhooks |

<p align="center">
  <img src="docs/assets/screens/map-light.png" alt="The map in the light theme" width="100%">
</p>

## Quick start

With Docker (Docker Hub `riccardoalv/omini` or `ghcr.io/riccardoalv/omini`):

```bash
docker run -d --name omini --network host --restart unless-stopped \
  -v omini-data:/data -e OMINI_NMAP=install riccardoalv/omini:latest
```

Or with Compose:

```yaml
services:
  omini:
    image: riccardoalv/omini:latest
    container_name: omini
    network_mode: host # the scan must see your LAN (ARP, mDNS, SSDP)
    restart: unless-stopped
    volumes:
      - ./data:/data
    environment:
      TZ: UTC
      OMINI_NMAP: install # installs nmap on start, for OS and version detection
```

`OMINI_NMAP=install` installs [nmap](https://nmap.org) from Debian's packages when the container starts, for operating systems and service versions; leave it out to run without nmap (Omini does not ship it: its license is not MIT).

Port 8080 taken on the host? Set `OMINI_ADDR` (for example `:8090`): with host networking there is no port mapping.

Open `http://<your-server>:8080`, create the admin account, and watch the map fill in. Then add your firewall, switches or hypervisor in **Integrations → Add integration**.

Host networking matters: in a Docker bridge network Omini only sees Docker's own network. [Installation](docs/installation.md) covers building from source, systemd, upgrades and backups.

## Documentation

| For users | For developers |
|---|---|
| [Installation](docs/installation.md) | [Writing a plugin](docs/plugins.md) |
| [Configuration](docs/configuration.md) | [HTTP API](docs/api.md) |
| [Discovery](docs/discovery.md): what the scan finds and needs | [Architecture](docs/architecture.md) |
| [The map](docs/map.md) | [Development](docs/development.md) |
| [Alerts and notifications](docs/alerts.md) | [SNMP profiles](docs/snmp-profiles.md) |
| [Integrations](docs/integrations.md): each plugin and its read-only account | [Plugin review](docs/plugin-review.md) |
| [Troubleshooting](docs/troubleshooting.md) | [Decisions](docs/decisions.md): what was decided and why |
| [Testing Omini](docs/testing.md): try it and report what you find | |

## Integrations

| Integration | How | What it adds |
|---|---|---|
| Network scan | Built in, on by default | Every device: IP, MAC, vendor, names, open ports, mDNS/UPnP models, SNMP (interfaces, traffic, LLDP, MAC tables) |
| nmap | Built in, uses the nmap on the host | Operating systems and service versions; scan one device from its panel |
| Traffic flows | Built in, listens on UDP 2055 and 6343 | Who uses the internet and where it goes, from NetFlow v5/v9, IPFIX and sFlow v5 |
| [OPNsense](https://github.com/riccardoalv/omini-plugin-opnsense) | Plugin, REST API | Interfaces, link speed and media, ARP, DHCP, gateways, health, updates, VPN, services, firewall states, SFP optics |
| [Proxmox VE](https://github.com/riccardoalv/omini-plugin-proxmox) | Plugin, API token | Nodes and clusters, VMs and containers on the right host, CPU, memory, disks |
| [Horaco](https://github.com/riccardoalv/omini-plugin-horaco) | Plugin, web interface | Ports, RJ45/SFP, counters, MAC table (switches without SNMP) |
| [Mercusys Halo](https://github.com/riccardoalv/omini-plugin-mercusys) | Plugin, local web interface | Mesh units, Wi-Fi and wired clients, bands, traffic |
| MikroTik, UniFi, Omada, OpenWrt, pfSense, AdGuard Home, Pi-hole, Docker, TrueNAS, Synology DSM, ZTE ONT | Plugins | See [Integrations](docs/integrations.md) for each one's status |

Plugins live in their own repositories and are installed from the built-in store. Each shows a publisher badge (official or community) and a trust level given by the maintainers (plug-and-play, stable, experimental or unverified), as described in [Plugin review](docs/plugin-review.md).

## How it works

```
 network scan · nmap · flows        plugins (OPNsense, Proxmox, ...)
            │                                  │
            ▼                                  ▼
 ┌──────────────────────────────────────────────────────────┐
 │ Collector: one round at a time, from the edge of the     │
 │ network to its center; counters become traffic rates     │
 └───────────────────────────┬──────────────────────────────┘
                             ▼
 ┌──────────────────────────────────────────────────────────┐
 │ Topology engine → alerts → notifications · SQLite        │
 └───────────────────────────┬──────────────────────────────┘
                             ▼
                     HTTP API → web UI
```

The core is written in **Go**: discovery, SNMP, topology, traffic and the API in one binary with the web UI (Vue 3) embedded. Vendor-specific integrations are **Python** plugins that read their config as JSON on stdin and print devices as JSON on stdout. The data contract is a JSON Schema from which both sides are generated. See [Architecture](docs/architecture.md).

## Security

- **Changes are guarded**: each one is confirmed, applied, checked and only then saved on the device, and kept in the device's history. A change that would cut Omini off a device, or cut off other network gear, is blocked unless you allow destructive changes in Settings. An integration that only reads can use a read-only account ([Integrations](docs/integrations.md) shows how).
- Login is required. The admin user is created on the first visit.
- Device credentials are encrypted at rest. Secrets are never shown again or written to logs.
- Plugins run code on your server and receive the credentials you give them, so install only plugins you trust.

## Roadmap

- More configuration changes, one at a time: a port's name, reboot
- More plugins and SNMP profiles, reviewed on real hardware
- More languages

Ideas and requests are welcome in the [issues](https://github.com/riccardoalv/omini/issues).

## Contributing

Contributions are very welcome, especially **SNMP profiles**, **plugins** and **anonymized device data** for tests. Start with [Development](docs/development.md) and [CONTRIBUTING.md](CONTRIBUTING.md).

## Credits

- Device and software logos: [Simple Icons](https://simpleicons.org) (CC0-1.0).
- App icons and catalog: [Dashboard Icons](https://github.com/homarr-labs/dashboard-icons) by homarr-labs (Apache-2.0).
- MAC vendors: [IEEE registration authority](https://standards-oui.ieee.org/) (MA-L registry).
- Device model names: [Google Play supported devices](https://support.google.com/googleplay/answer/1727131) and a [community list of Apple identifiers](https://gist.github.com/adamawolf/3048717).
- Deep scans: [nmap](https://nmap.org), when installed on the host (not distributed with Omini).
- Logos and trademarks belong to their respective owners. Omini is not affiliated with them.

## License

[MIT](LICENSE)
