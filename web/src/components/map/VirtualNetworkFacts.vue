<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import PanelSection from '@/components/map/PanelSection.vue'
import type { VirtualNetwork } from '@/lib/types'

/**
 * A virtual network inside a host (a container network): its driver, whether
 * it is internal (no way out), its subnets and where it spans. Always open:
 * it is what the network's panel is about.
 */
const props = defineProps<{ network: VirtualNetwork }>()
const { t, te } = useI18n()

const internal = computed(() =>
  props.network.internal === undefined
    ? ''
    : t(
        props.network.internal
          ? 'panel.virtualNetworkInternalYes'
          : 'panel.virtualNetworkInternalNo',
      ),
)
const scope = computed(() => {
  const s = props.network.scope
  if (!s) return ''
  const key = `panel.virtualNetworkScopes.${s}`
  return te(key) ? t(key) : s
})
</script>

<template>
  <PanelSection
    id="virtual-network"
    :title="t('panel.virtualNetwork')"
    fixed
    data-test="virtual-network"
  >
    <dl class="facts">
      <template v-if="network.driver">
        <dt>{{ t('panel.virtualNetworkDriver') }}</dt>
        <dd class="mono" data-test="virtual-network-driver">{{ network.driver }}</dd>
      </template>
      <template v-if="internal">
        <dt>{{ t('panel.virtualNetworkInternal') }}</dt>
        <dd data-test="virtual-network-internal">{{ internal }}</dd>
      </template>
      <template v-if="network.subnets?.length">
        <dt>{{ t('panel.virtualNetworkSubnets') }}</dt>
        <dd class="mono" data-test="virtual-network-subnets">{{ network.subnets.join(', ') }}</dd>
      </template>
      <template v-if="scope">
        <dt>{{ t('panel.virtualNetworkScope') }}</dt>
        <dd data-test="virtual-network-scope">{{ scope }}</dd>
      </template>
    </dl>
  </PanelSection>
</template>

<style scoped>
.facts {
  display: grid;
  grid-template-columns: minmax(90px, auto) 1fr;
  gap: 7px 14px;
  margin: 0;
  font-size: 13px;
}
dt {
  color: var(--text-muted);
}
dd {
  margin: 0;
  overflow-wrap: anywhere;
}
</style>
