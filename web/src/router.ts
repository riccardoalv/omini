import { createRouter, createWebHashHistory, createWebHistory } from 'vue-router'

import { isDemo } from './lib/demo'

export const router = createRouter({
  // The demo is static files (GitHub Pages): no server to send every path to the UI.
  history: isDemo ? createWebHashHistory() : createWebHistory(),
  routes: [
    { path: '/', name: 'map', component: () => import('./views/MapView.vue') },
    { path: '/devices', redirect: { path: '/', query: { devices: '1' } } }, // the list is a drawer on the map
    {
      path: '/integrations',
      name: 'integrations',
      component: () => import('./views/IntegrationsView.vue'),
    },
    { path: '/internet', name: 'internet', component: () => import('./views/InternetView.vue') },
    { path: '/flows', redirect: '/internet' }, // old address
    // VLANs and DNS/DHCP are tabs of the map's menu.
    { path: '/dns-dhcp', redirect: { path: '/', query: { menu: 'services' } } },
    { path: '/vlans', redirect: { path: '/', query: { menu: 'vlans' } } },
    { path: '/store', redirect: { path: '/integrations', query: { store: '1' } } }, // the store is a modal there
    { path: '/alerts', name: 'alerts', component: () => import('./views/AlertsView.vue') },
    { path: '/insights', redirect: (to) => ({ path: '/alerts', query: to.query }) }, // old address
    { path: '/settings', name: 'settings', component: () => import('./views/SettingsView.vue') },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})
