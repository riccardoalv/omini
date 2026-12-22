import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'

import { plugins } from '@/components/__tests__/helpers'
import { api, ApiError } from '@/lib/api'

import SettingsView from '../SettingsView.vue'

vi.mock('@/lib/api', async (orig) => {
  const mod = await orig<typeof import('@/lib/api')>()
  return {
    ...mod,
    api: {
      ...mod.api,
      health: vi.fn<typeof mod.api.health>().mockResolvedValue({ status: 'ok', version: '0.4.0' }),
      notifierTypes: vi.fn<typeof mod.api.notifierTypes>().mockResolvedValue([]),
      notifiers: vi.fn<typeof mod.api.notifiers>().mockResolvedValue([]),
      notifierSettings: vi
        .fn<typeof mod.api.notifierSettings>()
        .mockResolvedValue({ public_url: '' }),
      plugins: vi.fn<typeof mod.api.plugins>().mockResolvedValue([]),
      changePassword: vi.fn<typeof mod.api.changePassword>(),
      apiTokens: vi.fn<typeof mod.api.apiTokens>().mockResolvedValue([]),
      mapSettings: vi.fn<typeof mod.api.mapSettings>().mockResolvedValue({
        offline_visible_hours: 1,
        forget_after_days: 0,
        forget_random_only: true,
      }),
      setMapSettings: vi.fn<typeof mod.api.setMapSettings>(),
      previewMapSettings: vi.fn<typeof mod.api.previewMapSettings>().mockResolvedValue({
        offline_visible_hours: 1,
        forget_after_days: 0,
        forget_random_only: true,
        would_forget: [],
      }),
    },
  }
})

describe('SettingsView', () => {
  it('shows one section at a time from the menu, kept in the address', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/settings', component: SettingsView }],
    })
    await router.push('/settings')
    const w = mount(SettingsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    expect(w.find('#s-theme').exists()).toBe(true)
    expect(w.find('[data-test=notifications]').exists()).toBe(false)

    await w.get('[data-test=section-notifications]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.section).toBe('notifications')
    expect(w.find('[data-test=notifications]').exists()).toBe(true)
    expect(w.find('#s-theme').exists()).toBe(false)
    // No plugin list here: the store lives in Integrations.
    expect(w.text()).not.toContain('Open the store')
    expect(api.plugins).not.toHaveBeenCalled()

    await w.get('[data-test=section-about]').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('Version 0.4.0')
    expect(w.get('[data-test=diagnostics]').attributes('href')).toBe('/api/diagnostics')
    expect(w.get('[data-test=report]').attributes('href')).toContain('/issues/new')

    await w.get('[data-test=section-tokens]').trigger('click')
    await flushPromises()
    expect(w.find('[data-test=api-tokens]').exists()).toBe(true)
    expect(api.apiTokens).toHaveBeenCalled()
  })
  it('changes the password, checking it before sending', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/settings', component: SettingsView }],
    })
    await router.push('/settings?section=account')
    const w = mount(SettingsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    await w.get('[data-test=change-password]').trigger('click')
    const [current, next, again] = w.findAll('[data-test=password-form] input')
    await current!.setValue('old password')
    await next!.setValue('new password')
    await again!.setValue('new passw0rd')
    await w.get('[data-test=password-form]').trigger('submit')
    expect(w.text()).toContain('do not match')
    expect(api.changePassword).not.toHaveBeenCalled()

    vi.mocked(api.changePassword).mockRejectedValueOnce(new ApiError(403, 'wrong'))
    await again!.setValue('new password')
    await w.get('[data-test=password-form]').trigger('submit')
    await flushPromises()
    expect(api.changePassword).toHaveBeenCalledWith('old password', 'new password')
    expect(w.text()).toContain('current password is wrong')

    vi.mocked(api.changePassword).mockResolvedValueOnce(undefined)
    await w.get('[data-test=password-form]').trigger('submit')
    await flushPromises()
    expect(w.find('[data-test=password-form]').exists()).toBe(false)
    expect(w.find('[data-test=password-saved]').exists()).toBe(true)
  })
  it('sets how long devices that left are kept', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/settings', component: SettingsView }],
    })
    await router.push('/settings?section=map')
    const w = mount(SettingsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    const visible = w.get<HTMLSelectElement>('#s-offline-visible')
    expect(visible.element.value).toBe('1')
    expect(visible.findAll('option').map((o) => o.text())).toEqual(['1 hour', '24 hours', '7 days'])
    const forget = w.get<HTMLSelectElement>('#s-forget')
    expect(forget.element.value).toBe('0')
    expect(forget.find('option').text()).toBe('Never')
    // Forgetting is off: nothing to narrow down.
    expect(w.find('[data-test=forget-random-only]').exists()).toBe(false)

    vi.mocked(api.setMapSettings).mockResolvedValueOnce({
      offline_visible_hours: 24,
      forget_after_days: 0,
      forget_random_only: true,
    })
    await visible.setValue('24')
    await flushPromises()
    expect(api.setMapSettings).toHaveBeenLastCalledWith({ offline_visible_hours: 24 })

    vi.mocked(api.setMapSettings).mockResolvedValueOnce({
      offline_visible_hours: 24,
      forget_after_days: 30,
      forget_random_only: true,
    })
    await forget.setValue('30')
    await flushPromises()
    expect(api.setMapSettings).toHaveBeenLastCalledWith({ forget_after_days: 30 })
    const randomOnly = w.get('[data-test=forget-random-only]')
    expect(randomOnly.attributes('aria-checked')).toBe('true')

    vi.mocked(api.setMapSettings).mockRejectedValueOnce(
      new ApiError(400, 'invalid retention setting'),
    )
    await randomOnly.trigger('click')
    await flushPromises()
    expect(api.setMapSettings).toHaveBeenLastCalledWith({ forget_random_only: false })
    expect(w.get('[role=alert]').text()).toContain('invalid retention setting')
    expect(randomOnly.attributes('aria-checked')).toBe('true')
  })
  it('asks before forgetting devices, naming them', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/settings', component: SettingsView }],
    })
    await router.push('/settings?section=map')
    const w = mount(SettingsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    vi.mocked(api.setMapSettings).mockClear()
    const gone = (n: number) =>
      Array.from({ length: n }, (_, i) => ({
        id: `mac:da:a1:19:00:00:0${i}`,
        label: `phone-${i}`,
        last_seen: '2026-12-01T00:00:00Z',
      }))
    vi.mocked(api.previewMapSettings).mockResolvedValue({
      offline_visible_hours: 1,
      forget_after_days: 7,
      forget_random_only: true,
      would_forget: gone(7),
    })
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    const forget = w.get<HTMLSelectElement>('#s-forget')

    // Cancelled: nothing saved, the select shows the setting kept.
    await forget.setValue('7')
    await flushPromises()
    expect(api.previewMapSettings).toHaveBeenLastCalledWith({ forget_after_days: 7 })
    expect(confirm).toHaveBeenLastCalledWith(
      'Forget 7 devices now? They leave the device list for good: phone-0, phone-1, phone-2, phone-3, phone-4, and 2 more',
    )
    expect(api.setMapSettings).not.toHaveBeenCalled()
    expect(forget.element.value).toBe('0')

    // Confirmed: saved.
    confirm.mockReturnValue(true)
    vi.mocked(api.setMapSettings).mockResolvedValueOnce({
      offline_visible_hours: 1,
      forget_after_days: 7,
      forget_random_only: true,
    })
    await forget.setValue('7')
    await flushPromises()
    expect(api.setMapSettings).toHaveBeenLastCalledWith({ forget_after_days: 7 })
    expect(forget.element.value).toBe('7')

    // Turning "private MACs only" off asks too.
    vi.mocked(api.previewMapSettings).mockResolvedValueOnce({
      offline_visible_hours: 1,
      forget_after_days: 7,
      forget_random_only: false,
      would_forget: gone(1),
    })
    confirm.mockReturnValue(false)
    await w.get('[data-test=forget-random-only]').trigger('click')
    await flushPromises()
    expect(api.previewMapSettings).toHaveBeenLastCalledWith({ forget_random_only: false })
    expect(confirm).toHaveBeenLastCalledWith(
      'Forget 1 device now? It leaves the device list for good: phone-0',
    )
    expect(api.setMapSettings).toHaveBeenCalledTimes(1)
    expect(w.get('[data-test=forget-random-only]').attributes('aria-checked')).toBe('true')

    // Nothing to forget: saved without asking.
    confirm.mockClear()
    vi.mocked(api.previewMapSettings).mockResolvedValueOnce({
      offline_visible_hours: 1,
      forget_after_days: 30,
      forget_random_only: true,
      would_forget: [],
    })
    vi.mocked(api.setMapSettings).mockResolvedValue({
      offline_visible_hours: 1,
      forget_after_days: 30,
      forget_random_only: true,
    })
    await forget.setValue('30')
    await flushPromises()
    expect(confirm).not.toHaveBeenCalled()
    expect(api.setMapSettings).toHaveBeenLastCalledWith({ forget_after_days: 30 })
    // Where the map keeps offline devices forgets nothing: no preview.
    vi.mocked(api.previewMapSettings).mockClear()
    await w.get('#s-offline-visible').setValue('24')
    await flushPromises()
    expect(api.previewMapSettings).not.toHaveBeenCalled()
    confirm.mockRestore()
  })
})
