# Decisions

What was decided, and why, area by area. Decisions are made by consensus
with the maintainer; "maintainer's rule" marks the ones the maintainer set explicitly.
How things work in detail is in the other guides; this page keeps the
choices and the reasons behind them.

- [Product](#product)
- [Stack and repositories](#stack-and-repositories)
- [Discovery](#discovery)
- [Identification](#identification)
- [Topology](#topology)
- [Collection](#collection)
- [Traffic and history](#traffic-and-history)
- [The map](#the-map)
- [Screens and panels](#screens-and-panels)
- [Alerts and notifications](#alerts-and-notifications)
- [Configuration changes](#configuration-changes)
- [VLANs](#vlans)
- [DNS and DHCP](#dns-and-dhcp)
- [Plugins](#plugins)
- [Specific devices](#specific-devices)
- [Operation](#operation)

## Product

- **Identity.** Zero-config discovery and identification, easy integrations,
  and a live map of the network. Docs never compare Omini to other products.
- **Omini manages devices** (maintainer's rule, replacing "read-only"): it
  maps the network and changes the configuration of the devices whose
  integration supports it. Changes are added one at a time, simplest
  first; see [Configuration changes](#configuration-changes).
- **Omini does not replace a device's own interface** (maintainer's rule,
  2026-10-12): a change belongs in Omini when it spans several devices at
  once (a VLAN on the router, the switches and the access points) or is
  easier centralized (it needs what only Omini knows: the topology, the
  catalog, every vendor at once). A setting of one device that its own
  interface already does well (a service restart, a port's speed, one access
  point's channel) stays there; settling a conflict between several access
  points is Omini's (see [Wi-Fi channels](#wi-fi-channels)). Features are for a **simple homelab** (a
  router, a switch or two, access points, a hypervisor): simple to use and
  to build, not niche or enterprise.
- **IPv6 is first-class** (maintainer's rule, 2026-10-18): wherever a device
  has IPv6, the model carries it as it carries IPv4 (device and interface
  addresses, neighbor tables, DNS records, leases, gateways, networks), and
  every plugin reports it where its API can. IPv4-only code is a gap to fix,
  not a choice.
- **IPv6 today** (decided 2026-10-18): plugins report IPv6 addresses, neighbors (NDP), DHCPv6
  leases, IPv6 default routes and AAAA records where their API gives them;
  presence and merging use NDP like ARP; the UI shows IPv6 next to IPv4. DNS
  names Omini sets stay A records (devices rotate their IPv6 privacy
  addresses); AAAA records others made are kept, never deleted.
- **Devices without an API** are inferred from what other devices see (ARP,
  DHCP, MAC tables), or read by an optional scraping plugin.
- **License** MIT. Nothing that would change that is shipped: nmap (NPSL) is
  used only when installed on the host; Fingerbank is not used (it sends data
  to a third party), nor nmap's databases.
- **Language.** Code, docs, commits and issues in English; the UI in `en` and
  `pt-BR`. The language is saved per user (`users.locale`); before login, the
  browser's is used.
- **Look.** Follows the OS theme by default (system / dark / light); color is
  for status (green / yellow / red), traffic and brand icons.

## Stack and repositories

- **Go core** (discovery, SNMP, topology, traffic, insights, API, the UI
  embedded); **Python plugins** for anything vendor- or software-specific;
  **Vue 3** + TypeScript with Vue Flow and a tree layout of our own (ELK.js
  was dropped: its placement looked untidy). SQLite, no external services:
  it must run on a Raspberry Pi.
- **The data contract is the JSON Schema** in `schema/`: Go types and the
  Python SDK's models are generated from it; CI fails when they are stale.
- **Repositories** on the maintainer's personal account (`riccardoalv`, no
  organization, maintainer's rule): `omini` and one `omini-plugin-<id>` each.
- **Releases** by release-please from Conventional Commits; the Docker image
  (amd64 + arm64, Debian slim with Python and uv) goes to ghcr.io and Docker
  Hub on each release. 1.0.0 was the first official release.

## Discovery

- **The network scan is built in and on from the first start**
  (`OMINI_AUTOSCAN`), and **single**: one per Omini (a second is refused,
  older duplicates are removed on start). Its methods can be turned off one
  by one: ARP, ping, open ports, reverse DNS, NetBIOS, mDNS, SSDP, ONVIF, web
  titles, SSH banners, DHCP fingerprints, SNMP.
- **No raw sockets needed for the basics.** ARP comes from the system's
  cache (filled by a UDP probe), ping from unprivileged ICMP sockets.
- **Ports and names are checked once per new host, then every 6 hours**, to
  keep the network quiet.
- **The routers' networks** (private subnets other integrations report, /22
  to /30, up to 16) are scanned too, routed, with "auto" (on by default).
- **The scan fits its time limit: partial result and rotation** (maintainer,
  2026-12-22; #59, #84, #82). Firewalled routed subnets (each silent address
  costs about 2 s of TCP checks) and a slow SNMP agent used to run past the
  collector's limit, and the whole scan failed, losing even the local hosts.
  Now the scan stops a margin before the limit (an eighth of it, at most
  5 s), stops what is still running and reports what it found, with a
  warning in the log naming what did not finish. The directly connected
  networks are swept whole first; addresses of routed subnets that did not
  answer ping are checked over TCP within half of the time left, the hosts
  already found there first, then the rest **in rotation** from where the
  last round stopped, so every subnet is covered over the next rounds. A
  host found there stays reported as it was until its address is checked
  again (no flapping offline). Each SNMP read has its own limit (20 s), and
  stops after 3 reads in a row get no answer (the device is then reported
  with what it answered if its interfaces were read, else with its last good
  read). **A missed SNMP read keeps the last one** (maintainer's choice,
  2027-01-01, issue #128): a host the scan still finds whose read fails is
  told with its last good read for up to 3 rounds, without its interfaces'
  counters (no traffic from numbers that did not move; the next read
  measures over the whole time), so a busy agent does not close its alerts
  one round and open them again the next (a mail each time). A host no
  longer found is not told.
  Rejected: a time limit that grows with the subnets (rounds would get
  longer than their interval) and fewer liveness ports (misses devices).
- **SNMP is a method of the scan, not an integration**: every host is probed
  with the configured read-only communities (and an SNMP v3 user, tried
  first); vendor data comes from **YAML profiles**, which a user can add or
  replace. A profile can ask for **MAC tables kept per VLAN** (Cisco).
- **DHCP fingerprints** are read by **only watching** the requests that reach
  this server (a packet socket filtered in the kernel): Omini never opens
  port 67, so a DHCP server on the same machine is untouched.
- **What each method needs** (host network, raw sockets, multicast) is
  documented and **checked at start**; the scan shows it ("On this server")
  and a "discovery is limited" alert says what is missing.
- **nmap** is a separate, single, built-in integration that runs the host's
  nmap in the background; it can also scan one device from its panel. The
  README's and the installation guide's examples set `OMINI_NMAP=install`
  (maintainer's choice, 2026-10-12): the container installs Debian's nmap on
  start, so Omini still does not ship it.
- **Flows** (NetFlow v5/v9, IPFIX, sFlow) are a single built-in integration:
  Omini only listens; exporters are configured by the user.
- **Flows answer questions, not list conversations** (maintainer, 2026-10-13):
  a list of address pairs said nothing. They become **who uses the internet**
  (the Internet screen, replacing Flows, and the internet's node), **where a
  device goes** by name (its panel), **whom it talks to** on the network
  (highlighted on the map by dimming the rest, so no lines are added and
  nothing overlaps) and three alerts (`dns_bypass`, `upload_unusual`,
  `lan_scan`). Internet traffic is a local address talking to an outside one;
  traffic on a router's WAN address is left out (after NAT it counts twice).
- **Where traffic goes in the world** (maintainer, 2026-10-14): the Internet
  screen is a dashboard (usage over time, a world map, the networks' owners,
  the busiest devices, then the list), not a list. Countries and owners come
  from DB-IP Lite (CC BY 4.0, credited on the screen), downloaded at build
  time and embedded (about 9 MB compressed), never asked online; cities are
  left out (60 MB). Per-device destinations stay a day; per-country and
  per-owner totals, with no device, a month.
- **Destination names come from the network's own DNS server** (AdGuard Home
  and Pi-hole report the lookups they answered; Omini asks Pi-hole for the
  addresses, as it logs none). The lookups stay in memory for a day; the
  per-device destinations are stored for a day; no lookup leaves the network.
  The routers' NDP tables tie IPv6 addresses to devices.
- **The scan reads the machine Omini runs on like any other host**
  (decided 2026-12-23): its ports, web titles, SSH banner and reverse DNS
  come from the same deep scan and cache as every host's (a k3s node serving
  apps through Traefik showed none before); it keeps the "self" source, its
  OS and the `omini` service, and what it announces over mDNS and SSDP is
  merged in (the exclusion came with the first scan, with no recorded
  reason). It stays out of the sweep only (ARP and ping would prove nothing).
  A page titled "Omini" is Omini's own interface, never an app, even on a
  port another app usually has. In a Docker bridge container its address is
  the container's: scanning it is harmless and finds Omini's own port, so it
  is not special-cased; host networking shows the host's ports.

## Identification

- `internal/classify` turns evidence into a type, OS, brand and product, and
  keeps the evidence. Users can override the type and the icon.
- **Icons:** homelab software shows its logo alone; other devices show their
  type with an OS or brand badge; an unknown type shows the brand's logo, not
  a question mark.
- **Smart home devices by what they do** (maintainer's decision,
  2026-12-31, issue #125): light, switch (and dimmer, relay, button), plug,
  sensor and thermostat are types of their own; a hub, a bridge or a device
  whose kind is not known stays "smart home". From every source that says
  it: the HomeKit category (`ci` of `_hap._tcp`, announced while paired
  too), the Matter device type (`DT` of `_matterc._udp`, only while the
  device can be commissioned: a paired Matter device announces no type),
  UPnP (WeMo), product names and models (Shelly, Kasa and Tapo only for a
  TP-Link, Meross, WiZ, LIFX, Nanoleaf, Nest, ecobee, tado), and the words of
  the name in English and Portuguese ("living-room-lamp", "tomada-quarto").
  Words only refine a device already known as smart home gear: a PC named
  "lamp-desktop" stays a computer; badge readers and door controllers are
  left as they are. Zigbee and Thread devices are not on the network: only
  an integration (Home Assistant, a Hue bridge) could tell them. No custom
  categories (areas and the type override already organize the map).
- **Lists embedded for offline use:** IEEE OUI (MAC vendors), Simple Icons,
  Dashboard Icons, model names (Apple identifiers, Google Play's devices).
- **A web title names an app only by a distinctive phrase**, and a title
  naming the device's own brand is its own interface, not an app.
- **DHCP fingerprints** come from public knowledge (vendor classes, a few
  parameter lists), no third-party database.
- **3D printers by their ports together** (2026-10-24): one port alone (an
  MQTT broker on 8883) names no printer; the pair only a printer's firmware
  opens does (Anycubic 9883 + 18910, Bambu Lab 8883 + 990), and Moonraker's
  7125. The scan probes these ports.
- **ONVIF and TLS certificates are evidence** (decided 2026-12-23). The scan
  sends an ONVIF WS-Discovery probe (`dn:NetworkVideoTransmitter`, multicast
  239.255.255.250:3702) with mDNS and SSDP, from the same kind of socket and
  for the same 3 seconds; replies are size-capped (one datagram; at most 64
  scopes, 8 addresses, 8 types, 128 bytes a value) and kept on the host that
  answered, inside the scanned networks only. A host that answers is a camera,
  or a video recorder (a new type, `nvr`) when its type scope or model says so;
  its hardware scope is its model, and its manufacturer or name scope
  (URL-decoded) its brand when it names a known one. When the scan already
  connects to an HTTPS port for the page title, it also keeps the leaf
  certificate's subject CN, alternative DNS names and issuer O and CN (read,
  never verified; no extra connection): they join the keyword text the
  product rules read, the issuer can name the brand (not a public authority
  such as Let's Encrypt or Amazon), and the CN or a DNS name names a host that
  has no other name, unless it is a default (`localhost`, an address, a
  wildcard, a vendor's own name such as `fritz.box`, one label only). The
  diagnostics file anonymizes certificate names and ONVIF names and locations.
  ONVIF has its own switch among the scan's methods; certificates go with web
  titles.

## Topology

The topology is a pure function of the devices integrations report (no I/O,
tested with fixtures). The rules that are easy to break:

- **A declared switch in between takes the LLDP neighbor** (maintainer's
  choice, 2027-01-02, issue #124): an unmanaged switch forwards LLDP, so the
  managed switch above lists the one machine behind it that speaks LLDP as
  cabled to its port. When a device an integration declares (a link of
  protocol `other`) is plugged into that same port and also names that
  machine, the port's LLDP link to the machine is dropped, the machine hangs
  from the declared device (not the other way round, as a declared link
  would say for a VM and its host), and what the port's MAC table sees goes
  behind it too. Nothing declared, or a declared device that does not name
  the machine: the LLDP link stays. An unknown unmanaged switch is still
  found only by the MAC table (a segment).

- **A stale neighbor entry is not presence** (agreed with the maintainer,
  2026-12-22). Routers keep ARP and NDP entries long after a host left (Linux
  collects them only above a minimum table size), which kept phones with
  private MACs online. An entry whose state is `stale` counts only with a
  second source: a MAC table, an access point's list, the network scan, or a
  DHCP lease that is still valid (its `expires_at` after the round's time; a
  lease without `expires_at`, a static one, is always valid). An expired lease
  is a host that left too. A confirmed entry from one router replaces a stale
  one from another. `failed` and `incomplete` entries (the host did not
  answer) never count and map no address to a MAC anywhere (merging, flows);
  plugins may report them as the device does. An entry without a state counts
  as before; a state outside the schema's list (Linux `noarp`, `none`) is
  left out.
- **The scan's silence outweighs a router's memory** (decided 2026-12-23).
  OPNsense's NDP table (FreeBSD keeps entries long, and its API gives no
  state) and a lease still bound kept a VM that was shut down online. The
  network scan sweeps the subnets it is directly connected to whole over
  ARP every round; when that sweep ran to the end (ARP on, the ARP table
  read, the round not cut short) it lists them on its devices
  (`swept_subnets`). A client whose IPv4 address (as the map gives it: ARP,
  else its lease) is in such a subnet, and that the scan did not see this
  round, is not present on a router's ARP or NDP entry (weak or not, with or
  without a bound lease). An access point's list and a live MAC table still
  make it present (another VLAN, a host that ignores ARP from Omini...). Only
  the address's own swept subnet counts: routed subnets are checked over TCP
  in rotation and prove nothing by silence, and a scan that failed this round
  (its source offline) sweeps nothing. A client with no IPv4 address (seen
  only in NDP) is as before. Known cost: a host that misses the one ARP
  request of a round is offline for that round.
- **A stopped guest stays under its host, offline** (maintainer's request,
  2026-12-23): a Proxmox VM that was shut down ("games") vanished from its
  host and showed as a lone offline client elsewhere (an old lease, a
  remembered switch port). A device may say `stopped: true`: its integration
  knows it but it is switched off (a stopped VM or container), reported with
  what its configuration says (MACs, name, model, vCPUs, memory) and its link
  to its host, no live readings. It merges by MAC as any device (one machine,
  one node: the old client becomes it), and its node is offline whatever the
  other sources merged into it say (a router's ARP or NDP entry, a lease, a
  switch's memory, another integration): the hypervisor knows, the others
  only remember. Only an integration that answered this round counts; a
  stopped report from one that failed is old (the guest may have been started
  since) and changes nothing. A device, not a client, so it is never
  forgotten nor hidden after the offline period; it stays while the
  hypervisor reports it.
- **A client the router sees only in ARP or NDP, on an interface cabled to
  a switch, hangs behind that switch** (decided 2026-12-23): on an unknown
  port, edge inferred, since it is physically beyond it. The interface is
  cabled to the device when exactly one piece of infrastructure (a managed or
  unmanaged device that may forward traffic, not an end device) is linked on
  it (LLDP, a MAC table, ARP) or recorded as its uplink. A WAN port's client
  still goes under its WAN; an interface the router reports as a bridge, or
  one with several devices linked, keeps the client on the router (it cannot
  tell which cable).
- **A Kubernetes cluster name never names a device** (decided 2026-12-23).
  A DNS server in a pod (AdGuard Home) answers reverse lookups of LAN
  addresses with its cluster's names: OPNsense was labelled
  `192-168-1-1.adguard.homelab.svc.cluster.local`. A name ending in
  `cluster.local`, or with a `svc` or `pod` label after a name and a
  namespace and before the cluster domain, is a pod's or a service's
  (`model.ClusterName`): the scan's reverse DNS drops it (and asks the
  gateway's DNS next), and the topology never picks it as a host name,
  whichever integration reported it (nmap's reverse DNS, a plugin).
- **One machine, one node** (maintainer's rule): a device seen by several
  integrations, or by MAC in one and by IP in another, is merged; a device
  reported without a MAC takes the one its address has (DHCP, scans, then
  ARP). A device that comes back under a new key (a new network card, so a
  new MAC) takes the history of the older entry with the same name and
  address that left the map: its first sighting, alias, type, icon, note and
  owner (2026-10-24). After addresses change (leases cleared), a local DNS
  name that is another device's name no longer names a client, and an
  offline device shows the address its MAC has now.
- **A container is the app the scan found** (maintainer's choice, 2026-10-19):
  a self-hosted app is one node, the app the port scan identified on its
  host (its icon, its name, the button to its web interface), and Docker
  adds to it what it knows: the container or Swarm service that publishes
  that port, its image, stack, state and replicas. They are matched by the
  host and the published port; nothing is vendor-specific in the core. A
  container with published ports and no app found on them becomes an app
  node of its own, with the icon of its image when the catalog knows it. A
  container with an address of its own (macvlan, ipvlan) stays a device.
  A container that stays a device (that one, a pod, one on a drawn network)
  has its image's icon too when nothing else identified it (2026-12-23).
  Containers without published ports stay a list in the host's panel. A
  Swarm service publishes its ports on every node (the routing mesh): the
  plugin reads the services from a manager, so the app on any node finds
  the service that serves it.
- **Container networks are drawn** (decided 2026-12-22): an integration may
  report a virtual network inside a host (`virtual_network`: driver,
  internal, subnets, scope) as a device under that host, and its containers
  linked to every network they are on, so a container on two networks is one
  node with two links. This replaces "a list in the host's panel" for
  running containers when the plugin draws networks (the Docker plugin's
  "Show container networks", off by default: small first); stopped
  containers stay in the host's panel. A container that publishes ports is
  still the app found on its host, and its network links move to that app. A
  network is typed `virtual_network` whatever its name says (`immich_default`
  is no Immich); a container without an address of its own is typed
  `container`. Both are told by the integration only, never chosen by the
  user as a type correction (like a segment or an app). Both fold like
  clients, and a container folds like an app even with a logo: a host with
  more children than the fold threshold gathers its networks in a bubble ("3
  container networks"), a network its containers ("12 containers"), each
  unfolded with a click. A container on two networks stays on the map while
  one of them shows it, and is in one bubble only when both fold. A link
  names the other end by its `remote_key` (a device of the same
  integration): every Docker host has a network named `bridge`, so names
  cannot tell them apart. A key that names no device (a network filtered
  out) links nothing: never by name, never to a new unmanaged node. Such a
  device (no address of its own) lends its name to no other lookup
  ("pihole" may be a real machine) and is never the root of a part of the
  map its host is in. Their addresses inside those networks are private to
  the host (the same `172.17.0.x` on every host) and are never reported as a
  device's addresses: subnets only, on the network. Open: one Docker host
  read by two integrations (its Engine API and Portainer) merges by address,
  but its networks and containers, which have no address, show twice.
- **Every device reached on a loopback address is the machine Omini runs
  on** (decided 2026-12-22): an integration reading a local API (a Docker
  socket proxy, Pi-hole on `127.0.0.1`) reports it at `127.0.0.1`, and one
  machine is one node: all such devices, whatever their names, are one node,
  which takes the one of Omini's own addresses the network sees (a lease, a
  scan, ARP; the address of the default route first, not a backup Wi-Fi) and
  so merges with that machine's node by the usual MAC adoption: the Docker
  host is the server it runs on, its networks below it. When no address of
  Omini's machine is seen (Omini in a container with a network of its own)
  they are still one node, at `127.0.0.1`. Only the address an integration
  reached a device at counts: `127.0.0.1` in a device's address list or a
  neighbor's address is that device itself and merges nothing. A tunnel on
  `127.0.0.1` to another machine is taken for Omini's machine: give the
  integration the other machine's address instead. A Docker host given by
  name is reported at the address its name resolves to; a remote one is
  matched by address like any device, and one on a network Omini does not
  scan is a node of its own, its networks still below it.
- **Every report of a machine shows** (decided 2026-10-19): a machine two
  integrations report (a NAS VM: Proxmox sees the VM, TrueNAS its system) is
  one node whose panel and alerts see both: the device's own report first (not
  its hypervisor's view of it), the rest filled from the others, ports,
  neighbors and services joined. A device reported without a MAC (a Docker
  host) whose address ARP or a lease gives to another device's MAC is that
  device. A VM or container its hypervisor or Docker host reports is never a
  `new_device`.
- **A device keeps its history when its key changes** (decided 2026-10-18):
  a managed device's node is named after its key's MAC, so a plugin that
  picks another of the device's MACs (a newer version, a stable SNMP key)
  would make it a new node. When a new device node lists, among its MACs,
  the MAC of a device the inventory knows and the map no longer has, that
  device's alias, position, history, changes, backups and areas move to the
  new node.
- **A machine with two interfaces is two nodes, each with its own address**
  (cable and Wi-Fi). Linux answers ARP for either address from either
  interface, so an ARP address leased to another MAC is ignored when the MAC
  has a lease of its own. A MAC without a lease (a static address inside the
  pool) keeps what ARP says: that is a real duplicate IP.
- **A client stays where it was last seen for sure until it is seen
  elsewhere for sure** (maintainer's rule). For sure: an access point's
  client list, alone on a switch port, behind a desk phone. Not for sure: a
  port shared with other MACs, a port towards other gear, ARP. Kept in the
  database (`attachments`) for a year.
- **The MAC table memory** keeps where each MAC was last learned for 6 hours
  (switches age idle MACs out), for clients present by other means.
- **WAN nodes are parents of their router**, one per uplink; the modem hangs
  under its WAN (seen on the WAN port, or learned in the VLAN that carries
  the uplink through the switches).
- **Proxmox guests** hang under their host when an integration says so; by
  MAC vendor alone only when the network has exactly one Proxmox host. A
  firewall running as a VM is the center of the network, not a branch of its
  host ("Runs on"). A double-NAT router is not the center.
- **A VM's passed-through card is a cable of its own** (decided
  2026-12-23): a MAC of a VM that its hypervisor does not list among the
  VM's network devices (a PCI card passed through to it: OPNsense's LAN on a
  Mellanox card) learned alone on a switch port where none of the host's
  MACs is learned is that VM's cable. The VM hangs on that port and names
  its host ("Runs on"); its declared link to the host is not drawn. Without
  it, a firewall VM behind the operator's ONT (not the center) hung below its
  host and the host's own cable to the switch put the switch below the
  host: internet → firewall → hypervisor → switch. A virtio NIC the
  hypervisor lists stays on its host's bridge even alone on a port (its
  host's MAC may have aged out there); a VM with no such card hangs below its
  host as before. Chosen over "a router or firewall guest never hangs below
  its host": the cable is what says where it is, whatever its role.
- **A bridge's MAC nobody reports is inferred only when it cannot be
  anything else** (decided 2026-12-23): the Proxmox API gives no MAC of the
  host's cards (only a `hwaddress` set in `/etc/network/interfaces`, which
  the plugin already reads), and a Linux bridge sends with its port's MAC.
  For a bridge with exactly one physical port, no MAC and no address of the
  host's (nor a VLAN on it with one), on a switch port where that bridge's
  guests' NICs are learned and nothing else but one universally administered
  MAC no device reports, that MAC is the bridge's: the host's (one machine,
  one node), not a client of its own. Two unknown MACs there (gear between
  the switch and the host), a known device's MAC, candidates that disagree,
  the MAC learned on a port without the guests, or one MAC two bridges could
  be: nothing is inferred and it stays a client. It only joins the host
  after the host is placed, so it never moves the host.
- **The center is the device with the real internet uplink**, whatever its
  role: a firewall whose WAN is an address in another managed device's LAN
  (behind the operator's ONT or router) hangs below that device's LAN port,
  and the operator's device, with the internet above it, is the root. Among
  devices with a real uplink, firewalls still come before routers.
- **End devices on LLDP** (a desk phone, a server running lldpd) are clients,
  not network gear; the computer behind a desk phone hangs from the phone.
  VRRP/CARP virtual MACs are never clients.
- **An unmanaged switch beside a device** is drawn when a switch port has
  clients the device behind it does not list as its own, or (decided
  2026-12-22) when that device is positively an end device: no role from its
  integration, no client list, and classified as a type that forwards no
  one's traffic (a printer read over SNMP, a camera, a TV, a UPS...). Role
  unknown alone is not enough: SNMP reports Hyper-V and ESXi hosts,
  appliances and bridged ONTs that way, and they keep what is seen only on
  their port (their VMs), like a server.
- **A segment with one switch is that switch** (decided 2026-12-22). When
  exactly one online device among an unmanaged segment's devices has the
  type switch (the classifier's or the user's), it takes the segment's place
  on the port, as an unmanaged device, and the others hang below it. No
  switch, or several, keeps the segment; an offline device the inventory
  puts back never takes it. The inventory records the map as drawn (the
  switch on the port, the segment not seen), the "Likely unmanaged switch"
  info alert moves to the switch, and "Unknown neighbor" stays for what LLDP,
  CDP or MNDP announced. A name or "hidden" given to the segment does not carry
  over. Known limit: the identified switch may not be the one on the port (a
  dumb switch without a MAC of its own can sit in front of it).
- **LLDP beats CDP and MNDP on a port** (decided 2026-12-22): bridges
  forward CDP and MNDP, so a port sees every switch and access point behind
  the next one (a MikroTik mesh); LLDP is never forwarded. On a port that has
  an LLDP neighbor, the CDP and MNDP neighbors are not links, but their nodes
  stay on the map (a device only CDP sees, behind a switch that floods it, is
  not lost). It applies on the side that has LLDP only.
- **A link to a tunnel's end lands on its interface** (decided 2026-12-22):
  a declared link (`protocol: other`) without a `remote_port` whose
  `remote_ip` is the address of one interface of the device it names is on
  that interface. A host on another site names the router's end of the
  tunnel it is reached through (`10.99.0.2` on `wg-vps1`) and hangs under
  that interface. The device's main address (its host, or its first address
  when the host is a DNS name) says nothing about the port, and an LLDP, CDP or
  MNDP neighbor without a port gets none from its address.
- **Port-channels** are uplinks when a member is; a **site-to-site VPN** gets
  a dashed link between the two routers, each site keeping its own internet.

## Collection

- **Rounds** (maintainer's rule, so the map never mixes data of different
  ages): one integration at a time, **from the edge of the network to its
  center** (access points and servers, then switches, then the router;
  built-in discovery last); the map is built once, at the end. One interval
  for every round (15 s to 24 h).
- **An integration that fails keeps its last good data** (its devices shown
  offline) and never stops the round.
- **"Run a round now"** on the Integrations screen (no "Run now" per
  integration, maintainer's rule) runs a whole round skipping caches; the
  map's "Refresh now" runs an ordinary one.
- **Detected devices are kept until deleted, or forgotten when the user asks**
  (decided 2026-12-22, replacing "kept forever, manual cleanup"): clients
  offline for more than N days (Settings → Map: 1 to 365, off by default)
  leave the inventory, by default only those with a private (locally
  administered) MAC. Checked once an hour, deleted as **Delete selected**
  does; a forgotten device that returns is new (history and first seen start
  over, it may raise `new_device`). Only time Omini was collecting counts:
  nothing is forgotten before the running Omini has collected for N days
  (a restart starts over), nor a client whose last place is a device whose
  integration is failing. Never forgotten: anything not a client, virtual
  machines and containers (hypervisor and container engine MAC prefixes),
  and a client with anything the user set (alias, note, owner, hidden, type
  or icon, a dragged position, an area, a DHCP reservation, a paused
  internet, a local DNS name). Changing the setting first shows how many
  devices, and which, it would forget, and asks.
- **Offline clients stay on the map, dimmed,** for an hour by default; 24
  hours or 7 days in Settings → Map (decided 2026-12-22), so sleeping phones
  stay visible. After that they are hidden from the map, kept in the
  inventory.
- **Presence**: a device that disappears gets its "left" event only after
  `max(3 × round interval, 5 min)`; a new install's first scans are not "new".

## Traffic and history

- **Rates from counters** (difference between two rounds ÷ time; resets skip
  a round; a rate above twice the port's speed is a glitch).
- **Traffic is shown on the devices** (a ↓/↑ badge), links show their speed
  and port name. The flow animation on links was removed (maintainer's rule).
- **History**: per minute for 24 hours, the hourly average and peak for a
  year; a chart opens from a link, a port, a Wi-Fi client or a WAN.

## The map

- **Left to right by default** (top down is a toggle, with leaf children
  packed in a grid); positions are saved per orientation.
- **A tidy tree of our own**: each subtree in its own band, siblings in model
  order (by port, then name). **Nothing may overlap**: nodes, link pills and
  areas they do not belong to (checked in a headless browser).
- **Every node can fold its children** into a bubble (maintainer's rule);
  clients fold automatically above a threshold (8). Expanding or folding
  keeps the node still on screen.
- **Areas are strict** (maintainer's rule): an area holds its members and
  everything below them, and nothing else; a device belongs to one area; an
  area may sit wholly inside another, never partly over it. Areas follow
  their members, can be hidden, recolored (any color) or folded.
- **Every VLAN and subnet is an area on the map** (maintainer's decision,
  replacing "a filter, not areas" and a networks view of cards he turned
  down): the networks are seen at once inside the topology. They are strict
  like any area; a device in several networks (router, trunk switch, access
  point with many VLANs) stays outside them all, a client's own address
  decides its network before the VLAN of its link, and a device in an area
  the user drew stays there. They are not stored, follow their devices and
  can be turned off in the menu's VLANs tab. The filter still highlights one
  network and zooms the map to it.
- **Reset layout keeps what is folded** (maintainer's rule, 2026-12-23,
  replacing "Reset layout simplifies"): it only forgets the positions and lays
  the map out again; what the user folded or unfolded stays as it is.
- **Unfolded clients are tables** (maintainer's decision, 2026-12-23, after
  Meshwork's map): under a node with two or more of them, its clients go in a
  card with one link and a row per client (name, address, its port and speed
  or its Wi-Fi band and signal), in port order, instead of a card and a link
  each, which crossed and piled up. Fewer than six share one table (named
  after their kind when they are all alike); from six on there is one per kind
  (computers, phones and tablets, TV and media, cameras, printers, smart home,
  apps and containers), and kinds with one client share "other devices". A
  table never crosses an area's border. Leaves with one parent only:
  infrastructure (servers, NAS, hypervisors, VMs) and anything with children
  keep their own card and link. A client's dragged position is not kept: it
  moves with its table.
- **A smart home table is split by kind** (maintainer's decision,
  2026-12-31, issue #125): when it holds more than one kind, its rows go
  under a heading per kind (lights, switches and dimmers, plugs, sensors,
  thermostats, air conditioners, appliances, solar inverters, UPS, other
  last), always, with no button to turn it off. A table of one kind has no
  headings.
- **Wi-Fi networks** are mini nodes between an access point and its clients
  (a click folds them).
- **Export** to PNG, SVG, draw.io or JSON, always of the whole map expanded,
  in the theme and orientation chosen.

## Screens and panels

- **No pinning** (maintainer's choice, 2026-10-12): pinning a device on the map
  (never folded into a bubble) was removed as not useful; servers and other
  infrastructure still stay out of bubbles.
- **Screens:** Map (home), Alerts, Integrations, Settings; Internet only while
  its integration is on. VLANs and DNS & DHCP are tabs of the map's menu, not
  screens (maintainer's rule). **The device list is a drawer on the map**, and the
  **plugin store a modal in Integrations** — not screens (maintainer's rules).
- **The map's menu** (hamburger, top left) opens that drawer in four tabs:
  Devices (with the offline and hidden switches), People, VLANs (the VLANs and
  subnets: a click on one highlights it and zooms to it; the networks' areas
  switch) and DNS & DHCP. No filters tab and no filters in the toolbar
  (maintainer's rule); a dot on the menu says the map is filtered.
- **The device panel** slides over the map: summary, health (CPU, memory,
  temperatures, disks, updates), a front view of the ports (click a port for
  its card), the device's extras (services, VPN peers, DHCP pools, firewall
  states, VLANs, SFP optics), "Talks to", alerts and presence.
- **A note per device** (decided 2026-10-18): free plain text (up to 1,000
  characters, no formatting) at the top of the device panel, saved when the
  field loses focus. It lives in the inventory, so it stays while the device
  is offline or has left the map. The map node shows a note mark, the device
  list's search matches it and the JSON export carries it; the diagnostics
  file never does (a note may hold names or passwords).
- **Settings** is a menu of sections; it has no plugin list (maintainer's
  rule). Port descriptions are stored in Omini, never written to the device.
- **People** (decided 2026-10-18): a person is a name and the devices they
  own (a device has at most one owner), set from the device's panel or the
  People tab of the map's menu (a fourth tab, next to Devices, VLANs, DNS &
  DHCP). A person is **home** while one of their phones, tablets or
  wearables is online. **Pause a person** pauses every device of theirs that
  can be paused, after one confirmation, through the same `pause.set` per
  device (each in its history). The Internet screen sums each person's
  devices. People are kept in the store (forward-only migration), never in
  the diagnostics file.
- **API tokens and MCP** (decided 2026-10-18): Settings → **API tokens**
  creates a named token, shown once, stored hashed, with its last use;
  tokens are read-only. They authenticate the HTTP API's GET routes and the
  **MCP server** at `/mcp` (streamable HTTP), whose tools only read: the
  map summary, devices (search, one device with its note, ports and alerts),
  alerts, VLANs and networks, DNS and DHCP, internet use, people. No tool
  changes anything: changes stay confirmed by the user in the UI.

## Alerts and notifications

- **Rules are pure functions of the topology** returning keys and
  parameters; **texts are translated in the UI**, never built on the server.
  An alert opens, refreshes and resolves by its key.
- **A read-only file system is no disk** (maintainer's choice, 2027-01-01,
  issue #128): an access point's or a router's root is its firmware, mounted
  read only and always 100 % full, and raised a critical `disk_full`. The
  SNMP read leaves out every file system `hrFSTable` says is read only
  (`hrFSAccess`), whatever the device. Agents without that table are read as
  before.
- **A device DHCP moved** (decided 2026-10-24): when an integration fails
  and the network (a router's ARP or DHCP leases) sees its device's MAC at
  another address, `device_offline` (or `integration_failed`) carries
  `moved_from` and `moved_to` and says the device answers there now. Only an
  address field holding an IP counts (a hostname is DNS's business), and only
  a device that was at that address in the integration's last data (a
  controller's devices have addresses of their own). The alert and the
  integration's row have a "Use <address>" button: one confirmation, then the
  host part of the integration's address is replaced (scheme, port and path
  kept), saved with the usual validation, and that integration is read again
  at once, like a change, so the map shows it back (not a "Run now"). Omini
  never changes the address by itself.
- **Offline after two failed rounds** (maintainer's choice, 2026-10-12): a
  device whose integration failed once shows offline on the map at once, but
  `device_offline` (and `integration_failed`) opens only when it fails a
  second round in a row: a device busy for a moment (a Mercusys unit cutting
  an answer short) is no critical alert.
- **One offline alert per host** (decided 2026-12-22): a device below an
  offline device of the same integration (a host's container networks and
  containers) raises no `device_offline` of its own; the host's alert speaks
  for them. When the host stays online through another merged source, its
  containers alert one by one, and an alert already open is kept when the
  host goes offline after it (resolving it would tell it is back). The rules
  get the keys of the open alerts for that.
- **A stopped guest raises no offline alert** (decided 2026-12-23): the user
  shut it down, nothing went wrong. Neither does anything hanging below it
  through offline devices (an integration inside the VM, Docker, that fails
  because the VM is off, its container networks and containers), nor that
  integration's `integration_failed` (its devices are on the map). Kept
  narrow: only `device_offline` is skipped; presence still records the guest
  leaving, and a guest that is offline without its hypervisor saying it is
  stopped alerts as before.
- **Popups** (maintainer's rule) for open critical and warning alerts, each
  with what to do; closing one hides it until it comes back.
- **Fast Ethernet** warns about wired end devices at 100 Mbps, but not about
  devices made with such a port (cameras, UPSes, air conditioning, badge
  readers and other smart home gear, appliances, solar inverters, desk
  phones; maintainer's rule). Memory alerts are not raised for VMs.
- **IoT beside servers** (`iot_with_trusted`, info; decided 2026-10-18):
  cameras, TVs, media players, speakers, smart home gear, appliances, air
  conditioners and solar inverters on the same network (VLAN, else subnet)
  as servers, NAS, hypervisors, VMs or computers. One alert per network,
  never per device. Printers, game consoles, desk phones and phones are left
  out (they usually live on the main network). Only once the network uses a
  VLAN besides 1: without VLANs there is nowhere to move them. A type the
  user corrected counts as corrected; hidden devices do not count.
- **Alerts from data Omini already has** (decided 2026-10-18):
  `service_stopped` (warning: a service that is enabled is not running);
  `vpn_down` (warning: a VPN peer that was connected in the last 24 hours is
  not any more; peers that never connected, such as a road warrior's phone,
  are not told); `reboot_pending` (info: a device asks for a restart, even
  without a pending update); `wifi_open` (warning: a Wi-Fi network without a
  password; info when it puts its clients in a VLAN of its own, the usual
  guest network); `hot_sensor` (warning: a disk above 55 °C or a board
  above 80 °C; CPUs keep `hot_cpu`); `high_swap` (warning: swap above 50 %).
  A gateway that is down but not tied by name to a WAN interface is told as
  `wan_down` too. A VPN tunnel that is down is drawn dashed in red.
- **Exposed to the internet** (decided 2026-10-18): routers report their
  port forwards (`Device.port_forwards`: protocol, external port or range,
  internal address and port, source, description, on or off, and whether
  UPnP or NAT-PMP made it); the network scan asks the router's UPnP gateway
  (IGD) for its mappings too. `port_forward` (info) for each enabled
  forward, open while it exists; `upnp_forward` (warning) for one a device
  opened by itself through UPnP or NAT-PMP. The router's panel lists them in
  an **Exposed to the internet** section. Omini never changes them.
- **Insecure services** (decided 2026-12-23): `insecure_service` alerts only
  on services that have no authentication by default or send passwords in
  clear text: Telnet 23, FTP 21, VNC 5900/5901, the Docker API without TLS
  2375, Redis 6379, Memcached 11211, Elasticsearch 9200, MongoDB 27017,
  IPMI 623 (TCP) and TR-069 7547, plus a network device's admin page served
  only over HTTP (as before). SMB, MQTT, RDP and SQL databases (MySQL,
  Postgres, MSSQL) stay out: normal in a homelab, and they have passwords.
  One alert per device and port, with the service's own tip. Warning, but
  critical for Docker 2375 (root on the host); Redis, Memcached,
  Elasticsearch and MongoDB stay warnings, as an open port does not prove
  the data is open (protected mode and newer versions' defaults refuse). The
  network scan probes those ports by default (none read as a web page), about
  0.7 s more per firewalled new host, once per deep scan. Omini's own host is
  not left out: an open Docker API there is as dangerous as anywhere.
- **Alert thresholds the user sets** (agreed on 2026-12-22):
  `interface_errors` fired on any error grown since the last round, which on a
  busy Wi-Fi radio (a MikroTik counting a few undecodable frames each round)
  is a constant warning. It now alerts on a **rate**: errors per minute over
  the last round (the counters' growth divided by the time between the two
  collections; a round under half the round interval, a refresh seconds after
  a round, is not judged alone and keeps the last round's count, so it neither
  opens nor resolves the alert), from 10 a minute on a wired port and 120 on a
  radio (an interface whose type is `wireless`, whose tip is about
  interference and signal, not the cable). Packet counts would give a
  fraction, but the schema has none; a rate needs nothing new from the
  plugins. Settings → Alert thresholds sets those two (0: never), the weak
  Wi-Fi signal, disk, CPU and CPU temperature warning and critical levels and
  the slow uplink speed, with the old constants as defaults; high CPU still
  needs 5 minutes above the warning level the user set. Stored as one
  `alert_thresholds` setting (JSON; a field it lacks keeps its default, a
  value that no longer validates falls back to the defaults); the rules get
  them in `insights.Input.Thresholds` and stay pure. Validated in the UI and
  at the API (ranges, warning below critical, speeds from a list), which
  answers a field and a code the UI words; changes are saved one at a time.
  Left out: memory, swap, saturation and the rest (fixed until someone needs
  them), and per-device or per-interface overrides.
- **Alert types turned off, and Dismiss all** (2026-12-28, a user with 50
  alerts): every alert type (an alert's `rule`, as raised: `wan_down` and
  `wan_degraded` rather than `wan_status`, `upnp_forward` apart from
  `port_forward`) can be turned off in Settings → Alerts → Alert types. The
  list is `disabled_rules` in the same `alert_thresholds` setting and
  endpoint (types no rule raises any more are dropped when read, unknown ones
  refused when saved; **Reset to defaults** of the thresholds leaves it).
  `insights.Evaluate` drops those types, so, as when a threshold is raised,
  their open alerts resolve on the next round; the collector sends nothing
  about a type turned off, neither openings nor those resolutions (the user
  asked for silence). Whole types only: per-device or per-port muting stays
  out. **Dismiss all** in the Alerts list dismisses, in one call
  (`POST /api/alerts/dismiss`, by severity), every open alert the list
  shows; dismissing is undone one by one ("Show again"), so it asks no
  confirmation.
  - **The list of types is checked against the source**: running the rules
    over a fixture only sees what the fixture triggers, so a test
    (`internal/insights/emitted_test.go`) reads the package's code and
    follows every rule name given to an insight (literals, variables, a
    forwarder's parameter, a function literal's results). A name missing
    from `Kinds()`, a type no rule raises, or a form the test cannot follow
    fails it.
- **Muting a device** (maintainer, 2026-12-28): **Mute** in the device panel
  silences every alert of the device (no per-type-per-device) for 1 h, 8 h,
  24 h, 7 days or until unmuted, and ends by itself. The effect is a
  disabled type's: not raised, not notified, open alerts resolve silently on
  the next round; after the mute, alerts that come back are new and notified
  (cooldown applies). Stored in the `alert_mutes` table by map node id (the
  alerts' `node_id`), moved with the node when its id changes, read each
  round (mutes that ended are deleted); a muted client is never forgotten.
  The rules stay pure: `insights.Input.Muted` and `EvaluateSplit`, which
  answers what it silenced so the collector drops those changes from the
  notifications. "The device" is the alert's node, plus: a link alert whose
  port is the upstream device's (`slow_uplink`, `fast_ethernet` carry it in
  `Insight.Involves`, not stored) is muted by either end; an app (`app`
  node) is muted with the device it runs on. Clients, virtual machines and
  containers, and segments behind a port are devices of their own (muting
  an access point does not silence its clients' weak signal), and alerts
  with no node (a failing integration, channel plans, bursts) are never
  muted by a device. The map's muted mark comes with `/api/topology`
  (`mutes`, read live, so a mute shows at once); Settings → Alerts lists the
  muted devices.
- **Notifications**: Telegram, e-mail, Slack, Discord, ntfy and webhooks; one
  message per channel per round, a **card per device** with its details, what
  to do and a link to it (maintainer's rule: informative, and no emoji — the
  color says the severity). A flapping alert is not sent again within 30
  minutes. Events (a restart, new devices) are never sent as resolved
  (maintainer's rule: their end is no news). "Send a test" sends an example.

## Configuration changes

The interface stays as simple as possible (maintainer's rule): a change is a
button where the thing is, not a configuration screen.

- **Always available.** No switch turns changes on: a device whose
  integration supports a change shows it.
- **Vendor-neutral changes.** The core knows a short list of changes
  (`port.enabled` first); a plugin declares the ones it supports in its
  manifest and the UI shows only those. Vendor-only features stay in the
  device's own interface.
- **A port can be enabled or disabled when its integration reports its
  state** (`enabled`): a plugin that cannot change a kind of device (a UniFi
  access point) leaves it empty, and no button shows there. Today: the network
  scan (SNMP), Horaco, MikroTik, UniFi, Omada and OpenWrt.
- **Apply, verify, save.** The plugin applies the change, reads the device
  again to confirm it took effect and the device still answers, and only then
  saves it to the startup configuration. A change that lost the device is
  never saved: a reboot undoes it.
- **The map updates at once**: the device read after the change replaces its
  data on the map. This is part of the change, not a "Run now".
- **One short confirmation** for an ordinary change ("Disable port 5
  (NixOS-Laptop)?").
- **The device panel shows little** (maintainer's rule): the alerts, the ports
  and the connected devices; the rest (details and health, identification,
  changes, activity, traffic, VLANs, services...) folds to its title and a
  summary, and the sections the user opens stay open. The port card has one
  action (enable or disable) and a pencil to rename the port; what is connected
  opens from the list of connected devices.
- **Destructive changes are blocked by default** (maintainer's rule): only
  those that hurt the network as a whole: cutting Omini off (the port where a
  device learned Omini's MAC, or that leads to Omini's node) or cutting the
  network off the internet (a device's uplink, a port where it learned the
  router's or firewall's MAC, or that leads to one). Taking a device off the
  network (an access point, a server, another switch) is an ordinary change.
  Settings has **Allow destructive changes** (off by default); with it on, a
  destructive change asks twice.
- **SNMP devices** are changed through IF-MIB `ifAdminStatus` (ports on and
  off) and Q-BRIDGE-MIB (VLANs: `dot1qVlanStaticTable` names, egress and
  untagged port lists, row status; `dot1qPvid`) with a write community (or
  the v3 user). A port joins its new VLANs before it leaves the old ones. SNMP has no standard save: the change lasts as
  the device keeps it (most switches save on their own); a vendor save through
  SNMP profiles waits until a profile needs it.
- **Where Omini runs** is detected, never asked (maintainer's rule): the node
  whose MAC or address is one of this machine's interfaces. In a container
  with a network of its own the network sees the host instead, and Omini is
  not found: then only the way to the internet is protected.
- **History.** Every change (when, what, before and after, success or the
  error) is kept for a year and shown in the device panel under **Changes**.
  A change one device makes for another (a reservation, a pause, a DNS name
  or a Wake-on-LAN on the router or DNS server) is in both histories (decided
  2026-10-18). A refusal repeated as it was is kept once, and Omini's
  automatic retries (DNS names, a paused device's new address) wait longer
  after each refusal, up to 6 hours.
- **A plan stops at the first failure**: a change applied to several devices
  (a VLAN, Wi-Fi per VLAN, Wi-Fi channels) goes one device at a time; the
  first that refuses stops it, and those already done stay.
- **A disabled port** shows as "Disabled" (not "No link") with an **Enable**
  button; the client that was on it stays there, offline.
- **Not planned** (maintainer's rule): jumbo frames, port mirroring, rate
  limits, QoS, IGMP snooping and DHCP snooping; and, decided 2026-10-11,
  **firmware updates, factory reset, device passwords, the management IP and
  HA pairs** (OPNsense/pfSense CARP sync): Omini does not change them, they
  stay in the device's own interface. Other risky changes (LAGs, global STP,
  restoring a backup) wait for a later decision.
- **Order**: enable/disable a port (done: SNMP, Horaco, MikroTik, UniFi,
  Omada, OpenWrt), then VLANs (below), the port's name, rebooting a device,
  configuration backups with history, then reading STP, LAGs and SFP modules
  into the map and alerts.

### Wi-Fi channels

Decided 2026-10-18, not built yet. One access point's channel stays in its
own interface; Omini settles a conflict between several, because only it sees
every access point of every vendor at once.

- **An alert finds the conflict**: two access points of the network on the
  same or overlapping 2.4 GHz channels, or one on a channel other than 1, 6
  or 11. Every access point of a network is taken to hear the others (a
  homelab is one house; plugins do not report what each radio hears).
- **2.4 GHz only, at first** (small first): three channels that do not
  overlap (1, 6, 11), 20 MHz. 5 GHz (widths, DFS) waits for a later decision.
- **Resolve** is a button on the alert. It shows a plan for every access
  point involved before anything changes: it keeps the ones already on a
  free channel, moves as few as it can, and moves the one with fewest clients
  first. More than three access points share the three channels evenly.
- **Never a DFS channel**, and never a width other than 20 MHz.
- **Auto channel is left alone**: an access point whose channel is automatic
  (a UniFi or Omada controller on "auto") is not moved, since its controller
  would move it back; the alert says so. If every access point involved is on
  auto, there is no button.
- **Mesh is left alone**: an access point with a wireless uplink (a mesh
  unit) is never moved, not even with destructive changes allowed: a new
  channel can drop its backhaul and the unit with it.
- **One access point at a time**: apply, check that it answers and its radio
  is up on the new channel, save, then the next. One that fails stops the
  plan; those already done stay (each is a valid state on its own).
- **Clients reconnect** for a few seconds. The confirmation says how many
  clients each access point has; when the browser asking is one of them, it
  says so. It is an ordinary change, except when Omini's own machine is on
  that access point's Wi-Fi: then it is destructive (it cuts Omini off).
- **Plugins** report each radio's band, channel, width, whether the channel
  is automatic, and declare the change `wifi.channel` in their manifest.
- **Model**: `Device.radios` (name, band, channel, width in MHz, whether the
  channel is automatic, transmit power) and `Device.wireless_uplink` (a mesh
  unit); change `wifi.channel` `{radio, channel}`.

## VLANs

VLANs are managed for the whole network in one place (maintainer's rule):
Omini keeps the network's VLANs and applies them to the devices, switch,
access point and router alike.

- **Omini is the source of truth.** The first time, it imports the VLANs the
  devices already have into the network's catalog (id, name, color, subnet).
  From then on VLANs are created, renamed and deleted in Omini, which applies
  them to each device. A device that differs from the catalog (changed by
  hand) raises an alert.
- **Ports**: access (one untagged VLAN) and trunk (tagged VLANs, with or
  without a native one), only with VLANs of the catalog. The port's VLANs are
  a vendor-neutral change (`port.vlans`).
- **The path is automatic.** Putting a port in a VLAN creates the VLAN on
  every switch on the way to the router and tags it on each uplink, from the
  map. Omini shows what it will change on each device before asking for one
  confirmation.
- **The same protection**: changing the VLANs of the port Omini comes
  through, or of the way to the internet, is destructive.
- **Changes** `vlan.set` (create or rename) and `vlan.delete` (never VLAN 1,
  nor one a port still uses), next to `port.vlans`. Adding a tagged VLAN to a
  protected port is not destructive; changing its native VLAN or removing one
  is.
- **Phases**: first the catalog and the switches (Horaco, the maintainer's,
  tested for real; then MikroTik, UniFi, Omada, OpenWrt and SNMP), then the
  router (below). Done: `port.vlans`, `vlan.set` and `vlan.delete` on SNMP
  (Q-BRIDGE-MIB), Horaco, MikroTik, UniFi, Omada and OpenWrt; only Horaco is
  tested on real hardware, the others against the devnet and the vendors'
  documented APIs.
- **A switch mode is never turned on by Omini**: when VLAN changes need the
  device's VLAN filtering (MikroTik, OpenWrt) and it is off, the change is
  refused with where to turn it on in the device's own interface.
- **Vendor shapes stay in the plugin**: VLANs that belong to a whole site
  (UniFi, Omada) change every switch of the site at once; Omada ports take
  VLANs through port profiles (an equal one is reused, else an "Omini …" one
  is created; existing profiles are never edited) and always have a native
  VLAN; UniFi and Omada networks with a gateway are deleted in the
  controller itself.

### Phase 2: a VLAN is a whole network

Omini should be an almost perfect interface to set up VLANs on switches and
routers (maintainer's goal): creating one is a single short form, and Omini
does the rest on every device.

- **A VLAN in the catalog is a network**: id, name, color and, when the
  network has a router Omini can change, its **gateway** (address and
  prefix, e.g. 192.168.30.1/24, suggested from the id), its **DHCP** (on by
  default, the range suggested as .100 to .250), its **access** and its
  **discovery** (mDNS). Without such a router a VLAN is just a VLAN on the
  switches, as in phase 1.
- **Access**, one choice per VLAN (maintainer's choice, over "always
  isolated" and free rules): **Internet only** (the default: internet, no
  other network), **Whole network** (internet and every other network) and
  **No internet** (its own network only, e.g. cameras). Omini writes the
  firewall rules for it; finer rules stay in the router's own interface.
- **The router does it all in one change** (`network.set`): the VLAN
  interface on the router's port toward the switches, its assignment and
  gateway address, the DHCP range (with the gateway as DNS) and the access
  rules. It is applied, verified and saved like any change; `network.delete`
  undoes all of it. OPNsense first, through its API: 26.7 or later (interface
  assignments came to the API in 26.7); an older one gets a note to do it by
  hand, as phase 1 does today. Then pfSense (REST API package v2), MikroTik
  (RouterOS REST) and OpenWrt (uci with rollback), with the same three access
  choices written as each one's rules, marked "Omini:". A plugin with no
  undo of its own (MikroTik) undoes its writes itself when the check fails.
- **What exists is imported and can be changed** (maintainer's rule, over
  "only what Omini created"): the router's networks (each VLAN's interface,
  gateway, DHCP range and mDNS) come into the catalog the first time, and
  any of them can be changed from Omini. The untagged LAN is VLAN 1's
  network. Access is read from the network's rules: rules that match one of
  the three choices show it; others show **Custom**, kept as they are until
  a choice is picked, which replaces that network's rules (the form says
  so). The WAN's VLANs (an operator's PPPoE VLAN) are not the network's: they
  are never imported nor shown.
- **The network Omini is in is protected**: changing its gateway or prefix,
  giving it No internet or deleting it is destructive (blocked by default,
  asked twice when allowed).
- **Switches on demand** (maintainer's choice, over carrying every VLAN on
  every uplink at once): creating a VLAN changes the router only; a switch
  gets the VLAN, and the way to the router its tag, when one of its ports is
  put in it (phase 1's plan).
- **Ports from the VLAN** (maintainer's choice): opening a VLAN shows the
  front of every switch that can change VLANs; a click on a port goes out →
  in the VLAN (access) → tagged (trunk) → out, with the plan shown before
  applying. The port's card keeps its "Change VLAN".
- **Also in this phase** (maintainer's choice): **IP reservations** (a fixed
  address for a device, from its panel: `reservation.set`/`reservation.delete`
  on the router), **moving a device to a VLAN** (its panel: the port it is on
  changes, with the plan), **discovery between VLANs** (the router's mDNS
  repeater for the VLANs that ask for it; OPNsense needs its os-mdns-repeater
  plugin, MikroTik RouterOS 7.16; pfSense and OpenWrt have none Omini can
  drive, so their networks report it unknown and the form hides the switch) and **Wi-Fi per VLAN** (a network name per VLAN on the access points
  that can: UniFi, Omada, OpenWrt; Mercusys cannot).
- **VMs and containers in VLANs**: a guest's virtual NIC is a port whose
  VLANs (Proxmox's tag and trunks) Omini changes like a switch port's; the
  hypervisor's bridge must be VLAN aware (set by hand: Omini never changes a
  host's network), and the plan goes on through it to the switch port the
  host is on. A device Omini cannot change on the way (a hypervisor, a dumb
  switch) is a note, not the end of the plan.
- **Deleting a VLAN** removes it from the router and the switches; with
  devices still in it, the confirmation says how many lose their network. It
  is not destructive in Omini's sense (Omini and the internet stay up).
- **Order**: the network in the catalog and OPNsense's `network.set` (with
  the devnet's OPNsense taking writes), the VLAN's port panel, reservations
  and moving a device, mDNS, then Wi-Fi per VLAN; the other switch plugins'
  `port.vlans` in between as they come.

## Homelab tools

Features the maintainer chose (2026-10-11 and 12) for a simple homelab, all
built on 2026-10-12: each spans several devices or is easier centralized (see
[Product](#product)). Order of work: fixing addresses, DNS names,
Wake-on-LAN, pausing the internet, STP and LAGs, then backups. Only Horaco is
tested on real hardware; the plugins' READMEs list what was taken from the
vendors' documentation. Each follows [Configuration changes](#configuration-changes):
declared by the plugin, confirmed, applied, verified, saved and kept in the
device's history. **Fix IP, Wake and Pause internet are buttons on the
device's panel** (maintainer's rule); fixing addresses also has a button
for many devices at once.

### Fix the infrastructure's addresses

- **On the device's panel**, the **Network** section's "Fix IP" (there since
  phase 2) keeps the current address and, with it, the DNS name below.
- **One button for many**, "Fix infrastructure IPs", in the map menu's **DNS & DHCP**
  tab, opens a list of the devices that still get their address by DHCP
  (their MAC is in a router's leases and has no reservation) and whose type
  is infrastructure: switch, access point, server, NAS, hypervisor, virtual
  machine, printer and UPS. Each has a checkbox (all on); other devices can
  be added from the same list. Applying makes one `reservation.set` per
  device on the router that serves it, each its own change in the history.
- **The current address is kept** (maintainer's choice, over "always outside
  the pool"): nothing changes for the device. When the router refuses a
  reservation inside its DHCP range (pfSense with ISC), Omini proposes a free
  address outside the range, shown in the list before applying, and says the
  device takes it at its next lease renewal.
- **Only a router that serves DHCP** on the device's network is asked
  (decided 2026-10-18). A device leased by a server Omini cannot reserve on
  (Pi-hole, AdGuard Home) is listed with that server, to fix there.
- **Omini's own host is never given another address** (it would move Omini
  away from its users): it is left out of the list, and from its panel a new
  address needs destructive changes allowed.
- **Alert** `infra_dynamic_ip` (info): an infrastructure device on DHCP with
  no reservation, with the same button.
- Needs nothing new from the plugins: OPNsense, pfSense, MikroTik and OpenWrt
  already have `reservation.set`.

### Local DNS names

- **A device with a fixed address gets a name** (maintainer's choice, over
  every named device): `<name>.<domain>`, the name as Omini shows it in
  lowercase with spaces as dashes (`nas`, `living-room-ap`). Fixing an
  address creates it, renaming the device changes it, freeing the address
  removes it. The device's panel shows the name next to the address, and the
  name can be edited or turned off per device.
- **The domain** is the one the router already hands out (its system or DHCP
  domain); without one, `home.arpa` (RFC 8375). Settings can change it.
- **Where the record goes**: the DNS server the device's network hands out
  by DHCP, which Omini already reads. If it is **AdGuard Home** or
  **Pi-hole** (new plugins, maintainer's requirement), the record goes there;
  if it is the router, to the router. One server per network; Omini never
  writes the same name to two.
- **Two devices, one name**: a name the user chose beats a device's own,
  then the lowest MAC keeps it; the other gets the last two bytes of its MAC
  (`wlan0-5caf`). Without a rule they took it from each other every round,
  and each move rewrote (and reloaded) the DNS server. A name that now points
  to another device's fixed address is never deleted on behalf of the old one.
- **Changes** `dns.set` `{name, ip}` and `dns.delete` `{name}`; integrations
  report `Device.dns_records` `[{name, ip}]`. Records set by hand are
  imported and shown, and changed only when the user edits them in Omini.
- **Integrations**: AdGuard Home (rewrites: `/control/rewrite/list|add|delete`,
  basic auth), Pi-hole v6 (`/api/config/dns/hosts`, an application
  password), OPNsense (Unbound host overrides, or dnsmasq hosts),
  pfSense (DNS resolver host overrides), MikroTik (`/ip/dns/static`), OpenWrt
  (`dhcp` `domain` sections). AdGuard Home's and Pi-hole's DHCP leases and
  query counts per client are read too, as their plugins' collection.

### Wake-on-LAN

- **A "Wake" button** on the panel of an offline device that has a MAC, and
  on the device list for one that has left the map (off for longer than the
  map keeps it, an hour by default; decided 2026-10-18), never for a random MAC.
- **On Omini's own networks** Omini sends the magic packet itself (UDP
  broadcast to port 9 on the interface in that network). **On another
  network** (maintainer's choice) it asks the router of that network: change
  `wol.send` `{mac, ip}` (the router picks the interface whose network holds
  `ip`) on OPNsense (its os-wol plugin), pfSense,
  MikroTik (`/tool/wol`) and OpenWrt (etherwake). Without either, there is
  no button.
- It is not a configuration change: nothing to verify or save. The history
  of the device records it, and the panel shows when the device comes back
  online.

### Pause a device's internet

- **A "Pause internet" button** on a client's panel; "Resume" undoes it. The
  device still reaches its own network (the NAS, the printer); only the
  internet is cut. Paused devices show a pause mark on the map and are listed
  in the device drawer.
- **On the router that serves the device**, over **IPv4 and IPv6**
  (2026-10-12: the maintainer's phones kept browsing over the ISP's IPv6
  while only their IPv4 was blocked): by the device's MAC where the router
  can (an OPNsense MAC alias resolved from ARP and NDP, OpenWrt `src_mac`
  rules, MikroTik's IPv6 filter), else its IPv4 and the IPv6 addresses the
  router's neighbor table knows (pfSense); local destinations (private
  IPv4, link-local, ULA, multicast and the LAN's IPv6 prefixes) stay
  reachable. Everything is marked "Omini".
  Changes `pause.set` `{mac, ips, name}` and `pause.delete` `{mac}`;
  routers report `Device.paused` `[{mac, ips, name}]`. When a paused device
  gets another address, Omini updates the list in the next round. Open
  connections are cut where the router can (firewall states).
- **Blocks set by hand are imported** (maintainer's choice, 2026-10-12): a
  simple block rule on the router (OPNsense: from hosts to anything, no ports
  or schedule) shows its devices as paused (`PausedDevice.rule`, the rule's
  name); resuming one turns the rule off when it blocks that device alone,
  and Omini never rewrites it when the device's address changes.
- **Protected**: Omini's own host, the router and network devices cannot be
  paused.
- **Controllers pause the internet only** (maintainer's choice, 2026-10-18):
  UniFi and Omada pause through their gateway's internet rules (UniFi
  traffic rules, Network 7 or later; an Omada gateway ACL towards the WAN),
  never through their client block, which also cuts the device off its own
  network. A controller too old for those rules, or a site without their
  gateway, shows no button.
- **Not on DNS servers** (maintainer's rule, 2026-10-18): AdGuard Home and
  Pi-hole could refuse a device's lookups, but a device with its own DNS
  server or DNS over HTTPS goes around it, so they never pause.

### STP and LAGs on the map

- **Read-only** (creating LAGs and changing STP stay out). SFP modules are
  already read (`sfp_low_rx`); a hot module is added: `sfp_hot` (warning)
  above the module's own high alarm, or 70 °C without one.
- **STP**: each port reports its state and role (`Interface.stp`
  `{state: forwarding|blocking|learning|disabled, role: root|designated|alternate|backup}`)
  from BRIDGE-MIB (SNMP), MikroTik, UniFi, Omada and OpenWrt. A link whose
  port is blocking is drawn as **standby** (dashed, no traffic) with its
  reason (the map is a tree: a redundant cable that is not a device's uplink
  is not drawn; its port shows "blocked" in the port's card). Alert
  `stp_root_changed` (warning, an hour): the root bridge a switch sees changed.
- **LAGs**: a member port reports its LAG (`Interface.lag`, the LAG's name);
  from IEEE8023-LAG-MIB (SNMP), MikroTik bonds, UniFi and Omada aggregates,
  OPNsense lagg and OpenWrt bonds. The cables of a LAG between two devices
  are one link whose pill shows its ports and their speed ("2 × 1G"); the
  port keeps its name, so the link's traffic is its counters. Alert
  `lag_member_down` (warning): a member is down while the LAG is up.
- **A loop without STP** (decided 2026-12-23): `loop` (critical) from data
  Omini already reads, when any of three signals is there: (a) a switch
  learns one of its own addresses (chassis or interface MACs) on one of its
  edge ports (not on that address's own port, a port of another bridge, or
  an uplink: the loop is beyond the next switch) — at once; (b) links that
  LLDP or CDP confirm (never `inferred`) form a cycle between network
  devices with no port on it blocking (or down), in a VLAN every link
  carries — at once. A LAG between two switches is one link, not a ring; a
  second cable between the same two switches (drawn as one link) counts; a
  router or firewall joins a cycle only through the ports of one bridge (its
  routed ports forward no frames); a port that hears several neighbors (an
  unmanaged switch forwarding LLDP) is left out; (c) the same client MAC is
  learned on two edge ports (no link to network gear, no LAG, no radio, not
  facing another bridge by STP role) of a switch in the same VLAN, in two
  collections of that switch in a row, so Wi-Fi roaming and migrating VMs are
  not told (the collector counts them, a refresh is no new round). A MAC in
  two VLANs, VRRP/CARP addresses and a hypervisor's VMs (on its own port)
  are no loop. One alert per loop, keyed by the devices of the ring, else by
  the switch; a switch on a ring raises none of its own. The alert names the
  switches and ports and the cable to unplug (parameters; texts in the UI
  and `internal/notify`): on a ring, walked from the routers, the link that
  closes it (everyone keeps their shortest way to the router), else the
  last of the switch's ports. No setting.

### Configuration backups with history

- **What**: each device's configuration as readable text, for history and
  differences, never for restoring (restoring stays out). The plugin builds
  it: the device's own text export where there is one (OPNsense
  `config.xml`, MikroTik `/export` without sensitive values, OpenWrt's uci
  files), else its settings as sorted JSON (UniFi, Omada, Proxmox guests and
  networks, Horaco). Plugin method `backup`, declared in the manifest; SNMP
  devices have none.
- **When**: once a day, and after every change Omini makes on the device. A
  version is kept only when it differs from the last one.
- **Not every integration can**: pfSense's REST API has no configuration
  export (only through its shell command endpoint, which Omini does not ask
  for: maintainer's rule, 2026-10-18, no plugin asks for a shell, nor for
  XML-RPC credentials), and SNMP devices have none; UniFi and Omada keep the site's settings
  in one device's backup (the gateway's, else the lowest MAC), so a site
  change is one change.
- **Kept**: in SQLite, compressed and encrypted like credentials (a
  configuration holds secrets); the last 50 versions per device. Only the
  admin sees and downloads them; they never reach logs.
- **Where**: a **Configuration** section in the device's panel with the
  versions (date, "by Omini" or "outside Omini"), the differences between
  any two, and a download.
- **Alert** `config_changed` (info): a version differs from the previous
  one and Omini made no change on that device, nor through its integration,
  in between (a UniFi or Omada site's settings live in one device's backup).

## DNS and DHCP

- **One screen, "DNS and DHCP"**, with a tab each: servers, pools (range and
  usage) and leases for DHCP; servers and response times for DNS; and the
  result of each check.
- **DHCP is checked every round**: Omini sends a DHCPDISCOVER and waits for
  the offer (it never sends a REQUEST: no address is taken). No offer is an
  alert. More than one server answering is an alert too (a rogue DHCP server:
  a router plugged in the wrong way), with its address and MAC. A pool almost
  full is the existing alert.
- **The DHCP check retries like a DHCP client**: while no offer has
  arrived, the DISCOVER goes out again every 750 ms (within the 3 s wait),
  each with its own transaction id so the round trip stays exact; the
  retries ask for an answer to Omini's MAC instead of a broadcast. A single
  DISCOVER gave a false `dhcp_no_offer` on a Wi-Fi interface: the router
  answered every time, but its broadcast offer did not reach the Wi-Fi
  client in about a third of the tries (broadcast frames are neither
  acknowledged nor retransmitted over the air; real clients survive by
  retrying). A unicast offer is acknowledged and retransmitted, and the
  packet socket reads it whatever address the interface has. The first
  DISCOVER still asks for a broadcast, as before, so no server that answered
  before goes unheard.
- **DNS is checked every round**: each DNS server of the network (those DHCP
  hands out and those integrations know) resolves an external and a local
  name, timed. Alerts: not answering, slow, a local name that does not
  resolve.
- **A host only listening on port 53 has no DNS alert of its own** (decided
  2026-12-22, #67). The scan checks it as an upstream forwarder, but no
  client is given it: a Mac with Internet Sharing or a VM network on listens
  there and resolves nothing, and gave a critical `dns_down`. A real
  forwarder that fails shows up anyway, since the servers clients use (the
  gateway, DHCP's) fail their own check behind it.

## Plugins

- **One repository per plugin**, installed from a GitHub release (or the
  default branch), into a **uv** environment of its own with **the SDK
  embedded in the running Omini**, so the protocol never drifts.
- **Exec per collection**: the request on stdin, devices on stdout, logs on
  stderr; secrets are decrypted only for the plugin and never logged.
- **The store** has a curated list (fetched daily, shipped as a fallback) and
  accepts any GitHub repository. Each plugin shows a **publisher**
  (official / community) and a **trust level** set by the maintainers for a
  release (plug-and-play, stable, experimental, unverified — always the level
  of a URL import). Review process: [plugin-review.md](plugin-review.md).
- **The store installs what was reviewed** (maintainer's choice,
  2026-12-29): a reviewed community plugin's index entry carries the
  reviewed commit (`reviewed_commit`, required), and the store, "Update
  plugins" and `POST /api/plugins` install exactly that commit. A release
  published after the review is reported, never installed on its own;
  installing another version of it asks the user to confirm. A tag moved
  after the review changes nothing: the commit is what was read. Official
  plugins (this project's account) follow their latest release.
- **Plugins run in a sandbox** (maintainer's choice, 2026-12-29): a review
  reads one release, but a plugin is code running next to Omini's database
  and secret key. On Linux each plugin process (and the install of its
  dependencies that must be built) runs under Landlock through Omini's own binary (`omini
  __omini-sandbox …` applies the policy and becomes the plugin): it reads its
  code, its environment and the system's files, writes its integration's
  state and its temporary folder, and nothing else of the data folder or of
  `/etc`. The network stays open (plugins talk to devices), so a malicious
  plugin could still send out the credentials of its own integration, never
  the others'. No root, no new dependency, works in Docker; without Landlock
  (old kernel, seccomp) `auto` runs plugins unsandboxed and says so in the log,
  the store and the diagnostics file, `required` refuses to run them. Signals
  and abstract sockets toward Omini are scoped where the kernel can (Landlock
  6). Dependencies named by version are installed as wheels outside it
  (`--no-build`, nothing of theirs runs; the shared uv cache keeps working
  offline); anything else in `requirements.txt` is read and built only in the
  sandbox, with the plugin's own uv cache (a shared one could be poisoned for
  the other plugins). Not covered: the Omini API on localhost (it needs a
  login, except with `OMINI_AUTH=off`).
- **Update every plugin at once** (maintainer's choice, 2026-10-19): the
  Integrations screen has an **Update plugins** button with the number of
  plugins that have a newer release; it updates them one by one to their
  latest release and shows each result. The latest releases are asked to
  GitHub at most once an hour. Development plugins and plugins pinned to a
  branch or commit are left alone.
- **New plugins** (decided 2026-10-18, experimental until tested on real
  hardware): Docker (the Engine API over TCP, or Portainer's API: containers
  as devices under their host, with ports and state), TrueNAS (pools,
  disks, SMART health, apps) and Synology DSM (volumes, disks, SMART, Docker
  containers). Read-only, local repositories until the maintainer publishes
  them.
- **One SDK for every plugin** (decided 2026-10-18): the SDK gives an HTTP
  client (timeouts, retries on refused connections and 429, a login backoff,
  a session cached in `state_dir`), maps Forbidden and NotFound to errors
  that name the privilege or resource, and an apply → verify → undo helper
  (about 30 s to verify; undo whenever the API allows). Plugins use it;
  conventions (key, role, vendor, form fields) are in plugins.md.
- **Parity of changes** (decided 2026-10-18): `port.enabled` on OPNsense,
  pfSense (an interface) and Proxmox (a guest NIC's link); UniFi and Omada
  gateways read and change networks, reservations and DNS names, and pause
  the internet only (see Pause); MikroTik reads and changes Wi-Fi (not under
  CAPsMAN).

## Specific devices

- **OPNsense**: official REST API with a least-privilege user; reads
  interfaces (speed, media, connectors), ARP, DHCP leases, gateways, health,
  updates, services, VPN peers, firewall states and SFP optics.
- **Horaco HC-SWTGW218AS**: no SNMP on stock firmware, so the plugin reads its
  web pages; it only ever posts page navigation, and retries after the switch
  drops every connection for a few seconds.
- **Mercusys Halo**: the units' local API (TP-Link Deco protocol); each unit
  is an access point; no per-client signal in the local API (only the cloud
  app has it, and the cloud is not used); the Wi-Fi passwords that come with
  the network names are never kept.
- **ZTE ONTs** (F670L, firmware V9): the web interface, as its own
  JavaScript talks to it (SHA-256 login, a token per page, every change signed
  with the device's RSA key, Wi-Fi passwords AES-encrypted). The ONT keeps one
  session, so the plugin signs out after every run instead of keeping its
  session (signing in during a collection would sign the user out of the
  browser, and keeping it would sign them out all the time). Pausing uses the
  MAC filter (block list, rules of type Route: the internet only), the only
  per-device block the ONT has; with an allow list it is refused. Wi-Fi
  networks map to the ONT's fixed slots (a deleted one goes back to off and
  "SSIDn"). The optical levels are the PON port's transceiver.
- **Proxmox VE**: a read-only API token (PVEAuditor); clusters are read
  through any node; VMs report the memory they were given. Stopped guests
  (not templates) are reported `stopped` from their configuration alone (no
  guest agent or interfaces call: they would fail); backups, VLAN changes
  and the link switch stay for running guests.

## Operation

- **One admin user**, created on the first visit; the password is changed in
  Settings or reset on the host (`omini reset-password`). Device credentials
  are encrypted at rest.
- **Migrations only go forward**: an older Omini refuses a database a newer
  one changed; going back means restoring a backup.
- **The devnet** (`testdata/devnet`, `make devnet`) is Acme, a realistic
  company network whose device APIs are emulated, so the real plugins run
  against it; the Go test checks every placement and the week's alerts
  against its design. No core code knows about it.
- **Testers come first** (maintainer, 2026-10-13): the project is young and
  has seen few networks, so reaching people with other gear matters more than
  new features. [Testing Omini](testing.md) shows how to try it safely (read-only
  accounts; Omini changes nothing unless a change is clicked and confirmed, so
  changes stay on without a global switch) and how to report.
- **Diagnostics file** (Settings → About, `GET /api/diagnostics`): what Omini
  collected and drew, anonymized for a public issue. MACs keep their vendor
  part (identification needs it); private IPv4 addresses stay (the networks'
  shape is what placement bugs need); names, SSIDs, serials, URLs' host names,
  public IPv4 and every IPv6 address become stable placeholders; passwords,
  integration settings, layout and configuration backups are left out. The
  user looks it over before attaching it.
  - **By value, not by field** (maintainer, 2026-12-22, issue #63): a tester
    found an SSID inside Wi-Fi port labels ("<ssid> · 2.4 GHz"), the IPv6
    prefix in its network form, scanned host names (people's names, the
    owner's domain, `Sonos-<12 hex>`), `wg-<server>` interfaces and a private
    registry's image in a v1.11.1 file. So every sensitive value found
    anywhere (names, SSIDs, host names and their first label and domain,
    serials, users, domains, MACs, also as 12 hex digits and, next to a
    separator, their last 6) is replaced wherever it appears, inside any
    string or map key, by the same placeholder; longer values first, short
    ones (under 5 characters) only as whole words. Generic values stay: a
    name made of generic words ("Guest", "Router", a vendor or model found in
    the file) is no secret, and vendors, models, types and enum values are
    never touched.
  - **IPv6** is mapped part by part so hosts and networks still line up: the
    first 48 bits become `2001:db8:N` (`fd00:0:N` for a ULA; link-local
    stays `fe80::`), the subnet ID stays, an interface ID above `::ffff` (a
    MAC or random) becomes `a000::N`; small ones (`::1`) and a network's
    zero stay.
  - **Interface names** stay when every word is generic (ether1, eth0,
    wlan0, enp3s0, ens18, br-lan, bridge, docker0, vlan10, wg0, lo,
    sfp-sfpplus1, Gi1/0/1, Port 3, "<ssid placeholder> · 5 GHz"); any other
    (`wg-<server>`) becomes `iface-N`. VLAN names stay as before.
  - **Containers**: an image from Docker Hub (no registry host: `nginx:1.27`,
    `grafana/grafana`) stays; any other registry's repository becomes
    `image-N` (the tag stays), also inside `os_version`; stacks become
    `stack-N`.
- **Errors say why** (maintainer, 2026-12-28): a tester got "plugin omada
  gave an invalid answer: invalid character 'N'" and nothing else; the
  plugin's log only reached the container at debug level and the answer was
  thrown away. Agreed, delivered in three steps:
  1. **The answer is always readable**: the SDK keeps stdout for the answer
     (what a plugin or a library prints goes to the log), leaves out a
     number JSON cannot carry (NaN, Infinity) with a warning naming its
     field, and names the field of invalid data
     (`devices[0].interfaces[1].speed_mbps`). When the core still cannot
     read an answer, the error quotes it around where it broke. Secrets of
     the integration are masked in everything shown or logged.
  2. **Every run is kept**: the last 50 runs of each integration (when, how
     long, the outcome, the kind of error, the plugin's log from INFO up,
     the traceback), shown under the integration's details. Collections,
     changes and backups all count; connection tests do not (they belong to
     the form). Each log keeps its last 32 KB, where the traceback is, and
     goes with the integration when it is deleted.
  3. **Omini's own log in the UI**: the last ~2000 lines in memory, filtered
     by level and component, and included, anonymized, in the diagnostics
     file. Gone on restart. It is Settings → Log; it keeps INFO and up (DEBUG
     too with `OMINI_LOG_LEVEL=debug`), the component is the package that
     logged the line, so no call site changes, and the diagnostics file
     leaves the DEBUG lines out (a plugin's whole stderr is there).
- **A demo without a server** (maintainer, 2026-12-28): instead of hosting a
  live demo, the project's GitHub Pages site carries a landing page with a
  recording of the map and the web UI itself in a demo build that answers
  from responses captured on Acme (the devnet's fictional network). It costs
  nothing to host and can never show a real network; in exchange it is a
  snapshot: traffic does not move (history is drawn from the captured
  rates), and nothing can be changed. The recording (GIF in the README, MP4
  on the page) is made on Acme too.
