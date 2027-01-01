import { createRouter, createWebHistory } from 'vue-router'
import LoginView from '../views/LoginView.vue'
import OverviewView from '../views/OverviewView.vue'
import ServerFormView from '../views/ServerFormView.vue'
import ConsoleView from '../views/ConsoleView.vue'
import PlayersView from '../views/PlayersView.vue'
import FilesView from '../views/FilesView.vue'
import { useAuthStore } from '../stores/auth'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: LoginView,
    },
    {
      path: '/',
      name: 'overview',
      component: OverviewView,
      meta: { requiresAuth: true },
    },
    {
      path: '/servers/new',
      name: 'server-create',
      component: ServerFormView,
      meta: { requiresAuth: true },
    },
    {
      path: '/servers/:id/edit',
      name: 'server-edit',
      component: ServerFormView,
      meta: { requiresAuth: true },
    },
    {
      path: '/servers/:id/console',
      name: 'server-console',
      component: ConsoleView,
      meta: { requiresAuth: true },
    },
    {
      path: '/servers/:id/players',
      name: 'server-players',
      component: PlayersView,
      meta: { requiresAuth: true },
    },
    {
      path: '/servers/:id/files',
      name: 'server-files',
      component: FilesView,
      meta: { requiresAuth: true },
    },
  ],
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  await auth.initialize()
  if (to.meta.requiresAuth === true && !auth.authenticated) {
    return { name: 'login' }
  }
  if (to.name === 'login' && auth.authenticated) {
    return { name: 'overview' }
  }
  return true
})

export default router
