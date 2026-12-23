import { useVueFlow } from '@vue-flow/core'
import { ref, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import type { GraphView } from '@/lib/graph'
import type { MenuTab } from '@/components/map/DevicesDrawer.vue'
import type { TopoNode } from '@/lib/types'

/**
 * Opening a node from elsewhere: ?node=<id> (from the Alerts screen) and the
 * device list, a drawer on the map ("N devices"; /devices opens it too).
 */
export function useMapFocus(options: {
  nodeById: Ref<Map<string, TopoNode>>
  view: Ref<GraphView>
  selectedId: Ref<string | undefined>
  /** Unfolds a node's children (see useFolding). */
  expand: (parentId: string) => void
}) {
  const { nodeById, selectedId } = options
  const route = useRoute()
  const router = useRouter()
  const { fitView } = useVueFlow('omini-map')

  /**
   * ?node=<id> (from the Insights screen) opens that node's panel and centers
   * it, expanding the group it is folded into.
   */
  let focused: string | undefined
  function focusRequested() {
    const id = typeof route.query.node === 'string' ? route.query.node : undefined
    if (!id || id === focused || !nodeById.value.has(id)) return
    focusNode(id)
  }

  // The map's menu, a drawer: /devices opens it on the devices, ?menu=<tab> on a tab.
  const tabs = ['devices', 'people', 'vlans', 'services'] as const
  const asked = tabs.find((t) => t === route.query.menu)
  const menuTab = ref<MenuTab>(asked ?? 'devices')
  const devicesOpen = ref(route.query.devices === '1' || !!asked)
  if (devicesOpen.value)
    void router.replace({ query: { ...route.query, devices: undefined, menu: undefined } })
  function showDevice(id: string) {
    devicesOpen.value = false
    focused = undefined
    focusNode(id)
  }

  /** Opens a node's panel and centers the map on it (its group expanded). */
  function focusNode(id: string) {
    if (!nodeById.value.has(id)) return
    focused = id
    const node = nodeById.value.get(id)!
    const inTable = () =>
      options.view.value.groups.find((g) => g.table && g.clients.some((c) => c.id === id))
    if (node.parent_id && !options.view.value.nodes.some((n) => n.id === id) && !inTable())
      options.expand(node.parent_id)
    selectedId.value = id
    void router.replace({ query: { ...route.query, node: undefined } })
    setTimeout(() => {
      // A client in a table: the map centers on its table.
      const shown = inTable()?.id ?? id
      void fitView({ nodes: [shown], maxZoom: 1.1, duration: 400, padding: 0.4 })
    }, 600)
  }

  return { devicesOpen, menuTab, showDevice, focusRequested }
}
