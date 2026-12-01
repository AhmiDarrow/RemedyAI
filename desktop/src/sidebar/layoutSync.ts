/**
 * The sidebar layout (project order, chat order per project, project folders)
 * lives in the runtime at /api/projects, one copy for the desktop, this page
 * and the phone. localStorage is only this page's cache of it.
 */

import { apiFetch } from '../api/client'

type Layout = {
  projects?: { path: string; collapsed: boolean }[]
  project_order?: string[]
  session_order?: Record<string, string[]>
  stored?: boolean
}

export const LAYOUT_EVENT = 'remedy-layout'

const PROJECT_KEY = 'remedy.projectOrder.v1'
const SESSION_KEY = 'remedy.sessionOrder.v1'

let applying = false
let pushTimer: ReturnType<typeof setTimeout> | null = null

function readLocal(key: string): unknown {
  try {
    const raw = localStorage.getItem(key)
    return raw ? JSON.parse(raw) : undefined
  } catch {
    return undefined
  }
}

/** Called after this page changes the order: send it to the runtime. */
export function schedulePush(): void {
  if (applying) return // a layout that came from the runtime is not sent back
  if (pushTimer) clearTimeout(pushTimer)
  pushTimer = setTimeout(() => {
    pushTimer = null
    void pushLayout()
  }, 300)
}

async function pushLayout(): Promise<void> {
  try {
    // Keep the project folders the runtime has; this page only orders them.
    const current = await apiFetch<Layout>('/projects')
    const projectOrder = readLocal(PROJECT_KEY)
    const sessionOrder = readLocal(SESSION_KEY)
    await apiFetch('/projects', {
      method: 'PUT',
      body: JSON.stringify({
        projects: current.projects ?? [],
        project_order: Array.isArray(projectOrder) ? projectOrder : [],
        session_order: sessionOrder && typeof sessionOrder === 'object' ? sessionOrder : {},
      }),
    })
  } catch {
    /* the next change or reload tries again; the local cache still holds it */
  }
}

/** Read the runtime's layout into the cache, then tell the sidebar. */
export async function pullLayout(): Promise<void> {
  let layout: Layout
  try {
    layout = await apiFetch<Layout>('/projects')
  } catch {
    return
  }
  if (layout.stored === false) {
    // Nothing shared yet: hand over what this page kept so it is not lost.
    void pushLayout()
    return
  }
  applying = true
  try {
    localStorage.setItem(PROJECT_KEY, JSON.stringify(layout.project_order ?? []))
    localStorage.setItem(SESSION_KEY, JSON.stringify(layout.session_order ?? {}))
  } catch {
    /* quota: the sidebar keeps what it shows */
  } finally {
    applying = false
  }
  window.dispatchEvent(new Event(LAYOUT_EVENT))
}
