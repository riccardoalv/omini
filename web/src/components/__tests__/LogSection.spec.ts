import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import type { LogEntry } from '@/lib/types'

import LogSection from '../LogSection.vue'
import { plugins } from './helpers'

vi.mock('@/lib/api', async (orig) => {
  const mod = await orig<typeof import('@/lib/api')>()
  return { ...mod, api: { ...mod.api, logs: vi.fn<typeof mod.api.logs>() } }
})

const entry = (
  level: LogEntry['level'],
  component: string,
  message: string,
  attrs = {},
): LogEntry => ({
  time: '2026-12-28T10:00:00Z',
  level,
  component,
  message,
  attrs: Object.entries(attrs).map(([key, value]) => ({ key, value: String(value) })),
})

describe('LogSection', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.mocked(api.logs)
      .mockReset()
      .mockResolvedValue([
        entry('ERROR', 'api', 'save snapshot', { err: 'disk full' }),
        entry('WARN', 'plugins', 'plugin gave an invalid answer', { plugin: 'omada' }),
        entry('INFO', 'collector', 'round done'),
        entry('DEBUG', 'plugins', 'plugin log', { stderr: 'hello' }),
      ])
  })
  afterEach(() => vi.useRealTimers())

  it('shows INFO and up, filters by level, part and text', async () => {
    const w = mount(LogSection, { global: { plugins: plugins() } })
    await flushPromises()
    const lines = () => w.findAll('[data-test=lines] li').map((l) => l.text())
    expect(lines()).toHaveLength(3)
    expect(lines()[1]).toContain('plugin=omada')

    await w.find('[data-test=level]').setValue('WARN')
    expect(lines()).toHaveLength(2)
    await w.find('[data-test=component]').setValue('plugins')
    expect(lines()).toEqual([expect.stringContaining('invalid answer')])

    await w.find('[data-test=component]').setValue('')
    await w.find('[data-test=level]').setValue('DEBUG')
    await w.find('[data-test=search]').setValue('HELLO')
    expect(lines()).toEqual([expect.stringContaining('stderr=hello')])
    w.unmount()
  })

  it('refreshes every few seconds while open', async () => {
    const w = mount(LogSection, { global: { plugins: plugins() } })
    await flushPromises()
    expect(api.logs).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(5000)
    expect(api.logs).toHaveBeenCalledTimes(2)
    w.unmount()
    await vi.advanceTimersByTimeAsync(10000)
    expect(api.logs).toHaveBeenCalledTimes(2)
  })
})
