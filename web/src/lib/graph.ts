import type { TopoEdge, TopoNode } from './types'

/** A collapsed set of clients attached to the same parent. */
export interface ClientGroup {
  id: string
  parentId: string
  clients: TopoNode[]
  online: number
  /** A collapsed map area (its devices in one bubble). */
  area?: { id: number; name: string; color: string }
  /**
   * Not a bubble: an expanded node's clients of one kind, drawn as a table
   * card under it (one link, a row per client).
   */
  table?: TableKind
  /** A table's link to each client (its port on the parent), by client id. */
  links?: Record<string, TopoEdge>
  /** A smart home table split by kind: its clients by section, in order. */
  sections?: TableSection[]
}

/** One kind of client in a split table, under its own heading. */
export interface TableSection {
  kind: string
  clients: TopoNode[]
}

/** The kinds of client a table gathers, in the order tables stand under their parent. */
export const TABLE_KINDS = [
  'computers',
  'phones',
  'media',
  'cameras',
  'printers',
  'smart_home',
  'apps',
  'networks',
  'other',
  // A few clients of several kinds, in one table.
  'mixed',
] as const
export type TableKind = (typeof TABLE_KINDS)[number]

const KIND_OF_TYPE: Record<string, TableKind> = {
  computer: 'computers',
  phone: 'phones',
  tablet: 'phones',
  wearable: 'phones',
  ip_phone: 'phones',
  tv: 'media',
  media_player: 'media',
  speaker: 'media',
  game_console: 'media',
  camera: 'cameras',
  printer: 'printers',
  '3d_printer': 'printers',
  smart_home: 'smart_home',
  smart_light: 'smart_home',
  smart_switch: 'smart_home',
  smart_plug: 'smart_home',
  sensor: 'smart_home',
  thermostat: 'smart_home',
  appliance: 'smart_home',
  air_conditioner: 'smart_home',
  solar_inverter: 'smart_home',
  ups: 'smart_home',
  container: 'apps',
  virtual_network: 'networks',
}

/** The table a client goes in. */
export function tableKind(n: TopoNode): TableKind {
  if (n.kind === 'app') return 'apps'
  return KIND_OF_TYPE[n.type ?? ''] ?? 'other'
}

/**
 * The sections a smart home table splits into, in order: what the devices
 * do, the rest ("smart_home": hubs, bridges, kinds not known) last.
 */
const SECTION_ORDER = [
  'smart_light',
  'smart_switch',
  'smart_plug',
  'sensor',
  'thermostat',
  'air_conditioner',
  'appliance',
  'solar_inverter',
  'ups',
  'smart_home',
]

/** A table's clients by kind, in section order (each in the table's order). */
export function tableSections(g: ClientGroup): TableSection[] {
  const by = new Map<string, TopoNode[]>()
  for (const c of g.clients) {
    const kind = SECTION_ORDER.includes(c.type ?? '') ? c.type! : 'smart_home'
    by.set(kind, [...(by.get(kind) ?? []), c])
  }
  return SECTION_ORDER.filter((k) => by.has(k)).map((kind) => ({ kind, clients: by.get(kind)! }))
}

/** Whether a table can be split by kind: a smart home table with several kinds in it. */
export function canSplit(g: ClientGroup): boolean {
  return g.table === 'smart_home' && tableSections(g).length > 1
}

/** Fewer clients than this under a node stay as cards. */
export const TABLE_MIN = 2
/** Fewer clients than this (in an area) share one table, whatever their kinds. */
export const TABLE_SPLIT = 6

export const isTable = (g: ClientGroup) => g.table !== undefined
/** The bubbles of a view (folded clients and areas), not its tables. */
export const bubbles = (v: GraphView) => v.groups.filter((g) => !isTable(g))

const byPort = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

/**
 * An expanded node's clients as tables: under each node with two or more of
 * them, its clients go in a card with a single link, a row per client, in port
 * order. A few clients share one table; from TABLE_SPLIT on, there is one per
 * kind (computers, phones, cameras...), and kinds with a single client share
 * "other devices", so a node never hangs many one-row tables. Only leaves with one
 * parent go in a table (a VM with apps, a container on two networks stay as
 * nodes), and so does no infrastructure (servers, NAS, hypervisors keep their
 * own card and link). `areaOf` splits a table at an area's border: a table is
 * in one area or none.
 */
export function tabulateClients(
  view: GraphView,
  areaOf: (id: string) => string | undefined = () => undefined,
): GraphView {
  const byId = new Map(view.nodes.map((n) => [n.id, n]))
  const out = new Map<string, number>()
  const parents = new Map<string, TopoEdge[]>()
  for (const e of view.edges) {
    out.set(e.source, (out.get(e.source) ?? 0) + 1)
    parents.set(e.target, [...(parents.get(e.target) ?? []), e])
  }
  const byParent = new Map<string, { node: TopoNode; edge: TopoEdge }[]>()
  for (const n of view.nodes) {
    const ps = parents.get(n.id)
    if (ps?.length !== 1 || out.get(n.id) || !groupable(n) || infrastructure.has(n.type ?? ''))
      continue
    const edge = ps[0]!
    if (edge.kind === 'vpn' || !byId.has(edge.source)) continue
    byParent.set(edge.source, [...(byParent.get(edge.source) ?? []), { node: n, edge }])
  }
  const tables: ClientGroup[] = []
  const tabled = new Set<string>()
  for (const [parentId, rows] of byParent) {
    if (rows.length < TABLE_MIN) continue
    const byArea = new Map<string, typeof rows>()
    for (const r of rows) {
      const area = areaOf(r.node.id) ?? ''
      byArea.set(area, [...(byArea.get(area) ?? []), r])
    }
    const byKey = new Map<string, typeof rows>()
    for (const [area, inArea] of byArea) {
      const kinds = new Map<TableKind, typeof rows>()
      for (const r of inArea) {
        const k = tableKind(r.node)
        kinds.set(k, [...(kinds.get(k) ?? []), r])
      }
      for (const [k, list] of kinds) {
        // A few clients make one table (of their kind, or mixed); many are
        // split by kind, a kind with a single client going with the others.
        const kind =
          kinds.size === 1
            ? k
            : inArea.length < TABLE_SPLIT
              ? 'mixed'
              : list.length > 1
                ? k
                : 'other'
        const key = `${kind}|${area}`
        byKey.set(key, [...(byKey.get(key) ?? []), ...list])
      }
    }
    for (const [key, list] of byKey) {
      list.sort(
        (a, b) =>
          byPort.compare(a.edge.source_port ?? '', b.edge.source_port ?? '') ||
          byPort.compare(a.node.label, b.node.label),
      )
      for (const r of list) tabled.add(r.node.id)
      const table: ClientGroup = {
        id: `tbl:${parentId}|${key}`,
        parentId,
        clients: list.map((r) => r.node),
        online: list.filter((r) => r.node.online).length,
        table: key.split('|')[0] as TableKind,
        links: Object.fromEntries(list.map((r) => [r.node.id, r.edge])),
      }
      // A smart home table with several kinds is split by kind (lights, plugs...).
      if (canSplit(table)) table.sections = tableSections(table)
      tables.push(table)
    }
  }
  if (!tables.length) return view
  const order = new Map(TABLE_KINDS.map((k, i) => [k, i]))
  tables.sort((a, b) => order.get(a.table!)! - order.get(b.table!)!)
  return {
    nodes: view.nodes.filter((n) => !tabled.has(n.id)),
    edges: [
      ...view.edges.filter((e) => !tabled.has(e.target)),
      ...tables.map((g) => {
        // The table's link looks like its clients' (Wi-Fi, cable) when they agree.
        const kinds = new Set(Object.values(g.links!).map((e) => e.kind))
        return {
          id: `e:${g.parentId}|${g.id}`,
          source: g.parentId,
          target: g.id,
          kind: kinds.size === 1 ? [...kinds][0]! : ('inferred' as const),
        }
      }),
    ],
    groups: [...view.groups, ...tables],
  }
}

export interface GraphView {
  nodes: TopoNode[]
  edges: TopoEdge[]
  groups: ClientGroup[]
}

export const groupId = (parentId: string) => `grp:${parentId}`

/** Infrastructure is never collapsed into a client group. */
const infrastructure = new Set([
  'firewall',
  'router',
  'switch',
  'ap',
  'server',
  'nas',
  'hypervisor',
  'virtual_machine',
])

/**
 * The i18n key naming a folded group: its apps, containers or container
 * networks when it holds only those, else its clients.
 */
export function groupLabelKey(members: TopoNode[]): string {
  if (members.every((c) => c.kind === 'app')) return 'map.appsLabel'
  if (members.every((c) => c.type === 'container')) return 'map.containersLabel'
  if (members.every((c) => c.type === 'virtual_network')) return 'map.networksLabel'
  const inside = new Set(['app', 'container', 'virtual_network'])
  if (members.every((c) => c.kind === 'app' || inside.has(c.type ?? '')))
    return 'map.containersAppsLabel'
  return 'map.groupLabel'
}

/**
 * Homelab software and infrastructure always stay on the map. Apps and
 * containers fold like clients, even with a logo: under their host or network
 * they are what the bubble gathers.
 */
export const alwaysVisible = (n: TopoNode) =>
  n.kind !== 'app' && n.type !== 'container' && (!!n.product || infrastructure.has(n.type ?? ''))

/**
 * Collapses clients into a group bubble when a parent (AP, switch, segment)
 * has more than `threshold` of them, unless the user expanded that parent.
 * Homelab software and infrastructure always stay visible.
 * Parents in `forced` (collapsed by the user) group all their clients.
 */
/**
 * A node that can be folded into its parent's bubble: clients and apps, and
 * devices that carry no one else's traffic (a hypervisor's VMs, a server) —
 * not switches, routers or access points.
 */
export function groupable(n: TopoNode | undefined): boolean {
  if (!n) return false
  if (n.kind === 'client' || n.kind === 'app') return true
  return n.kind === 'device' && !['switch', 'router', 'firewall', 'ap'].includes(n.role ?? '')
}

export function collapseClients(
  nodes: TopoNode[],
  edges: TopoEdge[],
  threshold: number,
  expanded: ReadonlySet<string>,
  forced: ReadonlySet<string> = new Set(),
): GraphView {
  const byId = new Map(nodes.map((n) => [n.id, n]))
  const children = new Map<string, TopoNode[]>()
  // A Wi-Fi network (mini node) counts as the clients on it: collapsing an
  // access point gathers its networks and their clients in one bubble.
  const viaNetwork = new Map<string, TopoNode[]>()
  for (const e of edges) {
    const target = byId.get(e.target)
    if (target?.kind === 'ssid') continue
    const source = byId.get(e.source)
    if (source?.kind === 'ssid' && (target?.kind === 'client' || target?.kind === 'app')) {
      viaNetwork.set(source.id, [...(viaNetwork.get(source.id) ?? []), target])
    }
  }
  for (const e of edges) {
    const target = byId.get(e.target)
    const isClient = groupable(target)
    const list = children.get(e.source) ?? []
    if (isClient) list.push(target!)
    else if (target?.kind === 'ssid') list.push(...(viaNetwork.get(target.id) ?? []))
    // Folded by the user: every child goes (switches, APs, segments...), with
    // what hangs below it.
    else if (target && forced.has(e.source)) list.push(target)
    else continue
    children.set(e.source, list)
  }

  const hidden = new Set<string>()
  const groups: ClientGroup[] = []
  // Links a fold takes away (parent → folded child): what else links a node
  // keeps it on the map.
  const folded = new Set<string>()
  for (const [parentId, clients] of children) {
    // The user can collapse every client of a node (context menu), whatever the count.
    const force = forced.has(parentId)
    if (!force && (clients.length <= threshold || expanded.has(parentId))) continue
    const collapsible = force ? clients : clients.filter((c) => !alwaysVisible(c))
    if (collapsible.length < (force ? 1 : 2)) continue
    for (const c of collapsible) {
      hidden.add(c.id)
      folded.add(`${parentId}|${c.id}`)
    }
    groups.push({
      id: groupId(parentId),
      parentId,
      clients: collapsible,
      online: collapsible.filter((c) => c.online).length,
    })
  }

  // The Wi-Fi networks of a collapsed node go with their clients.
  for (const g of groups) {
    for (const e of edges) {
      if (e.source === g.parentId && byId.get(e.target)?.kind === 'ssid') {
        hidden.add(e.target)
        folded.add(`${e.source}|${e.target}`)
      }
    }
  }
  // A hidden node takes everything below it (a collapsed Proxmox hides its
  // VMs and their apps), including the groups those had.
  const below = new Map<string, string[]>()
  for (const e of edges) below.set(e.source, [...(below.get(e.source) ?? []), e.target])
  const stack = [...hidden]
  while (stack.length) {
    for (const child of below.get(stack.pop()!) ?? []) {
      if (!hidden.has(child)) {
        hidden.add(child)
        stack.push(child)
      }
    }
  }
  // A node with several parents (a container on two networks) stays while one
  // of them is shown and does not fold it, and so does what hangs below it.
  const keep = edges
    .filter((e) => hidden.has(e.target) && !hidden.has(e.source) && byId.has(e.source))
    .filter((e) => !folded.has(`${e.source}|${e.target}`))
    .map((e) => e.target)
  while (keep.length) {
    const id = keep.pop()!
    if (!hidden.delete(id)) continue
    for (const child of below.get(id) ?? []) {
      if (hidden.has(child) && !folded.has(`${id}|${child}`)) keep.push(child)
    }
  }
  // Each folded node in one bubble only: the first shown one that holds it.
  const counted = new Set<string>()
  const shown: ClientGroup[] = []
  for (const g of groups) {
    if (hidden.has(g.parentId)) continue
    const clients: TopoNode[] = []
    for (const c of g.clients) {
      if (!hidden.has(c.id) || counted.has(c.id)) continue
      counted.add(c.id)
      clients.push(c)
    }
    if (!clients.length) continue
    shown.push({ ...g, clients, online: clients.filter((c) => c.online).length })
  }

  return {
    nodes: nodes.filter((n) => !hidden.has(n.id)),
    edges: [
      ...edges.filter((e) => !hidden.has(e.target) && !hidden.has(e.source)),
      ...shown.map((g) => ({
        id: `e:${g.parentId}|${g.id}`,
        source: g.parentId,
        target: g.id,
        kind: 'inferred' as const,
      })),
    ],
    groups: shown,
  }
}

export interface EdgeLook {
  width: number
  dashed: boolean
  dotted: boolean
  /** A site-to-site VPN tunnel between two routers (another site). */
  vpn: boolean
  /** A VPN tunnel that is down (its peer is not connected): drawn dashed in red. */
  vpnDown: boolean
  /** An infrastructure link negotiated below 1 Gbps: likely a bad cable or port. */
  slow: boolean
}

/** Visual style of a link: thicker for faster links, dashed when inferred, dotted for Wi-Fi. */
export function edgeLook(edge: TopoEdge, source?: TopoNode, target?: TopoNode): EdgeLook {
  const speed = edge.speed_mbps ?? 0
  const infra = source?.kind !== 'client' && target?.kind !== 'client' && target?.kind !== undefined
  let width = 1.5
  if (speed >= 10000) width = 4
  else if (speed >= 2500) width = 3
  else if (speed >= 1000) width = 2
  return {
    width,
    dashed: edge.kind === 'inferred' || edge.kind === 'vpn' || !!edge.standby,
    dotted: edge.kind === 'wifi',
    vpn: edge.kind === 'vpn',
    vpnDown: edge.kind === 'vpn' && !!edge.down,
    slow: infra && speed > 0 && speed < 1000 && edge.kind !== 'vpn',
  }
}

/** Direct children of a node (clients, segments, downstream devices). */
export function childrenOf(id: string, nodes: TopoNode[], edges: TopoEdge[]): TopoNode[] {
  const byId = new Map(nodes.map((n) => [n.id, n]))
  return edges
    .filter((e) => e.source === id)
    .map((e) => byId.get(e.target))
    .filter((n): n is TopoNode => n !== undefined)
}

/** The node at the other end of a device port, if any. */
export function linkOnPort(
  id: string,
  port: string,
  nodes: TopoNode[],
  edges: TopoEdge[],
): TopoNode | undefined {
  const byId = new Map(nodes.map((n) => [n.id, n]))
  for (const e of edges) {
    if (e.source === id && e.source_port === port) return byId.get(e.target)
    if (e.target === id && e.target_port === port) return byId.get(e.source)
  }
  return undefined
}

/** Number of children of a node that can be grouped (clients and apps). */
export function clientCount(id: string, nodes: TopoNode[], edges: TopoEdge[]): number {
  return childrenOf(id, nodes, edges).reduce(
    (sum, n) => sum + (groupable(n) ? 1 : n.kind === 'ssid' ? clientCount(n.id, nodes, edges) : 0),
    0,
  )
}

/** Removes offline nodes and the links that lead to them. */
/** Removes the devices the user hid, and everything below them. */
export function withoutHidden(nodes: TopoNode[], edges: TopoEdge[]) {
  const hidden = new Set(nodes.filter((n) => n.hidden).map((n) => n.id))
  const count = hidden.size
  const below = new Map<string, string[]>()
  for (const e of edges) below.set(e.source, [...(below.get(e.source) ?? []), e.target])
  const stack = [...hidden]
  while (stack.length) {
    for (const child of below.get(stack.pop()!) ?? []) {
      if (!hidden.has(child)) {
        hidden.add(child)
        stack.push(child)
      }
    }
  }
  return {
    nodes: nodes.filter((n) => !hidden.has(n.id)),
    edges: edges.filter((e) => !hidden.has(e.source) && !hidden.has(e.target)),
    hidden: count,
  }
}

export function withoutOffline(nodes: TopoNode[], edges: TopoEdge[]) {
  const offline = new Set(nodes.filter((n) => !n.online).map((n) => n.id))
  return {
    nodes: nodes.filter((n) => !offline.has(n.id)),
    edges: edges.filter((e) => !offline.has(e.source) && !offline.has(e.target)),
    hidden: offline.size,
  }
}

/** Id of a Wi-Fi network's mini node: "wifi:<access point>:<network>". */
export const isWifiNetwork = (id: string) => id.startsWith('wifi:')

/**
 * Puts each Wi-Fi network of an access point between it and its clients, as a
 * mini node ("IOT · 2.4 GHz"): AP → network → clients. Only visual (not in
 * the inventory, not clickable); the clients keep the AP as their parent.
 */
export function withWifiNetworks(
  nodes: TopoNode[],
  edges: TopoEdge[],
): { nodes: TopoNode[]; edges: TopoEdge[] } {
  const byId = new Map(nodes.map((n) => [n.id, n]))
  const networks = new Map<string, TopoNode>()
  const out: TopoEdge[] = []
  for (const e of edges) {
    if (e.kind !== 'wifi' || !e.source_port) {
      out.push(e)
      continue
    }
    const id = `wifi:${e.source}:${e.source_port}`
    if (!networks.has(id)) {
      networks.set(id, {
        id,
        kind: 'ssid',
        label: e.source_port,
        online: true,
        parent_id: e.source,
        band: byId.get(e.target)?.band,
      })
      out.push({ id: `e:${id}`, source: e.source, target: id, kind: 'wifi' })
    }
    out.push({ ...e, id: `${e.id}:net`, source: id, source_port: undefined })
  }
  return { nodes: [...nodes, ...networks.values()], edges: out }
}
