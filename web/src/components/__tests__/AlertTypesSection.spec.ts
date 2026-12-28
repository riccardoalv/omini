import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { createAppI18n } from '@/i18n'
import en from '@/i18n/en'
import ptBR from '@/i18n/pt-BR'
import { api } from '@/lib/api'
import type { AlertSettings, AlertThresholdSettings } from '@/lib/types'

import AlertTypesSection from '../AlertTypesSection.vue'
import { plugins } from './helpers'

vi.mock('@/lib/api', async (orig) => {
  const mod = await orig<typeof import('@/lib/api')>()
  return {
    ...mod,
    api: {
      ...mod.api,
      alertThresholds: vi.fn<typeof mod.api.alertThresholds>(),
      setAlertThresholds: vi.fn<typeof mod.api.setAlertThresholds>(),
    },
  }
})

const base: AlertSettings = {
  wired_errors_per_min: 10,
  wifi_errors_per_min: 120,
  weak_signal_dbm: -75,
  disk_warn_pct: 80,
  disk_crit_pct: 90,
  cpu_warn_pct: 80,
  cpu_crit_pct: 95,
  cpu_temp_warn_c: 70,
  cpu_temp_crit_c: 85,
  slow_uplink_mbps: 1000,
  disabled_rules: [],
}

function answer(disabled: string[]): AlertThresholdSettings {
  return {
    values: { ...base, disabled_rules: disabled },
    defaults: base,
    rules: ['disk_full', 'fast_ethernet', 'weak_wifi'],
  }
}

const isOn = (w: ReturnType<typeof mount>, rule: string) =>
  w.get(`[data-test=type-${rule}] [role=switch]`).attributes('aria-checked') === 'true'

describe('AlertTypesSection', () => {
  beforeEach(() => {
    vi.mocked(api.alertThresholds)
      .mockReset()
      .mockResolvedValue(answer(['fast_ethernet']))
    vi.mocked(api.setAlertThresholds).mockReset()
  })

  it('lists every type by name, with those turned off', async () => {
    const w = mount(AlertTypesSection, { global: { plugins: plugins() } })
    await flushPromises()
    expect(w.findAll('.type .name').map((n) => n.text())).toEqual([
      'Disk almost full',
      'Link at 100 Mbps (Fast Ethernet)',
      'Weak Wi-Fi signal',
    ])
    expect(isOn(w, 'fast_ethernet')).toBe(false)
    expect(isOn(w, 'weak_wifi')).toBe(true)
    expect(w.get('[data-test=types-off]').text()).toBe('1 off')
    await w.get('[data-test=types-search]').setValue('wi-fi')
    expect(w.findAll('.type')).toHaveLength(1)
  })

  it('saves only the list at each switch, and turns all on', async () => {
    const w = mount(AlertTypesSection, { global: { plugins: plugins() } })
    await flushPromises()
    vi.mocked(api.setAlertThresholds).mockResolvedValueOnce(answer(['fast_ethernet', 'weak_wifi']))
    await w.get('[data-test=type-weak_wifi] [role=switch]').trigger('click')
    await flushPromises()
    expect(api.setAlertThresholds).toHaveBeenLastCalledWith({
      disabled_rules: ['fast_ethernet', 'weak_wifi'],
    })
    expect(isOn(w, 'weak_wifi')).toBe(false)
    expect(w.find('[data-test=types-saved]').exists()).toBe(true)

    vi.mocked(api.setAlertThresholds).mockResolvedValueOnce(answer([]))
    await w.get('[data-test=types-enable-all]').trigger('click')
    await flushPromises()
    expect(api.setAlertThresholds).toHaveBeenLastCalledWith({ disabled_rules: [] })
    expect(isOn(w, 'weak_wifi') && isOn(w, 'fast_ethernet')).toBe(true)
  })

  it('puts the switch back when saving fails, in the language', async () => {
    const w = mount(AlertTypesSection, { global: { plugins: [createAppI18n('pt-BR')] } })
    await flushPromises()
    expect(w.text()).toContain('Sinal Wi-Fi fraco')
    vi.mocked(api.setAlertThresholds).mockRejectedValueOnce(new Error('down'))
    await w.get('[data-test=type-weak_wifi] [role=switch]').trigger('click')
    await flushPromises()
    expect(isOn(w, 'weak_wifi')).toBe(true)
    expect(w.find('[role=alert]').exists()).toBe(true)
  })

  it('names every alert type in both languages', () => {
    const rules = Object.keys(en.insights.rules)
    const kinds = Object.keys(en.insights.kinds)
    expect(Object.keys(ptBR.insights.kinds).sort()).toEqual([...kinds].sort())
    // Every alert with texts is a type that can be turned off (wan_status raises wan_down and wan_degraded).
    for (const r of rules) expect(kinds).toContain(r)
  })
})
