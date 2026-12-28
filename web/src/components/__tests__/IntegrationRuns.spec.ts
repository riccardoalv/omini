import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import type { IntegrationRun } from '@/lib/types'

import IntegrationRuns from '../IntegrationRuns.vue'
import { plugins } from './helpers'

vi.mock('@/lib/api', async (orig) => {
  const mod = await orig<typeof import('@/lib/api')>()
  return { ...mod, api: { ...mod.api, integrationRuns: vi.fn<typeof mod.api.integrationRuns>() } }
})

const run = (id: number, over: Partial<IntegrationRun> = {}): IntegrationRun => ({
  id,
  integration_id: 3,
  action: 'collect',
  started_at: '2026-12-28T10:00:00Z',
  duration_ms: 1200,
  ok: true,
  devices: 4,
  ...over,
})

const mountRuns = (stamp = 'a') =>
  mount(IntegrationRuns, { props: { integrationId: 3, stamp }, global: { plugins: plugins() } })

describe('IntegrationRuns', () => {
  beforeEach(() => vi.mocked(api.integrationRuns).mockReset())

  it('shows each run and, opened, why a failed one failed', async () => {
    vi.mocked(api.integrationRuns).mockResolvedValue([
      run(2, {
        ok: false,
        devices: 0,
        failure: 'invalid_answer',
        error: 'plugin omada gave an invalid answer: invalid character',
        log: 'WARNING omini.plugin: left out devices[0].cpu_pct: nan',
      }),
      run(1, {
        ok: false,
        devices: 0,
        failure: 'reported',
        error: 'the controller refused the API key',
      }),
    ])
    const w = mountRuns()
    await flushPromises()
    expect(api.integrationRuns).toHaveBeenCalledWith(3)
    expect(w.text()).toContain('Invalid answer')
    expect(w.find('[data-test=run-1]').text()).toContain('the controller refused the API key')
    expect(w.find('[data-test=run-detail]').exists()).toBe(false)

    await w.find('[data-test=run-2]').trigger('click')
    const detail = w.find('[data-test=run-detail]')
    expect(detail.text()).toContain('gave an invalid answer')
    expect(detail.find('pre').text()).toContain('left out devices[0].cpu_pct')
    expect(w.find('[data-test=run-2]').attributes('aria-expanded')).toBe('true')
  })

  it('shows ten runs until asked for all, and reloads after a collection', async () => {
    vi.mocked(api.integrationRuns).mockResolvedValue(
      Array.from({ length: 14 }, (_, i) => run(14 - i)),
    )
    const w = mountRuns()
    await flushPromises()
    expect(w.findAll('li')).toHaveLength(10)
    await w.find('[data-test=runs-all]').trigger('click')
    expect(w.findAll('li')).toHaveLength(14)

    await w.setProps({ stamp: 'b' })
    await flushPromises()
    expect(api.integrationRuns).toHaveBeenCalledTimes(2)
  })

  it('says when there are none', async () => {
    vi.mocked(api.integrationRuns).mockResolvedValue([])
    const w = mountRuns()
    await flushPromises()
    expect(w.text()).toContain('No runs yet.')
  })
})
