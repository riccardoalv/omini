<script setup lang="ts">
import { onMounted } from 'vue'

import AppShell from './components/AppShell.vue'
import AuthView from './components/AuthView.vue'
import DemoBadge from './components/DemoBadge.vue'
import { isDemo } from './lib/demo'
import { loadSession, session } from './lib/session'

onMounted(loadSession)
</script>

<template>
  <div v-if="!session.ready" class="boot" />
  <AuthView v-else-if="!session.authenticated" />
  <AppShell v-else>
    <RouterView />
  </AppShell>
  <DemoBadge v-if="isDemo" />
</template>

<style scoped>
.boot {
  height: 100%;
  background: var(--bg);
}
</style>
