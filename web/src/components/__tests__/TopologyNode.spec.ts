import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'

import TopologyNode from '../map/TopologyNode.vue'
import { plugins } from './helpers'

const mountNode = () =>
  mount(TopologyNode, {
    props: { data: { node: { id: 'x', kind: 'client', label: 'Ubuntu', online: true } } },
    global: { plugins: plugins(), stubs: { Handle: true } },
  })

describe('TopologyNode', () => {
  it('asks to toggle its children on middle click only', async () => {
    const w = mountNode()
    await w.get('.topo-node').trigger('auxclick', { button: 1 })
    await w.get('.topo-node').trigger('auxclick', { button: 2 })
    expect(w.emitted('toggle')).toHaveLength(1)
  })
})

describe('TopologyNode Wi-Fi network', () => {
  it('is a small picture with the network name, colored by band', () => {
    const w = mount(TopologyNode, {
      props: {
        data: {
          node: {
            id: 'wifi:dev:ap:IOT · 2.4 GHz',
            kind: 'ssid',
            label: 'IOT · 2.4 GHz',
            online: true,
            band: '2.4ghz',
          },
        },
      },
      global: { plugins: plugins(), stubs: { Handle: true } },
    })
    expect(w.get('[data-test=ssid]').text()).toBe('IOT · 2.4 GHz')
    expect(w.get('.ssid-icon').classes()).toContain('band-2.4ghz')
    expect(w.get('.topo-node').classes()).toContain('ssid')
  })
})

describe('TopologyNode traffic badge', () => {
  it('is on top of every node, compact on a client', () => {
    const at = (kind: 'client' | 'device') =>
      mount(TopologyNode, {
        props: {
          data: {
            node: { id: 'x', kind, label: 'x', online: true },
            flow: { down: 1e6, up: 1e5 },
          },
        },
        global: { plugins: plugins(), stubs: { Handle: true } },
      })
        .get('[data-test=node-flow]')
        .classes()
    expect(at('client')).toContain('compact')
    expect(at('device')).not.toContain('compact')
  })
})

describe('TopologyNode alert', () => {
  const node = { id: 'dev:fw', kind: 'device' as const, label: 'fw', online: true }
  it('marks a node with an open critical or warning alert', () => {
    const w = mount(TopologyNode, {
      props: { data: { node, alert: 'critical' as const } },
      global: { plugins: plugins(), stubs: { Handle: true } },
    })
    expect(w.get('[data-test=node-alert]').classes()).toContain('critical')
  })
  it('does not mark informative alerts', () => {
    const w = mount(TopologyNode, {
      props: { data: { node, alert: 'info' as const } },
      global: { plugins: plugins(), stubs: { Handle: true } },
    })
    expect(w.find('[data-test=node-alert]').exists()).toBe(false)
  })
})

describe('TopologyNode note', () => {
  const withNote = (note?: string) =>
    mount(TopologyNode, {
      props: { data: { node: { id: 'x', kind: 'client', label: 'NAS', online: true, note } } },
      global: { plugins: plugins(), stubs: { Handle: true } },
    })

  it('marks a node that has a note, which shows on hover', () => {
    const mark = withNote('Living room, bought 2024').get('[data-test=node-note]')
    expect(mark.attributes('title')).toBe('Living room, bought 2024')
  })

  it('does not mark a node without a note', () => {
    expect(withNote().find('[data-test=node-note]').exists()).toBe(false)
  })
})

describe('TopologyNode muted', () => {
  it('has a small muted mark when its alerts are muted', () => {
    const at = (muted: boolean) =>
      mount(TopologyNode, {
        props: { data: { node: { id: 'x', kind: 'device', label: 'NAS', online: true }, muted } },
        global: { plugins: plugins(), stubs: { Handle: true } },
      })
    expect(at(true).get('[data-test=node-muted]').attributes('title')).toBe('Alerts muted')
    expect(at(false).find('[data-test=node-muted]').exists()).toBe(false)
  })
})
