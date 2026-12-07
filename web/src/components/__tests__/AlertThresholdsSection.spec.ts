import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api, ApiError } from '@/lib/api'
import type { AlertThresholds } from '@/lib/types'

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

describe('AlertThresholdsSection', () => {
  beforeEach(() => {
    vi.mocked(api.alertThresholds)
      .mockReset()
      .mockResolvedValue({ values: { ...defaults, wifi_errors_per_min: 600 }, defaults })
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
    vi.mocked(api.setAlertThresholds).mockResolvedValueOnce({ values: saved, defaults })
    await w.get('[data-test=th-wired_errors_per_min]').setValue('5')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(api.setAlertThresholds).toHaveBeenLastCalledWith(saved)
    expect(w.find('[data-test=thresholds-saved]').exists()).toBe(true)

    vi.mocked(api.setAlertThresholds).mockRejectedValueOnce(
      new ApiError(
        400,
        'invalid alert thresholds: a warning level must be below its critical level',
      ),
    )
    await w.get('[data-test=th-disk_warn_pct]').setValue('95')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.get('[role=alert]').text()).toContain('warning level must be below')
  })

  it('resets to the defaults', async () => {
    const w = mount(AlertThresholdsSection, { global: { plugins: plugins() } })
    await flushPromises()
    vi.mocked(api.setAlertThresholds).mockResolvedValueOnce({ values: defaults, defaults })
    await w.get('[data-test=thresholds-reset]').trigger('click')
    await flushPromises()
    expect(api.setAlertThresholds).toHaveBeenLastCalledWith(defaults)
    expect(w.get<HTMLInputElement>('[data-test=th-wifi_errors_per_min]').element.value).toBe('120')
    expect(w.get('[data-test=thresholds-reset]').attributes('disabled')).toBeDefined()
  })
})
