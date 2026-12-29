<script setup lang="ts">
import {
  Bell,
  Gauge,
  Info,
  KeyRound,
  Map as MapIcon,
  Palette,
  ScrollText,
  ShieldAlert,
  UserRound,
} from 'lucide-vue-next'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'

import AlertThresholdsSection from '@/components/AlertThresholdsSection.vue'
import AlertTypesSection from '@/components/AlertTypesSection.vue'
import LogSection from '@/components/LogSection.vue'
import MutedDevicesSection from '@/components/MutedDevicesSection.vue'
import ApiTokensSection from '@/components/ApiTokensSection.vue'
import NotificationsSection from '@/components/NotificationsSection.vue'
import ToggleSwitch from '@/components/ToggleSwitch.vue'
import { locales } from '@/i18n'
import { api, ApiError } from '@/lib/api'
import { prefs } from '@/lib/prefs'
import { session, setLocale, signOut } from '@/lib/session'
import type { ForgetCandidate, MapSettings } from '@/lib/types'

/**
 * Settings: a menu of sections on the left, the section on the right
 * (`?section=` keeps it in the address, so a link can open notifications).
 */
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const version = ref('')

// Changing the admin password (Account).
const pw = ref({
  open: false,
  current: '',
  next: '',
  confirm: '',
  busy: false,
  error: '',
  saved: false,
})
function openPassword() {
  pw.value = {
    open: true,
    current: '',
    next: '',
    confirm: '',
    busy: false,
    error: '',
    saved: false,
  }
}
async function savePassword() {
  const p = pw.value
  p.error = ''
  if (p.next.length < 8) return (p.error = t('settings.password.tooShort'))
  if (p.next !== p.confirm) return (p.error = t('settings.password.mismatch'))
  p.busy = true
  try {
    await api.changePassword(p.current, p.next)
    pw.value = {
      open: false,
      current: '',
      next: '',
      confirm: '',
      busy: false,
      error: '',
      saved: true,
    }
  } catch (e) {
    p.error =
      e instanceof ApiError && e.status === 403
        ? t('settings.password.wrong')
        : e instanceof ApiError
          ? e.message
          : t('common.error')
  } finally {
    p.busy = false
  }
}

const sections = [
  { id: 'general', icon: Palette },
  { id: 'map', icon: MapIcon },
  { id: 'changes', icon: ShieldAlert },
  { id: 'alerts', icon: Gauge },
  { id: 'notifications', icon: Bell },
  { id: 'tokens', icon: KeyRound },
  { id: 'account', icon: UserRound },
  { id: 'log', icon: ScrollText },
  { id: 'about', icon: Info },
] as const
type Section = (typeof sections)[number]['id']

const current = computed<Section>(() => {
  const s = route.query.section
  return sections.some((x) => x.id === s) ? (s as Section) : 'general'
})
function go(id: Section) {
  void router.replace({ query: { ...route.query, section: id } })
}

// Destructive changes (cutting Omini or other gear off): off by default.
const allowDestructive = ref(false)
const dnsDomain = ref('')
const changesError = ref('')
async function saveDomain() {
  changesError.value = ''
  try {
    dnsDomain.value = (await api.setChangeSettings({ dns_domain: dnsDomain.value })).dns_domain
  } catch (e) {
    changesError.value = e instanceof ApiError ? e.message : t('common.error')
  }
}
async function setAllowDestructive(on: boolean) {
  changesError.value = ''
  try {
    allowDestructive.value = (
      await api.setChangeSettings({ allow_destructive: on })
    ).allow_destructive
  } catch (e) {
    changesError.value = e instanceof ApiError ? e.message : t('common.error')
  }
}

// How long devices that left are kept (Map): on the map, then in the device list.
const OFFLINE_VISIBLE_HOURS = [1, 24, 168]
const FORGET_AFTER_DAYS = [0, 1, 7, 30, 90, 365]
const retention = ref<MapSettings | null>(null)
const retentionError = ref('')
/** The choices, with a value set another way (the API) kept visible. */
const forgetChoices = computed(() => {
  const d = retention.value?.forget_after_days ?? 0
  return FORGET_AFTER_DAYS.includes(d)
    ? FORGET_AFTER_DAYS
    : [...FORGET_AFTER_DAYS, d].sort((a, b) => a - b)
})
function durationLabel(hoursOrDays: number, unit: 'hours' | 'days'): string {
  if (unit === 'hours' && hoursOrDays > 24 && hoursOrDays % 24 === 0)
    return durationLabel(hoursOrDays / 24, 'days')
  if (unit === 'days' && hoursOrDays === 0) return t('settings.retention.never')
  return t(`settings.retention.${unit}`, { n: hoursOrDays }, hoursOrDays)
}
/** How many forgotten devices the confirmation names; the rest are counted. */
const FORGET_NAMED = 5
function forgetNames(gone: ForgetCandidate[]): string {
  const names = gone.slice(0, FORGET_NAMED).map((d) => d.label || d.hostname || d.mac || d.id)
  if (gone.length > FORGET_NAMED)
    names.push(t('settings.retention.andMore', { n: gone.length - FORGET_NAMED }))
  return names.join(', ')
}
/**
 * Saves the map settings. A change of what is forgotten asks first, naming
 * the devices it would remove (as Delete selected does); cancelled, nothing
 * is saved and the select shows the setting kept.
 */
async function setRetention(input: Partial<MapSettings>, select?: HTMLSelectElement) {
  retentionError.value = ''
  try {
    if (input.forget_after_days !== undefined || input.forget_random_only !== undefined) {
      const gone = (await api.previewMapSettings(input)).would_forget
      const ask = { n: gone.length, names: forgetNames(gone) }
      if (gone.length && !window.confirm(t('settings.retention.confirmForget', ask, gone.length))) {
        if (select && retention.value) select.value = String(retention.value.forget_after_days)
        return
      }
    }
    retention.value = await api.setMapSettings(input)
  } catch (e) {
    if (select && retention.value) select.value = String(retention.value.forget_after_days)
    retentionError.value = e instanceof ApiError ? e.message : t('common.error')
  }
}

onMounted(async () => {
  try {
    retention.value = await api.mapSettings()
  } catch {
    // the rows are left out
  }
  try {
    version.value = (await api.health()).version
  } catch {
    // version is informative only
  }
  try {
    const cs = await api.changeSettings()
    allowDestructive.value = cs.allow_destructive
    dnsDomain.value = cs.dns_domain ?? ''
  } catch {
    // shown as off
  }
})
</script>

<template>
  <div class="page settings">
    <header class="page-header">
      <div>
        <h1>{{ t('settings.title') }}</h1>
        <p class="muted">{{ t('settings.subtitle') }}</p>
      </div>
    </header>

    <div class="layout">
      <nav class="menu" :aria-label="t('settings.title')">
        <button
          v-for="s in sections"
          :key="s.id"
          type="button"
          class="menu-item"
          :class="{ current: current === s.id }"
          :aria-current="current === s.id ? 'page' : undefined"
          :data-test="`section-${s.id}`"
          @click="go(s.id)"
        >
          <component :is="s.icon" :size="18" />
          <span>
            <strong>{{ t(`settings.sections.${s.id}.title`) }}</strong>
            <small class="muted">{{ t(`settings.sections.${s.id}.hint`) }}</small>
          </span>
        </button>
      </nav>

      <div class="content">
        <header class="content-head">
          <h2>{{ t(`settings.sections.${current}.title`) }}</h2>
          <p class="muted">{{ t(`settings.sections.${current}.hint`) }}</p>
        </header>

        <template v-if="current === 'general'">
          <div class="rows card">
            <div class="row">
              <div class="row-text">
                <label for="s-theme">{{ t('settings.theme') }}</label>
                <small class="muted">{{ t('settings.themeHint') }}</small>
              </div>
              <select id="s-theme" v-model="prefs.theme" class="select">
                <option value="system">{{ t('settings.themeSystem') }}</option>
                <option value="dark">{{ t('settings.themeDark') }}</option>
                <option value="light">{{ t('settings.themeLight') }}</option>
              </select>
            </div>
            <div class="row">
              <div class="row-text">
                <label for="s-locale">{{ t('settings.language') }}</label>
                <small class="muted">{{ t('settings.languageHint') }}</small>
              </div>
              <select
                id="s-locale"
                :value="prefs.locale"
                class="select"
                @change="setLocale(($event.target as HTMLSelectElement).value)"
              >
                <option v-for="l in locales" :key="l.code" :value="l.code">{{ l.name }}</option>
              </select>
            </div>
          </div>
        </template>

        <template v-else-if="current === 'map'">
          <div class="rows card">
            <div class="row">
              <div class="row-text">
                <label for="s-threshold">{{ t('settings.collapseThreshold') }}</label>
                <small class="muted">{{ t('settings.collapseHint') }}</small>
              </div>
              <input
                id="s-threshold"
                v-model.number="prefs.collapseThreshold"
                class="input short"
                type="number"
                min="2"
                max="100"
              />
            </div>
            <template v-if="retention">
              <div class="row">
                <div class="row-text">
                  <label for="s-offline-visible">{{
                    t('settings.retention.offlineVisible')
                  }}</label>
                  <small class="muted">{{ t('settings.retention.offlineVisibleHint') }}</small>
                </div>
                <select
                  id="s-offline-visible"
                  class="select"
                  :value="retention.offline_visible_hours"
                  @change="
                    setRetention({
                      offline_visible_hours: Number(($event.target as HTMLSelectElement).value),
                    })
                  "
                >
                  <option v-for="h in OFFLINE_VISIBLE_HOURS" :key="h" :value="h">
                    {{ durationLabel(h, 'hours') }}
                  </option>
                </select>
              </div>
              <div class="row">
                <div class="row-text">
                  <label for="s-forget">{{ t('settings.retention.forget') }}</label>
                  <small class="muted">{{ t('settings.retention.forgetHint') }}</small>
                </div>
                <select
                  id="s-forget"
                  class="select"
                  :value="retention.forget_after_days"
                  @change="
                    setRetention(
                      {
                        forget_after_days: Number(($event.target as HTMLSelectElement).value),
                      },
                      $event.target as HTMLSelectElement,
                    )
                  "
                >
                  <option v-for="d in forgetChoices" :key="d" :value="d">
                    {{ durationLabel(d, 'days') }}
                  </option>
                </select>
              </div>
              <div v-if="retention.forget_after_days > 0" class="row">
                <div class="row-text">
                  <span class="label">{{ t('settings.retention.randomOnly') }}</span>
                  <small class="muted">{{ t('settings.retention.randomOnlyHint') }}</small>
                </div>
                <ToggleSwitch
                  :model-value="retention.forget_random_only"
                  :label="t('settings.retention.randomOnly')"
                  data-test="forget-random-only"
                  @update:model-value="setRetention({ forget_random_only: $event })"
                />
              </div>
            </template>
            <p v-if="retentionError" class="error" role="alert">{{ retentionError }}</p>
          </div>
        </template>

        <template v-else-if="current === 'changes'">
          <div class="rows card">
            <div class="row">
              <div class="row-text">
                <span class="label">{{ t('settings.changes.destructive') }}</span>
                <small class="muted">{{ t('settings.changes.destructiveHint') }}</small>
              </div>
              <ToggleSwitch
                :model-value="allowDestructive"
                :label="t('settings.changes.destructive')"
                data-test="allow-destructive"
                @update:model-value="setAllowDestructive"
              />
            </div>
            <div class="row">
              <div class="row-text">
                <span class="label">{{ t('settings.changes.domain') }}</span>
                <small class="muted">{{ t('settings.changes.domainHint') }}</small>
              </div>
              <form class="domain" @submit.prevent="saveDomain">
                <input
                  v-model="dnsDomain"
                  class="input mono"
                  placeholder="home.arpa"
                  :aria-label="t('settings.changes.domain')"
                  data-test="dns-domain"
                />
                <button class="btn" type="submit">{{ t('common.save') }}</button>
              </form>
            </div>
            <p v-if="changesError" class="error" role="alert">{{ changesError }}</p>
          </div>
        </template>

        <template v-else-if="current === 'alerts'">
          <AlertThresholdsSection />
          <AlertTypesSection />
          <MutedDevicesSection />
        </template>

        <NotificationsSection v-else-if="current === 'notifications'" />

        <ApiTokensSection v-else-if="current === 'tokens'" />

        <LogSection v-else-if="current === 'log'" />

        <template v-else-if="current === 'account'">
          <div class="rows card">
            <div class="row">
              <div class="row-text">
                <span class="label">{{
                  t('settings.signedInAs', { name: session.username })
                }}</span>
                <small class="muted">{{ t('settings.accountHint') }}</small>
              </div>
              <button class="btn" data-test="sign-out" @click="signOut">
                {{ t('auth.signOut') }}
              </button>
            </div>
            <div class="row">
              <div class="row-text">
                <span class="label">{{ t('settings.password.title') }}</span>
                <small class="muted">{{ t('settings.password.hint') }}</small>
                <small v-if="pw.saved" class="ok" data-test="password-saved">{{
                  t('settings.password.saved')
                }}</small>
              </div>
              <button v-if="!pw.open" class="btn" data-test="change-password" @click="openPassword">
                {{ t('settings.password.change') }}
              </button>
            </div>
            <form
              v-if="pw.open"
              class="row password"
              data-test="password-form"
              @submit.prevent="savePassword"
            >
              <input
                v-model="pw.current"
                class="input"
                type="password"
                autocomplete="current-password"
                :placeholder="t('settings.password.current')"
                :aria-label="t('settings.password.current')"
                required
              />
              <input
                v-model="pw.next"
                class="input"
                type="password"
                autocomplete="new-password"
                :placeholder="t('settings.password.new')"
                :aria-label="t('settings.password.new')"
                required
              />
              <input
                v-model="pw.confirm"
                class="input"
                type="password"
                autocomplete="new-password"
                :placeholder="t('settings.password.confirm')"
                :aria-label="t('settings.password.confirm')"
                required
              />
              <p v-if="pw.error" class="error" role="alert">{{ pw.error }}</p>
              <div class="actions">
                <button class="btn" type="button" @click="pw.open = false">
                  {{ t('settings.password.cancel') }}
                </button>
                <button class="btn primary" type="submit" :disabled="pw.busy">
                  {{ t('settings.password.save') }}
                </button>
              </div>
            </form>
          </div>
        </template>

        <template v-else>
          <div class="rows card">
            <div class="row">
              <div class="row-text">
                <span class="label">Omini</span>
                <small class="muted">{{ t('settings.version', { v: version || '…' }) }}</small>
              </div>
              <a
                class="btn"
                href="https://github.com/riccardoalv/omini"
                target="_blank"
                rel="noopener"
                >GitHub</a
              >
            </div>
            <div class="row">
              <div class="row-text">
                <span class="label">{{ t('settings.feedback.title') }}</span>
                <small class="muted">{{ t('settings.feedback.hint') }}</small>
              </div>
              <div class="feedback">
                <a class="btn" href="/api/diagnostics" download data-test="diagnostics">{{
                  t('settings.feedback.diagnostics')
                }}</a>
                <a
                  class="btn"
                  href="https://github.com/riccardoalv/omini/issues/new/choose"
                  target="_blank"
                  rel="noopener"
                  data-test="report"
                  >{{ t('settings.feedback.report') }}</a
                >
              </div>
            </div>
          </div>
        </template>
      </div>
    </div>
  </div>
</template>

<style scoped>
.feedback {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.settings {
  max-width: 1280px;
}
.layout {
  display: grid;
  grid-template-columns: 260px minmax(0, 1fr);
  gap: 28px;
  align-items: start;
}
.menu {
  position: sticky;
  top: 20px;
  display: grid;
  gap: 4px;
}
.menu-item {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  width: 100%;
  padding: 10px 12px;
  border: 1px solid transparent;
  border-radius: var(--radius);
  background: transparent;
  color: var(--text-muted);
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.menu-item > svg {
  flex: none;
  margin-top: 2px;
}
.menu-item span {
  display: grid;
  gap: 2px;
}
.menu-item strong {
  color: var(--text);
  font-size: 14px;
  font-weight: 600;
}
.menu-item small {
  font-size: 12px;
  line-height: 1.35;
}
.menu-item:hover {
  background: var(--surface-hover);
}
.menu-item.current {
  border-color: var(--border);
  background: var(--bg-elevated);
  color: var(--accent);
}
.content-head {
  margin-bottom: 16px;
}
.content-head h2 {
  margin: 0;
  font-size: 18px;
}
.content-head p {
  margin: 4px 0 0;
}
.rows {
  display: grid;
}
.row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  padding: 16px 20px;
}
.domain {
  display: flex;
  gap: 8px;
}
.domain .input {
  width: 14em;
}
.row + .row {
  border-top: 1px solid var(--border);
}
.row-text {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.row-text label,
.row-text .label {
  font-weight: 600;
}
.row .select {
  width: 240px;
  flex: none;
}
.short {
  width: 100px;
  flex: none;
}
@media (max-width: 860px) {
  .layout {
    grid-template-columns: 1fr;
    gap: 16px;
  }
  .menu {
    position: static;
    display: flex;
    overflow-x: auto;
  }
  .menu-item {
    flex: none;
    width: auto;
    align-items: center;
  }
  .menu-item small {
    display: none;
  }
  .row {
    flex-direction: column;
    align-items: stretch;
    gap: 10px;
  }
  .row .select {
    width: 100%;
  }
}
.row.password {
  flex-direction: column;
  align-items: stretch;
  gap: 8px;
}
.row.password .input {
  max-width: 360px;
}
.row.password .actions {
  display: flex;
  gap: 8px;
}
.row .ok {
  color: var(--ok);
}
.row .error {
  margin: 0;
  color: var(--danger);
}
</style>
