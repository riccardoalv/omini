import { describe, expect, it } from 'vitest'

import {
  childrenOf,
  clientCount,
  collapseClients,
  edgeLook,
  groupId,
  groupLabelKey,
  isWifiNetwork,
  linkOnPort,
  withoutHidden,
  withoutOffline,
  withWifiNetworks,
} from '../graph'
import type { TopoEdge, TopoNode } from '../types'

const device = (id: string, role = 'switch'): TopoNode => ({
  id,
  kind: 'device',
  label: id,
  role,
  online: true,
})
const client = (id: string, extra: Partial<TopoNode> = {}): TopoNode => ({
  id,
  kind: 'client',
  label: id,
  role: 'client',
  online: true,
  ...extra,
})
const edge = (source: string, target: string, extra: Partial<TopoEdge> = {}): TopoEdge => ({
  id: `e:${source}|${target}`,
  source,
  target,
  kind: 'fdb',
  ...extra,
})

function network(clientCount: number) {
  const nodes = [device('ap', 'ap')]
  const edges: TopoEdge[] = []
  for (let i = 0; i < clientCount; i++) {
    nodes.push(client(`c${i}`))
    edges.push(edge('ap', `c${i}`, { kind: 'wifi' }))
  }
  return { nodes, edges }
}

describe('collapseClients', () => {
  it('collapsing a node also hides the children of its children', () => {
    // Proxmox → 2 VMs → 10 apps each (the VMs' apps are grouped automatically).
    const nodes = [device('pve'), client('vm1'), client('vm2')]
    const edges = [edge('pve', 'vm1'), edge('pve', 'vm2')]
    for (const vm of ['vm1', 'vm2']) {
      for (let i = 0; i < 10; i++) {
        nodes.push({ ...client(`${vm}-app${i}`), kind: 'app' })
        edges.push(edge(vm, `${vm}-app${i}`))
      }
    }
    const open = collapseClients(nodes, edges, 8, new Set())
    expect(open.groups.map((g) => g.parentId)).toEqual(['vm1', 'vm2'])

    const view = collapseClients(nodes, edges, 8, new Set(), new Set(['pve']))
    expect(view.nodes.map((n) => n.id)).toEqual(['pve'])
    expect(view.groups.map((g) => g.parentId)).toEqual(['pve']) // only the Proxmox bubble
    expect(view.edges.map((e) => e.target)).toEqual([groupId('pve')])
  })

  it('keeps every client visible up to the threshold', () => {
    const { nodes, edges } = network(8)
    const view = collapseClients(nodes, edges, 8, new Set())
    expect(view.groups).toHaveLength(0)
    expect(view.nodes).toHaveLength(9)
  })

  it('collapses clients above the threshold into one group', () => {
    const { nodes, edges } = network(10)
    nodes[3] = { ...nodes[3]!, online: false }
    const view = collapseClients(nodes, edges, 8, new Set())

    expect(view.groups).toHaveLength(1)
    const group = view.groups[0]!
    expect(group.id).toBe(groupId('ap'))
    expect(group.clients).toHaveLength(10)
    expect(group.online).toBe(9)
    expect(view.nodes.map((n) => n.id)).toEqual(['ap'])
    expect(view.edges).toEqual([
      { id: `e:ap|${groupId('ap')}`, source: 'ap', target: groupId('ap'), kind: 'inferred' },
    ])
  })

  it('does not collapse a parent the user expanded', () => {
    const { nodes, edges } = network(10)
    const view = collapseClients(nodes, edges, 8, new Set(['ap']))
    expect(view.groups).toHaveLength(0)
    expect(view.nodes).toHaveLength(11)
  })

  it('collapses every client of a node the user collapsed', () => {
    const { nodes, edges } = network(3)
    nodes[1] = { ...nodes[1]!, type: 'server', product: 'jellyfin' }
    const view = collapseClients(nodes, edges, 8, new Set(), new Set(['ap']))
    expect(view.nodes.map((n) => n.id)).toEqual(['ap'])
    expect(view.groups[0]!.clients.map((c) => c.id)).toEqual(['c0', 'c1', 'c2'])
  })

  it('keeps infrastructure and homelab software visible', () => {
    const { nodes, edges } = network(10)
    nodes[1] = { ...nodes[1]!, type: 'nas', product: 'truenas' }
    nodes[2] = { ...nodes[2]!, type: 'switch' }
    nodes[3] = { ...nodes[3]!, type: 'virtual_machine' }
    nodes[4] = { ...nodes[4]!, type: 'phone' }
    const view = collapseClients(nodes, edges, 8, new Set())
    expect(view.nodes.map((n) => n.id)).toEqual(['ap', 'c0', 'c1', 'c2'])
    expect(view.groups[0]!.clients).toHaveLength(7)
  })

  it('folds container networks under their host and containers under their network', () => {
    const host = device('host', 'server')
    const nets: TopoNode[] = Array.from({ length: 3 }, (_, i) => ({
      ...device(`net${i}`, 'unknown'),
      type: 'virtual_network',
    }))
    const containers = Array.from({ length: 10 }, (_, i) => ({
      ...device(`c${i}`, 'server'),
      type: 'container',
    }))
    const nodes = [host, ...nets, ...containers]
    const edges = [
      ...nets.map((n) => edge('host', n.id)),
      ...containers.map((c) => edge('net0', c.id)),
    ]
    // Above the threshold: net0's containers fold into a bubble.
    const view = collapseClients(nodes, edges, 8, new Set())
    expect(view.nodes.map((n) => n.id)).toEqual(['host', 'net0', 'net1', 'net2'])
    expect(view.groups.map((g) => [g.parentId, g.clients.length])).toEqual([['net0', 10]])
    expect(groupLabelKey(view.groups[0]!.clients)).toBe('map.containersLabel')
    // Below it, the user folds the host: its networks, and what hangs below them.
    const folded = collapseClients(nodes, edges, 8, new Set(), new Set(['host']))
    expect(folded.nodes.map((n) => n.id)).toEqual(['host'])
    expect(groupLabelKey(folded.groups[0]!.clients)).toBe('map.networksLabel')
    // Expanded by the user: everything shows.
    expect(collapseClients(nodes, edges, 8, new Set(['net0'])).nodes).toHaveLength(14)
  })

  it('folds containers that have a logo like apps', () => {
    const nodes: TopoNode[] = [
      { ...device('net', 'unknown'), type: 'virtual_network' },
      ...Array.from({ length: 10 }, (_, i) => ({
        ...device(`c${i}`, 'server'),
        type: 'container',
        product: i % 2 ? 'grafana' : 'postgresql',
      })),
    ]
    const edges = nodes.slice(1).map((n) => edge('net', n.id))
    const view = collapseClients(nodes, edges, 8, new Set())
    expect(view.nodes.map((n) => n.id)).toEqual(['net'])
    expect(view.groups[0]!.clients).toHaveLength(10)
    // A server with a logo is no container: it stays.
    const server = { ...device('nas', 'server'), product: 'truenas' }
    const mixed = collapseClients([...nodes, server], [...edges, edge('net', 'nas')], 8, new Set())
    expect(mixed.nodes.map((n) => n.id)).toEqual(['net', 'nas'])
  })

  describe('a container on two networks', () => {
    // host → net0 (10 containers and "shared"), net1 ("shared" and `extra` more).
    function twoNetworks(extra: number) {
      const ct = (id: string): TopoNode => ({ ...device(id, 'server'), type: 'container' })
      const nodes: TopoNode[] = [
        device('host', 'server'),
        { ...device('net0', 'unknown'), type: 'virtual_network' },
        { ...device('net1', 'unknown'), type: 'virtual_network' },
        ct('shared'),
      ]
      const edges = [edge('host', 'net0'), edge('host', 'net1'), edge('net0', 'shared')]
      for (let i = 0; i < 10; i++) {
        nodes.push(ct(`a${i}`))
        edges.push(edge('net0', `a${i}`))
      }
      edges.push(edge('net1', 'shared'))
      for (let i = 0; i < extra; i++) {
        nodes.push(ct(`b${i}`))
        edges.push(edge('net1', `b${i}`))
      }
      return { nodes, edges }
    }
    const ids = (v: { nodes: TopoNode[] }) => v.nodes.map((n) => n.id)

    it('stays on the map while the other network shows it', () => {
      const { nodes, edges } = twoNetworks(0)
      const view = collapseClients(nodes, edges, 8, new Set())
      expect(ids(view)).toEqual(['host', 'net0', 'net1', 'shared'])
      expect(view.groups.map((g) => [g.parentId, g.clients.length])).toEqual([['net0', 10]])
      expect(view.groups[0]!.clients.map((c) => c.id)).not.toContain('shared')
      // Folded by the user too.
      const forced = collapseClients(nodes, edges, 50, new Set(), new Set(['net0']))
      expect(ids(forced)).toEqual(['host', 'net0', 'net1', 'shared'])
      expect(forced.groups[0]!.clients).toHaveLength(10)
      expect(forced.edges.map((e) => e.id)).toContain('e:net1|shared')
    })

    it('is counted in one bubble when both networks fold', () => {
      const { nodes, edges } = twoNetworks(10)
      const view = collapseClients(nodes, edges, 8, new Set())
      expect(ids(view)).toEqual(['host', 'net0', 'net1'])
      const members = view.groups.flatMap((g) => g.clients.map((c) => c.id))
      expect(members).toHaveLength(21)
      expect(new Set(members).size).toBe(21)
      expect(view.groups.map((g) => g.online)).toEqual([11, 10])
    })

    it('goes with its host when the host folds', () => {
      const { nodes, edges } = twoNetworks(2)
      const view = collapseClients(nodes, edges, 50, new Set(), new Set(['host']))
      expect(ids(view)).toEqual(['host'])
      expect(view.groups.map((g) => g.parentId)).toEqual(['host'])
    })
  })

  it('names a folded group after what it holds', () => {
    const app: TopoNode = { ...client('a'), kind: 'app' }
    const ct: TopoNode = { ...device('c', 'server'), type: 'container' }
    const nw: TopoNode = { ...device('n', 'unknown'), type: 'virtual_network' }
    expect(groupLabelKey([app, app])).toBe('map.appsLabel')
    expect(groupLabelKey([nw])).toBe('map.networksLabel')
    expect(groupLabelKey([app, ct, nw])).toBe('map.containersAppsLabel')
    expect(groupLabelKey([client('p'), ct])).toBe('map.groupLabel')
  })

  it('never collapses devices, only clients', () => {
    const nodes = [device('sw'), ...Array.from({ length: 10 }, (_, i) => device(`d${i}`))]
    const edges = nodes.slice(1).map((n) => edge('sw', n.id))
    expect(collapseClients(nodes, edges, 8, new Set()).groups).toHaveLength(0)
  })
})

describe('edgeLook', () => {
  it('scales width with speed', () => {
    expect(edgeLook(edge('a', 'b', { speed_mbps: 100 })).width).toBe(1.5)
    expect(edgeLook(edge('a', 'b', { speed_mbps: 1000 })).width).toBe(2)
    expect(edgeLook(edge('a', 'b', { speed_mbps: 2500 })).width).toBe(3)
    expect(edgeLook(edge('a', 'b', { speed_mbps: 10000 })).width).toBe(4)
  })

  it('flags slow links between infrastructure only', () => {
    const slow = edge('sw', 'ap', { speed_mbps: 100 })
    expect(edgeLook(slow, device('sw'), device('ap', 'ap')).slow).toBe(true)
    expect(edgeLook(slow, device('sw'), client('ap')).slow).toBe(false)
    expect(edgeLook(edge('sw', 'ap', { speed_mbps: 1000 }), device('sw'), device('ap')).slow).toBe(
      false,
    )
  })

  it('dashes inferred links and dots Wi-Fi', () => {
    expect(edgeLook(edge('a', 'b', { kind: 'inferred' })).dashed).toBe(true)
    expect(edgeLook(edge('a', 'b', { kind: 'wifi' })).dotted).toBe(true)
    expect(edgeLook(edge('a', 'b', { kind: 'lldp' })).dashed).toBe(false)
  })

  it('marks a VPN tunnel that is down', () => {
    const down = edgeLook(edge('a', 'b', { kind: 'vpn', down: true }))
    expect(down.vpnDown && down.dashed).toBe(true)
    expect(edgeLook(edge('a', 'b', { kind: 'vpn' })).vpnDown).toBe(false)
    expect(edgeLook(edge('a', 'b', { kind: 'lldp', down: true })).vpnDown).toBe(false)
  })

  it('dashes a link spanning tree keeps on standby', () => {
    expect(edgeLook(edge('a', 'b', { kind: 'lldp', standby: true })).dashed).toBe(true)
  })
})

describe('graph helpers', () => {
  const nodes = [device('sw'), device('ap', 'ap'), client('tv')]
  const edges = [
    edge('sw', 'ap', { source_port: '3', target_port: 'eth0', kind: 'lldp' }),
    edge('sw', 'tv', { source_port: '6' }),
  ]

  it('counts children that can be grouped (clients and apps)', () => {
    const app: TopoNode = { id: 'jf', kind: 'app', label: 'Jellyfin', online: true }
    expect(clientCount('sw', [...nodes, app], [...edges, edge('sw', 'jf')])).toBe(2)
    expect(clientCount('sw', nodes, edges)).toBe(1)
  })

  it('finds children', () => {
    expect(childrenOf('sw', nodes, edges).map((n) => n.id)).toEqual(['ap', 'tv'])
  })

  it('finds what is connected to a port, from either end', () => {
    expect(linkOnPort('sw', '3', nodes, edges)?.id).toBe('ap')
    expect(linkOnPort('ap', 'eth0', nodes, edges)?.id).toBe('sw')
    expect(linkOnPort('sw', '8', nodes, edges)).toBeUndefined()
  })
})

describe('withoutOffline', () => {
  it('removes offline nodes and their links', () => {
    const nodes = [device('sw'), client('tv'), client('phone', { online: false })]
    const edges = [edge('sw', 'tv'), edge('sw', 'phone')]
    const view = withoutOffline(nodes, edges)
    expect(view.nodes.map((n) => n.id)).toEqual(['sw', 'tv'])
    expect(view.edges.map((e) => e.target)).toEqual(['tv'])
    expect(view.hidden).toBe(1)
  })
})

describe('withoutHidden', () => {
  it('removes hidden devices and everything below them', () => {
    const nodes = [device('gw'), client('pve', { hidden: true }), client('vm'), client('tv')]
    const edges = [edge('gw', 'pve'), edge('pve', 'vm'), edge('gw', 'tv')]
    const view = withoutHidden(nodes, edges)
    expect(view.nodes.map((n) => n.id)).toEqual(['gw', 'tv'])
    expect(view.edges.map((e) => e.target)).toEqual(['tv'])
    expect(view.hidden).toBe(1)
  })
})

describe('withWifiNetworks', () => {
  it('puts each Wi-Fi network between the access point and its clients', () => {
    const ap: TopoNode = { id: 'dev:ap', kind: 'device', label: 'Bedroom', online: true }
    const phone: TopoNode = {
      id: 'mac:1',
      kind: 'client',
      label: 'phone',
      online: true,
      band: '5ghz',
    }
    const bulb: TopoNode = {
      id: 'mac:2',
      kind: 'client',
      label: 'bulb',
      online: true,
      band: '2.4ghz',
    }
    const tv: TopoNode = { id: 'mac:3', kind: 'client', label: 'tv', online: true, band: '5ghz' }
    const pc: TopoNode = { id: 'mac:4', kind: 'client', label: 'pc', online: true }
    const wifi = (target: string, net: string): TopoEdge => ({
      id: `e:${target}`,
      source: ap.id,
      target,
      kind: 'wifi',
      source_port: net,
    })
    const { nodes, edges } = withWifiNetworks(
      [ap, phone, bulb, tv, pc],
      [
        wifi(phone.id, 'Home · 5 GHz'),
        wifi(bulb.id, 'IOT · 2.4 GHz'),
        wifi(tv.id, 'Home · 5 GHz'),
        { id: 'e:pc', source: ap.id, target: pc.id, kind: 'fdb', source_port: 'LAN' },
      ],
    )
    const nets = nodes.filter((n) => n.kind === 'ssid')
    expect(nets.map((n) => [n.label, n.band])).toEqual([
      ['Home · 5 GHz', '5ghz'],
      ['IOT · 2.4 GHz', '2.4ghz'],
    ])
    expect(nets.every((n) => isWifiNetwork(n.id))).toBe(true)
    const parentOf = (id: string) => edges.find((e) => e.target === id)!.source
    expect(parentOf(phone.id)).toBe('wifi:dev:ap:Home · 5 GHz')
    expect(parentOf(tv.id)).toBe('wifi:dev:ap:Home · 5 GHz')
    expect(parentOf(bulb.id)).toBe('wifi:dev:ap:IOT · 2.4 GHz')
    expect(parentOf('wifi:dev:ap:Home · 5 GHz')).toBe(ap.id)
    expect(parentOf(pc.id)).toBe(ap.id) // wired: unchanged
  })
})

describe('collapsing an access point with Wi-Fi networks', () => {
  it('gathers its networks and their clients in one bubble', () => {
    const ap: TopoNode = { id: 'dev:ap', kind: 'device', label: 'Bedroom', online: true }
    const clients: TopoNode[] = ['a', 'b', 'c'].map((x) => ({
      id: `mac:${x}`,
      kind: 'client',
      label: x,
      online: true,
      band: x === 'c' ? '2.4ghz' : '5ghz',
    }))
    const wifi = (c: TopoNode, net: string): TopoEdge => ({
      id: `e:${c.id}`,
      source: ap.id,
      target: c.id,
      kind: 'wifi',
      source_port: net,
    })
    const g = withWifiNetworks(
      [ap, ...clients],
      [
        wifi(clients[0]!, 'Home · 5 GHz'),
        wifi(clients[1]!, 'Home · 5 GHz'),
        wifi(clients[2]!, 'IOT · 2.4 GHz'),
      ],
    )
    expect(clientCount(ap.id, g.nodes, g.edges)).toBe(3)
    const view = collapseClients(g.nodes, g.edges, 8, new Set(), new Set([ap.id]))
    expect(view.groups).toHaveLength(1)
    expect(view.groups[0]!.clients.map((c) => c.id).sort()).toEqual(['mac:a', 'mac:b', 'mac:c'])
    // The networks are gone with their clients; the AP stays.
    expect(view.nodes.map((n) => n.id)).toEqual([ap.id])
  })
})

describe('folding the VMs of a host', () => {
  const host: TopoNode = {
    id: 'pve',
    kind: 'device',
    role: 'server',
    label: 'proxmox',
    online: true,
    product: 'proxmox',
  }
  const vm = (id: string, product?: string): TopoNode => ({
    id,
    kind: 'device',
    role: 'server',
    label: id,
    online: true,
    product,
  })
  const sw: TopoNode = { id: 'sw', kind: 'device', role: 'switch', label: 'switch', online: true }
  const app: TopoNode = { id: 'app', kind: 'app', label: 'Grafana', online: true }
  const nodes = [host, vm('haos', 'homeassistant'), vm('master'), vm('nas', 'truenas'), sw, app]
  const edges: TopoEdge[] = [
    { id: '1', source: 'pve', target: 'haos', kind: 'lldp' },
    { id: '2', source: 'pve', target: 'master', kind: 'lldp' },
    { id: '3', source: 'pve', target: 'nas', kind: 'lldp' },
    { id: '4', source: 'pve', target: 'sw', kind: 'lldp' },
    { id: '5', source: 'master', target: 'app', kind: 'inferred' },
  ]

  it('groups every VM into a bubble when the user collapses the host, and their apps go too', () => {
    const v = collapseClients(nodes, edges, 8, new Set(), new Set(['pve']))
    expect(v.groups).toHaveLength(1)
    // Folded by the user: every child goes, the switch behind it too.
    expect(v.groups[0]!.clients.map((c) => c.id).sort()).toEqual(['haos', 'master', 'nas', 'sw'])
    expect(v.nodes.map((n) => n.id)).toEqual(['pve'])
    expect(clientCount('pve', nodes, edges)).toBe(3)
  })

  it('leaves them on the map otherwise', () => {
    const v = collapseClients(nodes, edges, 8, new Set())
    expect(v.groups).toHaveLength(0)
    expect(v.nodes).toHaveLength(6)
  })
})

describe('folding any node', () => {
  it('folds every child of a node the user collapses, switches and segments too', () => {
    const fw: TopoNode = { id: 'fw', kind: 'device', role: 'firewall', label: 'fw', online: true }
    const sw: TopoNode = { id: 'sw', kind: 'device', role: 'switch', label: 'sw', online: true }
    const seg: TopoNode = { id: 'seg', kind: 'segment', label: 'segment', online: true }
    const pc: TopoNode = { id: 'pc', kind: 'client', label: 'pc', online: true }
    const edges: TopoEdge[] = [
      { id: '1', source: 'fw', target: 'sw', kind: 'lldp' },
      { id: '2', source: 'sw', target: 'seg', kind: 'fdb' },
      { id: '3', source: 'seg', target: 'pc', kind: 'fdb' },
    ]
    // The unmanaged switch (segment) folds its single client.
    const seg1 = collapseClients([fw, sw, seg, pc], edges, 8, new Set(), new Set(['seg']))
    expect(seg1.groups.map((g) => g.clients.map((c) => c.id))).toEqual([['pc']])
    // The firewall folds the switch, and everything below goes with it.
    const all = collapseClients([fw, sw, seg, pc], edges, 8, new Set(), new Set(['fw']))
    expect(all.nodes.map((n) => n.id)).toEqual(['fw'])
    expect(all.groups[0]!.clients.map((c) => c.id)).toEqual(['sw'])
    // Not folded by the user: nothing of this is grouped automatically.
    expect(collapseClients([fw, sw, seg, pc], edges, 0, new Set()).nodes).toHaveLength(4)
  })
})
