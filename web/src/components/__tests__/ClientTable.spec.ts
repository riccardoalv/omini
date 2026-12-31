import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'

import { tableSections, type ClientGroup } from '@/lib/graph'
import type { TopoNode } from '@/lib/types'

import ClientTable from '../map/ClientTable.vue'
import { plugins } from './helpers'

const pc = (id: string, extra: Partial<TopoNode> = {}): TopoNode => ({
  id,
  kind: 'client',
  label: id,
  online: true,
  type: 'computer',
  ...extra,
})

const group: ClientGroup = {
  id: 'tbl:sw|computers|',
  parentId: 'sw',
  table: 'computers',
  online: 1,
  clients: [
    pc('pc1', { ip: '10.0.0.5' }),
    pc('laptop', { online: false, band: '5ghz', signal_dbm: -80 }),
  ],
  links: {
    pc1: {
      id: 'e1',
      source: 'sw',
      target: 'pc1',
      kind: 'fdb',
      source_port: 'Gi1/0/2',
      speed_mbps: 1000,
    },
    laptop: { id: 'e2', source: 'sw', target: 'laptop', kind: 'wifi' },
  },
}

const mountTable = (selectedId?: string) =>
  mount(ClientTable, {
    props: { data: { group, alerts: new Map([['pc1', 'critical' as const]]) }, selectedId },
    global: { plugins: plugins(), stubs: { Handle: true } },
  })

describe('ClientTable', () => {
  it('lists its clients with where each one is attached', () => {
    const w = mountTable('laptop')
    expect(w.get('header').text()).toContain('Computers')
    expect(w.get('.count').text()).toBe('2')
    const rows = w.findAll('[data-test=table-row]')
    expect(rows).toHaveLength(2)
    expect(rows[0]!.text()).toContain('pc1')
    expect(rows[0]!.text()).toContain('10.0.0.5')
    expect(rows[0]!.get('.where').text()).toBe('Gi1/0/2 · 1G')
    expect(rows[0]!.find('.alert.critical').exists()).toBe(true)
    // A Wi-Fi client: its band and signal, weak in orange; offline dimmed.
    expect(rows[1]!.get('.where').text()).toBe('5 GHz · -80 dBm')
    expect(rows[1]!.get('.where').classes()).toContain('weak')
    expect(rows[1]!.classes()).toEqual(expect.arrayContaining(['offline', 'selected']))
  })

  it('opens a client from its row, and folds the table into a bubble', async () => {
    const w = mountTable()
    await w.findAll('[data-test=table-row]')[1]!.trigger('click')
    await w.get('[data-test=table-fold]').trigger('click')
    expect(w.emitted('pick')).toEqual([['laptop']])
    expect(w.emitted('fold')).toHaveLength(1)
  })

  it('shows a smart home table split by kind', () => {
    const clients = [
      pc('lamp', { type: 'smart_light' }),
      pc('hub', { type: 'smart_home' }),
      pc('strip', { type: 'smart_light' }),
    ]
    const smart: ClientGroup = {
      id: 'tbl:sw|smart_home|',
      parentId: 'sw',
      table: 'smart_home',
      online: 3,
      clients,
    }
    const w = mount(ClientTable, {
      props: { data: { group: { ...smart, sections: tableSections(smart) }, alerts: new Map() } },
      global: { plugins: plugins(), stubs: { Handle: true } },
    })
    const headings = w.findAll('[data-test=table-section]')
    expect(headings.map((h) => h.text())).toEqual(['Lights2', 'Other1'])
    expect(w.findAll('[data-test=table-row]').map((r) => r.text())).toEqual([
      'lamp',
      'strip',
      'hub',
    ])
  })

  it('has no headings in a table of one kind', () => {
    expect(mountTable().find('[data-test=table-section]').exists()).toBe(false)
  })
})
