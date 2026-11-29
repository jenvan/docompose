import { reactive } from 'vue'
import { api, type Site, type Stack } from './api'

const state = reactive<{
  stacks: Stack[]
  sites: Site[]
  loading: boolean
  loaded: boolean
}>({ stacks: [], sites: [], loading: false, loaded: false })

let inflight: Promise<void> | null = null

export function useWorkspace() {
  return { state, load, refresh, refreshStacks, refreshSites, stackByName, siteById }
}

export async function load(): Promise<void> {
  if (inflight) return inflight
  inflight = (async () => {
    state.loading = true
    try {
      const [stacks, sites] = await Promise.all([
        api.get<{ stacks: Stack[] }>('/stacks'),
        api.get<{ sites: Site[] }>('/sites'),
      ])
      state.stacks = stacks.stacks || []
      state.sites = sites.sites || []
      state.loaded = true
    } finally {
      state.loading = false
      inflight = null
    }
  })()
  return inflight
}

export async function refresh(): Promise<void> {
  const [stacks, sites] = await Promise.all([
    api.get<{ stacks: Stack[] }>('/stacks'),
    api.get<{ sites: Site[] }>('/sites'),
  ])
  state.stacks = stacks.stacks || []
  state.sites = sites.sites || []
}

export async function refreshStacks(): Promise<void> {
  const data = await api.get<{ stacks: Stack[] }>('/stacks')
  state.stacks = data.stacks || []
}

export async function refreshSites(): Promise<void> {
  const data = await api.get<{ sites: Site[] }>('/sites')
  state.sites = data.sites || []
}

export function stackByName(name: string): Stack | undefined {
  return state.stacks.find((s) => s.name === name)
}

export function siteById(id: number): Site | undefined {
  return state.sites.find((s) => s.id === id)
}
