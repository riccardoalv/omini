import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { createAppI18n } from '@/i18n'
import { api, ApiError } from '@/lib/api'
import type { AlertThresholds, AlertThresholdSettings } from '@/lib/types'

import AlertThresholdsSection from '../AlertThresholdsSection.vue'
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

const defaults: AlertThresholds = {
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
}

/** The server's answer: the thresholds, with weak_wifi turned off in another section. */
function answer(values: AlertThresholds): AlertThresholdSettings {
  return {
    values: { ...values, disabled_rules: ['weak_wifi'] },
    defaults: { ...defaults, disabled_rules: [] },
    rules: ['weak_wifi', 'disk_full'],
  }
}

describe('AlertThresholdsSection', () => {
  beforeEach(() => {
    vi.mocked(api.alertThresholds)
      .mockReset()
      .mockResolvedValue(answer({ ...defaults, wifi_errors_per_min: 600 }))
    vi.mocked(api.setAlertThresholds).mockReset()
  })

  it('shows the values with their units and defaults', async () => {
    const w = mount(AlertThresholdsSection, { global: { plugins: plugins() } })
    await flushPromises()
    expect(w.get<HTMLInputElement>('[data-test=th-wifi_errors_per_min]').element.value).toBe('600')
    expect(w.get<HTMLInputElement>('[data-test=th-weak_signal_dbm]').element.value).toBe('-75')
    expect(w.text()).toContain('Default: 120 errors/min')
    expect(w.text()).toContain('Default: 80 / 90 %')
    const uplink = w.get<HTMLSelectElement>('[data-test=th-slow_uplink_mbps]')
    expect(uplink.findAll('option').map((o) => o.text())).toEqual([
      '100 Mbps',
      '1 Gbps',
      '2.5 Gbps',
      '10 Gbps',
    ])
    // Nothing changed yet; the values differ from the defaults.
    expect(w.get('[data-test=thresholds-save]').attributes('disabled')).toBeDefined()
    expect(w.get('[data-test=thresholds-reset]').attributes('disabled')).toBeUndefined()
  })

  it('saves the changes and tells a refused value', async () => {
    const w = mount(AlertThresholdsSection, { global: { plugins: plugins() } })
    await flushPromises()
    const saved = { ...defaults, wifi_errors_per_min: 600, wired_errors_per_min: 5 }
    vi.mocked(api.setAlertThresholds).mockResolvedValueOnce(answer(saved))
    await w.get('[data-test=th-wired_errors_per_min]').setValue('5')
    await w.get('form').trigger('submit')
    await flushPromises()
    // The alert types turned off are not sent: they are another section's.
    expect(api.setAlertThresholds).toHaveBeenLastCalledWith(saved)
    expect(w.find('[data-test=thresholds-saved]').exists()).toBe(true)

    // The server's refusal is worded from its field and code, not its English.
    vi.mocked(api.setAlertThresholds).mockRejectedValueOnce(
      new ApiError(400, 'invalid alert thresholds: disk_crit_pct: percentages go from 1 to 100', {
        error: 'invalid alert thresholds: disk_crit_pct: percentages go from 1 to 100',
        field: 'disk_crit_pct',
        code: 'range',
      }),
    )
    await w.get('[data-test=th-disk_crit_pct]').setValue('91')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.get('[role=alert]').text()).toBe('Disk almost full from: from 1 to 100.')
  })

  it('tells a value it cannot save before sending it, in the language', async () => {
    const w = mount(AlertThresholdsSection, {
      global: { plugins: [createAppI18n('pt-BR')] },
    })
    await flushPromises()
    await w.get('[data-test=th-disk_warn_pct]').setValue('95') // above the critical 90
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.get('[role=alert]').text()).toBe(
      'Disco quase cheio a partir de: o aviso precisa ficar abaixo do nível crítico.',
    )
    await w.get('[data-test=th-disk_warn_pct]').setValue('80')
    const signal = w.get('[data-test=th-weak_signal_dbm]')
    expect(signal.attributes('step')).toBe('1')
    await signal.setValue('-72.5')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.get('[role=alert]').text()).toBe('Sinal Wi-Fi fraco abaixo de: um número inteiro.')
    await signal.setValue('-20')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.get('[role=alert]').text()).toBe('Sinal Wi-Fi fraco abaixo de: de -95 a -50.')
    expect(api.setAlertThresholds).not.toHaveBeenCalled()
  })

  it('resets to the defaults', async () => {
    const w = mount(AlertThresholdsSection, { global: { plugins: plugins() } })
    await flushPromises()
    vi.mocked(api.setAlertThresholds).mockResolvedValueOnce(answer(defaults))
    await w.get('[data-test=thresholds-reset]').trigger('click')
    await flushPromises()
    // Only the thresholds go back to their defaults, not the alert types.
    expect(api.setAlertThresholds).toHaveBeenLastCalledWith(defaults)
    expect(w.get<HTMLInputElement>('[data-test=th-wifi_errors_per_min]').element.value).toBe('120')
    expect(w.get('[data-test=thresholds-reset]').attributes('disabled')).toBeDefined()
  })
})
