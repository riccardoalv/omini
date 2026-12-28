<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import ToggleSwitch from '@/components/ToggleSwitch.vue'
import { api } from '@/lib/api'

/**
 * Settings → Alerts → Alert types: each type of alert turned on or off. A
 * type turned off is never raised nor notified, and its open alerts resolve
 * on the next round. Each switch saves at once (only the list is sent, so
 * the thresholds above are left as they are).
 */
const { t } = useI18n()

const rules = ref<string[]>([])
const disabled = ref<string[]>([])
const loaded = ref(false)
const query = ref('')
const error = ref('')
const saved = ref(false)
const busy = ref(false)

/** A type's name, in the user's language (its rule id when none). */
function name(rule: string): string {
  const key = `insights.kinds.${rule}`
  const text = t(key)
  return text === key ? rule : text
}

const shown = computed(() => {
  const q = query.value.trim().toLowerCase()
  return rules.value
    .map((r) => ({ rule: r, name: name(r) }))
    .filter((r) => !q || r.name.toLowerCase().includes(q) || r.rule.includes(q))
    .sort((a, b) => a.name.localeCompare(b.name))
})

async function load() {
  try {
    const r = await api.alertThresholds()
    rules.value = r.rules
    disabled.value = r.values.disabled_rules ?? []
    loaded.value = true
  } catch {
    error.value = t('common.error')
  }
}

async function save(list: string[]) {
  const before = disabled.value
  disabled.value = list
  busy.value = true
  saved.value = false
  error.value = ''
  try {
    const r = await api.setAlertThresholds({ disabled_rules: list })
    disabled.value = r.values.disabled_rules ?? []
    saved.value = true
  } catch {
    disabled.value = before
    error.value = t('common.error')
  } finally {
    busy.value = false
  }
}

function setEnabled(rule: string, on: boolean) {
  void save(on ? disabled.value.filter((r) => r !== rule) : [...disabled.value, rule].sort())
}

onMounted(load)
</script>

<template>
  <section v-if="loaded" class="card types" data-test="alert-types">
    <header class="head">
      <div class="row-text">
        <h3>{{ t('settings.alertTypes.title') }}</h3>
        <small class="muted">{{ t('settings.alertTypes.hint') }}</small>
      </div>
      <div class="tools">
        <small v-if="disabled.length" class="muted" data-test="types-off">{{
          t('settings.alertTypes.off', { n: disabled.length }, disabled.length)
        }}</small>
        <small v-if="saved" class="ok" data-test="types-saved">{{
          t('settings.alertTypes.saved')
        }}</small>
        <button
          class="btn small"
          type="button"
          :disabled="busy || !disabled.length"
          data-test="types-enable-all"
          @click="save([])"
        >
          {{ t('settings.alertTypes.enableAll') }}
        </button>
      </div>
    </header>
    <input
      v-model="query"
      class="input search"
      type="search"
      :placeholder="t('settings.alertTypes.search')"
      :aria-label="t('settings.alertTypes.search')"
      data-test="types-search"
    />
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <ul class="list">
      <li
        v-for="r in shown"
        :key="r.rule"
        class="type"
        :class="{ off: disabled.includes(r.rule) }"
        :data-test="`type-${r.rule}`"
      >
        <span class="name">{{ r.name }}</span>
        <ToggleSwitch
          :model-value="!disabled.includes(r.rule)"
          :label="r.name"
          :disabled="busy"
          @update:model-value="(on: boolean) => setEnabled(r.rule, on)"
        />
      </li>
    </ul>
  </section>
  <p v-else-if="error" class="error" role="alert">{{ error }}</p>
</template>

<style scoped>
.types {
  display: grid;
  gap: 12px;
  margin-top: 16px;
  padding: 16px 20px;
}
.head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  flex-wrap: wrap;
}
.head h3 {
  margin: 0;
  font-size: 14px;
}
.row-text {
  display: grid;
  gap: 3px;
  min-width: 0;
  max-width: 60ch;
}
.tools {
  display: flex;
  align-items: center;
  gap: 10px;
}
.search {
  max-width: 320px;
}
.list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  gap: 4px 24px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.type {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 6px 0;
  border-bottom: 1px solid var(--border);
  font-size: 13.5px;
}
.type.off .name {
  color: var(--text-muted);
}
.ok {
  color: var(--ok);
}
.error {
  margin: 0;
  color: var(--danger);
}
@media (max-width: 860px) {
  .search {
    max-width: none;
  }
}
</style>
