import type { TopoEdge, TopoNode } from './types'

/** A collapsed set of clients attached to the same parent. */
export interface ClientGroup {
  id: string
  parentId: string
  clients: TopoNode[]
  online: number
  /** A collapsed map area (its devices in one bubble). */
  area?: { id: number; name: string; color: string }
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
