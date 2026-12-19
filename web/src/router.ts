import { createRouter, createWebHistory } from 'vue-router'
import { ensureAuth, useAuth } from './lib/auth'

const routes = [
  { path: '/login', component: () => import('./views/Login.vue'), meta: { public: true } },
  { path: '/', redirect: '/overview' },
  { path: '/overview', component: () => import('./views/Dashboard.vue'), meta: { layout: 'shell' } },
  { path: '/stacks', component: () => import('./views/Stacks.vue'), meta: { layout: 'shell' } },
  { path: '/stacks/:name', component: () => import('./views/StackDetail.vue'), meta: { layout: 'shell' } },
  { path: '/sites', component: () => import('./views/Sites.vue'), meta: { layout: 'shell' } },
  { path: '/sites/:id', component: () => import('./views/SiteDetail.vue'), meta: { layout: 'shell' } },
  { path: '/system/tokens', component: () => import('./views/SystemTokens.vue'), meta: { layout: 'shell' } },
  { path: '/system/alerts', component: () => import('./views/SystemAlerts.vue'), meta: { layout: 'shell' } },
  { path: '/system/certificates', component: () => import('./views/SystemCertificates.vue'), meta: { layout: 'shell' } },
  { path: '/system/backup', component: () => import('./views/SystemBackup.vue'), meta: { layout: 'shell' } },
  { path: '/system/automation', component: () => import('./views/SystemAutomation.vue'), meta: { layout: 'shell' } },
  { path: '/system/audit', component: () => import('./views/SystemAudit.vue'), meta: { layout: 'shell' } },
  { path: '/system/settings', component: () => import('./views/SystemSettings.vue'), meta: { layout: 'shell' } },
  { path: '/system/about', component: () => import('./views/SystemAbout.vue'), meta: { layout: 'shell' } },
  { path: '/:pathMatch(.*)*', component: () => import('./views/NotFound.vue'), meta: { layout: 'shell' } },
]

const router = createRouter({ history: createWebHistory(), routes })

router.beforeEach(async (to) => {
  if (to.meta.public) return true
  await ensureAuth()
  const { state } = useAuth()
  if (!state.user) return { path: '/login', query: { next: to.fullPath } }
  return true
})

router.beforeEach(async (to) => {
  if (to.path !== '/login') return true
  await ensureAuth()
  const { state } = useAuth()
  return state.user ? '/overview' : true
})

export default router
