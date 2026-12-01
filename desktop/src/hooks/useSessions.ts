import { useState, useCallback, useRef } from 'react'
import { ApiError } from '../api/client'
import {
  listSessions,
  getSession,
  createSession,
  deleteSession,
  updateSession,
  bulkSetSessionProject,
} from '../api/sessions'
import { updateSettings } from '../api/settings'
import type { ChatSession } from '../types'
import { addKnownProject } from '../utils/sessionProjects'

const PAGE_SIZE = 100

/** Keep the focused tab unless it was deleted — page 0 may omit older chats. */
export function resolveActiveAfterRefresh(
  cur: string | null,
  pageIds: string[],
): 'keep' | 'first' | 'fetch' {
  if (cur && pageIds.includes(cur)) return 'keep'
  if (!cur) return 'first'
  return 'fetch'
}

/** Merge a freshly fetched page with rows kept from earlier pages, skipping tombstoned ids.
 *  A stale in-flight list that still contains a just-deleted session must not put it back. */
export function mergeSessionPages<T extends { id: string }>(
  page: T[],
  prev: T[],
  deleted: Set<string>,
): T[] {
  const fresh = page.filter((s) => !deleted.has(s.id))
  const ids = new Set(fresh.map((s) => s.id))
  const extras = prev.filter((s) => !ids.has(s.id) && !deleted.has(s.id))
  return [...fresh, ...extras]
}

export function useSessions(initialId: string | null = null) {
  const [sessions, setSessions] = useState<ChatSession[]>([])
  const [activeId, setActiveId] = useState<string | null>(initialId)
  const activeRef = useRef(activeId)
  activeRef.current = activeId
  const [loading, setLoading] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [hasMore, setHasMore] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const hasLoaded = useRef(false)
  const offsetRef = useRef(0)
  /** Avoid a full GET /settings on every New Session once we know project_path. */
  const projectPathCache = useRef<string | undefined | null>(null)
  const deletedIds = useRef<Set<string>>(new Set())
  const sessionsRef = useRef(sessions)
  sessionsRef.current = sessions

  /** Replace one row with the runtime's copy from a sync event. False when this
   * page does not have the row (the caller then reloads the list). */
  const patchSession = useCallback((row: ChatSession): boolean => {
    if (deletedIds.current.has(row.id)) return true
    if (!sessionsRef.current.some((s) => s.id === row.id)) return false
    setSessions((prev) => prev.map((s) => (s.id === row.id ? { ...s, ...row } : s)))
    return true
  }, [])

  const refresh = useCallback(async () => {
    setLoading(true)
    try {
      const page = await listSessions(PAGE_SIZE, 0)
      setLoadError(null)
      if (offsetRef.current < page.sessions.length) {
        offsetRef.current = page.sessions.length
      }
      setSessions((prev) => mergeSessionPages(page.sessions, prev, deletedIds.current))
      setHasMore(page.has_more)
      const pageIds = page.sessions.map((s) => s.id).filter((id) => !deletedIds.current.has(id))
      const focused = activeRef.current
      setActiveId((cur) => cur ?? pageIds[0] ?? null)
      if (focused && resolveActiveAfterRefresh(focused, pageIds) === 'fetch') {
        try {
          const one = await getSession(focused)
          setSessions((prev) => mergeSessionPages([one], prev, deletedIds.current))
        } catch (e: unknown) {
          const gone =
            (e instanceof ApiError && e.status === 404) ||
            (e instanceof Error && /404|not found|deleted/i.test(e.message))
          if (gone) {
            setSessions((prev) => prev.filter((row) => row.id !== focused))
            setActiveId((cur) => cur === focused ? pageIds[0] ?? null : cur)
          }
        }
      }
    } catch (error) {
      const signedOut = error instanceof ApiError && [401, 403].includes(error.status)
      setLoadError(signedOut
        ? 'Reopen Web UI from the Remedy desktop app to sign in and see your sessions.'
        : 'Could not load your sessions. Try again.')
    } finally {
      setLoading(false)
      hasLoaded.current = true
    }
  }, [])

  const loadMore = useCallback(async () => {
    if (loadingMore || !hasMore) return
    setLoadingMore(true)
    try {
      const page = await listSessions(PAGE_SIZE, offsetRef.current)
      offsetRef.current += page.sessions.length
      setSessions((prev) => {
        const seen = new Set(prev.map((s) => s.id))
        const extra = page.sessions.filter((s) => !seen.has(s.id) && !deletedIds.current.has(s.id))
        return [...prev, ...extra]
      })
      setHasMore(page.has_more && page.sessions.length > 0)
    } catch {
      /* */
    } finally {
      setLoadingMore(false)
    }
  }, [hasMore, loadingMore])

  return {
    sessions,
    patchSession,
    activeId,
    setActiveId,
    loading,
    loadError,
    hasMore,
    loadingMore,
    refresh,
    loadMore,
    create: useCallback(
      async (
        title?: string,
        llm?: { provider?: string; model?: string },
        opts?: { focus?: boolean; origin?: string },
      ) => {
        try {
          // New Session = root (no project). Explicit "" so API does not inherit
          // global settings.project_path. Use createInProject to attach a folder.
          const s = await createSession({
            title,
            project_path: '',
            model: llm?.model,
            llm_provider: llm?.provider,
            origin_channel: opts?.origin,
          })
          setSessions((prev) => [s, ...prev])
          // Attach/drop on empty shell must not steal focus if the user picked
          // another chat while create() was in flight.
          if (opts?.focus !== false) setActiveId(s.id)
          return s
        } catch (e: unknown) {
          console.warn(
            '[remedy] createSession failed',
            e instanceof Error ? e.message : e,
          )
          return null
        }
      },
      [],
    ),
    createInProject: useCallback(
      async (
        projectPath: string | null,
        title?: string,
        opts?: {
          setAsDefault?: boolean
          llm?: { provider?: string; model?: string }
        },
      ) => {
        try {
          const project_path =
            projectPath && projectPath.trim() && projectPath.trim() !== '.'
              ? projectPath.trim()
              : ''
          if (project_path) {
            projectPathCache.current = project_path
            addKnownProject(project_path)
            if (opts?.setAsDefault) {
              try {
                await updateSettings({ project_path })
              } catch {
                /* settings optional */
              }
            }
          }
          const s = await createSession({
            title,
            project_path,
            model: opts?.llm?.model,
            llm_provider: opts?.llm?.provider,
          })
          setSessions((prev) => [s, ...prev])
          setActiveId(s.id)
          return s
        } catch {
          return null
        }
      },
      [],
    ),
    setProject: useCallback(async (id: string, projectPath: string | null) => {
      try {
        const project_path =
          projectPath && projectPath.trim() && projectPath.trim() !== '.'
            ? projectPath.trim()
            : ''
        if (project_path) {
          addKnownProject(project_path)
        }
        const s = await updateSession(id, { project_path })
        setSessions((prev) =>
          prev.map((row) =>
            row.id === id
              ? {
                  ...row,
                  project_path: s.project_path ?? (project_path || null),
                }
              : row,
          ),
        )
        return s
      } catch {
        return null
      }
    }, []),
    bulkSetProject: useCallback(async (ids: string[], projectPath: string | null) => {
      if (!ids.length) return null
      try {
        if (projectPath && projectPath.trim() && projectPath.trim() !== '.') {
          addKnownProject(projectPath.trim())
        }
        const res = await bulkSetSessionProject(ids, projectPath)
        const path = res.project_path ?? null
        const updated = new Set(res.updated || [])
        setSessions((prev) =>
          prev.map((row) =>
            updated.has(row.id) ? { ...row, project_path: path } : row,
          ),
        )
        return res
      } catch {
        return null
      }
    }, []),
    clearProjectCache: useCallback(() => {
      projectPathCache.current = null
    }, []),
    forget: useCallback((id: string) => {
      if (!id) return
      deletedIds.current.add(id)
      setSessions((prev) => prev.filter((s) => s.id !== id))
      setActiveId((cur) => (cur === id ? null : cur))
    }, [setActiveId]),
    remove: useCallback(async (id: string) => {
      // Stop in-flight client/server turn before deleting the session row.
      deletedIds.current.add(id)
      setSessions((prev) => prev.filter((s) => s.id !== id))
      setActiveId((cur) => (cur === id ? null : cur))
      try {
        const { stopStreamJob } = await import('../sessions/streamJobs')
        await stopStreamJob(id)
      } catch {
        /* */
      }
      try {
        await deleteSession(id)
      } catch (e) {
        deletedIds.current.delete(id)
        throw e
      }
    }, [setActiveId]),
    rename: useCallback(async (id: string, title: string) => {
      await updateSession(id, { title })
      setSessions((prev) =>
        prev.map((s) => (s.id === id ? { ...s, title } : s)),
      )
    }, []),
  }
}
