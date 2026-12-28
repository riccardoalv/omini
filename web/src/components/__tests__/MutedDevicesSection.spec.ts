import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { createAppI18n } from '@/i18n'
import { api } from '@/lib/api'
import { mutesState } from '@/lib/mutes'
import type { InventoryEntry } from '@/lib/types'

import MutedDevicesSection from '../MutedDevicesSection.vue'
import { plugins } from './helpers'

vi.mock('@/lib/api', async (orig) => {
  const mod = await orig<typeof import('@/lib/api')>()
  return {
    ...mod,
    api: {
      ...mod.api,
      mutes: vi.fn<typeof mod.api.mutes>(),
      unmuteNode: vi.fn<typeof mod.api.unmuteNode>(),
      inventory: vi.fn<typeof mod.api.inventory>(),
    },
  }
})

const entry = (id: string, label: string, alias?: string): InventoryEntry => ({
  id,
  kind: 'device',
  label,
  alias,
  hidden: false,
  first_seen: '2026-10-01T00:00:00Z',
  last_seen: '2026-10-07T00:00:00Z',
  online: true,
})

describe('MutedDevicesSection', () => {
  beforeEach(() => {
    mutesState.list = []
    vi.mocked(api.mutes)
      .mockReset()
      .mockResolvedValue([
        { node_id: 'dev:sw', muted_at: '2026-12-28T10:00:00Z' },
        {
          node_id: 'dev:nas',
          until: new Date(Date.now() + 3600_000).toISOString(),
          muted_at: '2026-12-28T10:00:00Z',
        },
      ])
    vi.mocked(api.inventory)
      .mockReset()
      .mockResolvedValue([entry('dev:sw', 'sw-core'), entry('dev:nas', 'nas', 'Storage')])
    vi.mocked(api.unmuteNode).mockReset().mockResolvedValue()
  })

  it('lists the muted devices by name, and unmutes one', async () => {
    const w = mount(MutedDevicesSection, { global: { plugins: plugins() } })
    await flushPromises()
    const rows = w.findAll('[data-test=muted-device]')
    expect(rows.map((r) => r.text())).toEqual([
      expect.stringMatching(/^Storage.*Muted until/),
      expect.stringMatching(/^sw-core.*Muted/),
    ])
    await rows[1]!.get('[data-test=muted-unmute]').trigger('click')
    await flushPromises()
    expect(api.unmuteNode).toHaveBeenCalledWith('dev:sw')
    expect(w.findAll('[data-test=muted-device]')).toHaveLength(1)
  })

  it('says when none is muted, in the language', async () => {
    vi.mocked(api.mutes).mockResolvedValue([])
    const w = mount(MutedDevicesSection, { global: { plugins: [createAppI18n('pt-BR')] } })
    await flushPromises()
    expect(w.get('[data-test=no-mutes]').text()).toBe('Nenhum dispositivo silenciado.')
  })
})
