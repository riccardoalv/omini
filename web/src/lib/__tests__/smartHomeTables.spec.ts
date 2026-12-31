import { describe, expect, it } from 'vitest'

import { canSplit, tableKind, tableSections, type ClientGroup } from '../graph'
import { groupSize, TABLE } from '../sizes'
import type { TopoNode } from '../types'

const dev = (id: string, type: string): TopoNode => ({
  id,
  kind: 'client',
  label: id,
  online: true,
  type,
})

const table = (clients: TopoNode[], kind: ClientGroup['table'] = 'smart_home'): ClientGroup => ({
  id: `tbl:sw|${kind}|`,
  parentId: 'sw',
  table: kind,
  online: clients.length,
  clients,
})

describe('smart home tables', () => {
  it('puts every smart home kind in the smart home table', () => {
    for (const type of ['smart_light', 'smart_switch', 'smart_plug', 'sensor', 'thermostat'])
      expect(tableKind(dev('x', type))).toBe('smart_home')
  })

  it('splits by what the devices do, the rest last', () => {
    const g = table([
      dev('hub', 'smart_home'),
      dev('lamp', 'smart_light'),
      dev('plug', 'smart_plug'),
      dev('strip', 'smart_light'),
      dev('fridge', 'appliance'),
    ])
    expect(tableSections(g).map((s) => [s.kind, s.clients.map((c) => c.id)])).toEqual([
      ['smart_light', ['lamp', 'strip']],
      ['smart_plug', ['plug']],
      ['appliance', ['fridge']],
      ['smart_home', ['hub']],
    ])
    expect(canSplit(g)).toBe(true)
  })

  it('splits only a smart home table with several kinds in it', () => {
    expect(canSplit(table([dev('a', 'smart_light'), dev('b', 'smart_light')]))).toBe(false)
    expect(canSplit(table([dev('a', 'computer'), dev('b', 'phone')], 'mixed'))).toBe(false)
  })

  it('grows by a heading per section when split', () => {
    const g = table([
      dev('lamp', 'smart_light'),
      dev('plug', 'smart_plug'),
      dev('hub', 'smart_home'),
    ])
    const flat = groupSize(g).height
    expect(groupSize({ ...g, sections: tableSections(g) }).height).toBe(flat + 3 * TABLE.section)
  })
})
