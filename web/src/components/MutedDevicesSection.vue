<script setup lang="ts">
import { BellOff } from 'lucide-vue-next'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { api } from '@/lib/api'
import { muteText, mutesState, refreshMutes, unmuteNode } from '@/lib/mutes'
import { displayName } from '@/lib/names'
import type { InventoryEntry } from '@/lib/types'

/** Settings → Alerts → Muted devices: every device muted now, to unmute from one place. */
const { t, locale } = useI18n()

const inventory = ref(new Map<string, InventoryEntry>())
const loaded = ref(false)
const error = ref('')
const busy = ref('')

/** A device named as on the other screens (the user's name, else the identified one). */
function name(id: string): string {
  const e = inventory.value.get(id)
  if (!e) return id
  if (e.alias) return e.alias
  return displayName({ ...e, type: e.device_type || e.type }, t)
}

const rows = computed(() =>
  mutesState.list
    .map((m) => ({ mute: m, name: name(m.node_id) }))
    .sort((a, b) => a.name.localeCompare(b.name)),
)

async function unmute(id: string) {
  busy.value = id
  error.value = ''
  try {
    await unmuteNode(id)
  } catch {
    error.value = t('common.error')
  } finally {
    busy.value = ''
  }
}

onMounted(async () => {
  await refreshMutes()
  try {
    inventory.value = new Map((await api.inventory()).map((e) => [e.id, e]))
  } catch {
    // names fall back to the node id
  }
  loaded.value = true
})
</script>

<template>
  <section v-if="loaded" class="card mutes" data-test="muted-devices">
    <div class="row-text">
      <h3>{{ t('settings.mutes.title') }}</h3>
      <small class="muted">{{ t('settings.mutes.hint') }}</small>
    </div>
    <p v-if="!rows.length" class="muted none" data-test="no-mutes">
      {{ t('settings.mutes.none') }}
    </p>
    <ul v-else class="list">
      <li v-for="r in rows" :key="r.mute.node_id" class="mute" data-test="muted-device">
        <BellOff :size="14" class="icon" />
        <span class="grow">
          <strong>{{ r.name }}</strong>
          <small class="muted">{{ muteText(r.mute, t, locale) }}</small>
        </span>
        <button
          class="btn small"
          type="button"
          :disabled="busy === r.mute.node_id"
          data-test="muted-unmute"
          @click="unmute(r.mute.node_id)"
        >
          {{ t('mute.unmute') }}
        </button>
      </li>
    </ul>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
  </section>
</template>

<style scoped>
.mutes {
  display: grid;
  gap: 12px;
  margin-top: 16px;
  padding: 16px 20px;
}
.row-text {
  display: grid;
  gap: 3px;
}
.row-text h3 {
  margin: 0;
  font-size: 14px;
}
.none {
  margin: 0;
}
.list {
  display: grid;
  margin: 0;
  padding: 0;
  list-style: none;
}
.mute {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 0;
  font-size: 13.5px;
}
.mute + .mute {
  border-top: 1px solid var(--border);
}
.icon {
  flex: none;
  color: var(--text-muted);
}
.grow {
  display: grid;
  flex: 1;
  min-width: 0;
}
.error {
  margin: 0;
  color: var(--danger);
}
</style>
