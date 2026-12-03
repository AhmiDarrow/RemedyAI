import { useNarrowRails } from './hooks/useNarrowRails'
import { useDialogFocus } from './hooks/useDialogFocus'
import { useState, useCallback, useEffect, useMemo, useRef, lazy, Suspense } from 'react'
import { Sidebar } from './components/Sidebar'
import { ApprovalBanner } from './components/ApprovalBanner'
import { LifeTaskBanner } from './components/LifeTaskBanner'
import { ChatWorkspace } from './components/ChatWorkspace'
import { Composer, type ComposerHandle } from './components/Composer'
import { StatusBar, type ThinkingLevel, type ApprovalMode } from './components/StatusBar'
import { WorkspaceSide, PopoutOverlay } from './components/slides/WorkspaceSide'
import { FilesSlide } from './components/slides/FilesSlide'
import { TerminalSlide } from './components/slides/TerminalSlide'
import { BrowserSlide } from './components/slides/BrowserSlide'
import { ScratchSlide } from './components/slides/ScratchSlide'
import { AutomationsSlide } from './components/slides/AutomationsSlide'
import {
  saveWorkspaceLayout,
} from './workspace/layoutPrefs'
import { SLIDE_META, type SlideId } from './workspace/types'
import {
  requestBrowserUrl,
  requestFilesPath,
  requestScratchReload,
  requestTerminalCwd,
} from './workspace/railNav'
import { PlanBanner } from './components/PlanBanner'
import { ConfirmDialog } from './components/ConfirmDialog'
import { cancelPlan, type TaskPlan } from './api/plans'
import { LibrarySuggestChip } from './components/LibrarySuggestChip'
import { TokenCostTicker } from './components/TokenCostTicker'
import {
  estimateTokensText,
  liveRunEstimate,
  type UsageSnapshot,
} from './utils/tokenCost'
import { QuitServerWarning } from './components/QuitServerWarning'
import { SplashScreen } from './components/SplashScreen'
import { TitleBar, type AppMenuAction } from './components/TitleBar'
import { UserNamePrompt } from './components/UserNamePrompt'
import { HouseRulesUpdateOffer } from './components/setup/HouseRulesUpdateOffer'
import { SetupFlow } from './components/SetupFlow'
import { getSetupSession, updateSetupSession, type SetupUpdateOffer } from './api/setup'
import { CommandPalette, type CommandItem } from './components/CommandPalette'
import { ChatSessionHeader } from './components/ChatSessionHeader'
import { AboutDialog } from './components/AboutDialog'

// Heavy / rarely-open surfaces — code-split so first paint stays lean
const SettingsPanel = lazy(() =>
  import('./components/SettingsPanel').then((m) => ({ default: m.SettingsPanel })),
)
const HelpPanel = lazy(() =>
  import('./components/HelpPanel').then((m) => ({ default: m.HelpPanel })),
)
const UpdateScreen = lazy(() =>
  import('./components/UpdateScreen').then((m) => ({ default: m.UpdateScreen })),
)
const UsageDashboard = lazy(() =>
  import('./components/UsageDashboard').then((m) => ({ default: m.UsageDashboard })),
)
const DiagnosticsPanel = lazy(() =>
  import('./components/DiagnosticsPanel').then((m) => ({ default: m.DiagnosticsPanel })),
)
const TimeTravelTimeline = lazy(() =>
  import('./components/TimeTravelTimeline').then((m) => ({ default: m.TimeTravelTimeline })),
)
const MemoryPanel = lazy(() =>
  import('./components/Panels').then((m) => ({ default: m.MemoryPanel })),
)
const SkillsPanel = lazy(() =>
  import('./components/Panels').then((m) => ({ default: m.SkillsPanel })),
)
import { useSessions } from './hooks/useSessions'
import { useMessages } from './hooks/useMessages'
import { useTheme } from './hooks/useTheme'
import { loadUiMode, saveUiMode, type UiMode } from './utils/uiMode'
import { loadSurface, saveSurface, type AppSurface } from './utils/surface'
import { GroveApp } from './grove/GroveApp'
import { APPROVALS_CHANGED_EVENT } from './api/partner'
import './grove/grove.css'
import { takeAppCommand } from './api/appControl'
import { browserStackSet } from './utils/browserStack'
import { useKeyboardShortcuts } from './hooks/useKeyboardShortcuts'
import { useNotifications } from './hooks/useNotifications'
import { useUpdateChecker } from './hooks/useUpdateChecker'
import { useQuitFlow } from './hooks/useQuitFlow'
import { useComputerHost } from './hooks/useComputerHost'
import { useSessionLlm, type ModelInfo } from './hooks/useSessionLlm'
import { useAppOverlays } from './hooks/useAppOverlays'
import { useAppBootstrap } from './hooks/useAppBootstrap'
import { useWorkspaceChrome } from './hooks/useWorkspaceChrome'
import { useChatSendFlow } from './hooks/useChatSendFlow'
import { useSessionStreamJobs } from './sessions/useSessionStreamJobs'
import { ConcurrentTurnDialog } from './components/ConcurrentTurnDialog'
import { getStreamJob, subscribeStreamJobs } from './sessions/streamJobs'
import { setFocusedSessionId } from './sessions/focusedSession'
import { exportSession, importSession } from './api/messages'
import { getServerUrl } from './api/client'
import { getSettings, updateSettings } from './api/settings'
import { patchVoiceSettings } from './api/voice'
import { useVoice, announceVoiceSettingsChanged } from './voice/useVoice'
import type { GenderRole } from './voice/pickVoice'
import { saveLastSettingsSection } from './utils/settingsSearch'
import { isConnectCompact } from './utils/connectMode'
import { subscribeXaiOAuth } from './api/xaiOAuth'

import { tauriInvoke, tauriListen } from './api/tauri'
import { normalizeToolProcess, type ToolProcessMode } from './utils/toolLabels'
import { HOTKEYS } from './hotkeys'
import type { ShortcutDef } from './hooks/useKeyboardShortcuts'
import { setAgentIdentity } from './i18n/pronouns'

export type { ModelInfo }

type ServerState = 'connecting' | 'ready' | 'error'

function isTauri(): boolean {
  if (typeof window === 'undefined') return false
  const w = window as any
  return !!(w.__TAURI__ || w.__TAURI_INTERNALS__ || w.isTauri)
}

/** Window shell: OS decorations for min/max/close + in-app menu strip. */
function AppShell({
  children,
  version,
  updateAvailable,
  onMenuAction,
  helpOpen,
  helpArticleId,
  onCloseHelp,
}: {
  children: React.ReactNode
  version?: string
  updateAvailable?: boolean
  onMenuAction?: (action: AppMenuAction) => void
  helpOpen?: boolean
  helpArticleId?: string | null
  onCloseHelp?: () => void
}) {
  const compact = isConnectCompact()
  return (
    <div
      className={`flex flex-col h-full min-h-0${compact ? ' connect-compact' : ''}`}
      style={{ background: 'var(--bg-primary)' }}
    >
      <TitleBar
        version={version}
        updateAvailable={updateAvailable}
        onMenuAction={onMenuAction}
      />
      <div className="flex-1 min-h-0 flex flex-col">{children}</div>
      {onCloseHelp && (
        <Suspense fallback={null}>
          <HelpPanel
            open={Boolean(helpOpen)}
            onClose={onCloseHelp}
            initialArticleId={helpArticleId}
            version={version}
          />
        </Suspense>
      )}
    </div>
  )
}

const LAST_STUDIO_SESSION = 'remedy.studio.activeSession'

export default function App() {
  const [openWithSessions] = useState(() =>
    !isTauri() && new URLSearchParams(window.location.search).get('view') === 'sessions',
  )
  const [initialSession] = useState(() => {
    if (isTauri() || isConnectCompact()) return null
    const linked = new URLSearchParams(window.location.search).get('session')
    if (openWithSessions && linked) return linked
    try { return sessionStorage.getItem(LAST_STUDIO_SESSION) }
    catch { return null }
  })
  const [serverState, setServerState] = useState<ServerState>(isTauri() ? 'connecting' : 'ready')
  const {
    sessions,
    activeId,
    setActiveId,
    create,
    createInProject,
    setProject: setSessionProject,
    bulkSetProject,
    loading: sessionsLoading,
    loadError: sessionsLoadError,
    hasMore: sessionsHasMore,
    loadingMore: sessionsLoadingMore,
    loadMore: loadMoreSessions,
    remove,
    rename,
    forget: forgetSession,
    refresh: refreshSessions,
    patchSession,
  } = useSessions(initialSession)
  const patchSessionRef = useRef(patchSession)
  patchSessionRef.current = patchSession
  // WebUI is also the browser's entry point into the shared session store.
  // Keep the separate Studio-only list in the legacy native shell.
  const studioSessions = useMemo(
    () => isTauri() ? sessions.filter((s) => s.origin_channel !== 'grove') : sessions,
    [sessions],
  )
  const {
    messages,
    loading: messagesLoading,
    loadError: messagesLoadError,
    hasOlder: messagesHasOlder,
    loadingOlder: messagesLoadingOlder,
    loadOlder: loadOlderMessages,
    streaming,
    remoteBusy,
    streamStalled,
    stallSeconds,
    stallBannerDismissed,
    dismissStallBanner,
    partialText,
    textBreaks,
    partialThinking,
    liveMessageId,
    activeTools,
    processSteps,
    taskProgress,
    buildTodos,
    runUsage,
    queue,
    librarySuggest,
    clearLibrarySuggest,
    send,
    stop,
    stopAndRetry,
    cancelQueued,
    clearQueue,
    updateQueued,
    promoteQueued,
    runCommand,
    clearLocalHistory,
    addCommandMessage,
    beginEdit,
    load: reloadMessages,
    react: reactToMessage,
  } = useMessages(activeId)
  useEffect(() => {
    setFocusedSessionId(activeId)
  }, [activeId])
  /** Image viewer → composer attachment rail (markup becomes prompt attachment). */
  const composerRef = useRef<ComposerHandle>(null)
  const handleAttachMarkup = useCallback(async (file: File) => {
    await composerRef.current?.addFiles([file])
    composerRef.current?.focus()
  }, [])

  const {
    themeId,
    theme,
    set: setTheme,
    density,
    setDensity,
    customAccent,
    setCustomAccent,
    fontScale,
    setFontScale,
    bumpFontScale,
    reduceMotion,
    setReduceMotion,
    highContrast,
    setHighContrast,
  } = useTheme()
  const { busyIds, runningCount } = useSessionStreamJobs()
  const {
    modelSwitching,
    model,
    setModel,
    llmProvider,
    setLlmProvider,
    models,
    modelsError,
    connectedProviders,
    setConnectedProviders,
    sessionLlmMap,
    setSessionBind,
    barProvider,
    barModel,
    switchToast,
    refreshModels,
    refreshConnected,
    onProviderModelChange,
    onModelChange,
  } = useSessionLlm({
    activeId,
    sessions,
    streaming,
    runningCount,
    apiReady: serverState === 'ready',
  })

  const [thinkingLevel, setThinkingLevel] = useState<ThinkingLevel>('high')
  const [approvalMode, setApprovalMode] = useState<ApprovalMode>('ask')
  const [privacyMode, setPrivacyMode] = useState(false)
  const [toolProcessMode, setToolProcessMode] = useState<ToolProcessMode>('off')
  const [uiMode, setUiMode] = useState<UiMode>(() => loadUiMode())
  // Grove (partner home, default) vs Studio (this full workbench)
  const [surface, setSurface] = useState<AppSurface>(() => openWithSessions ? 'studio' : loadSurface())
  useEffect(() => {
    if (isTauri() || isConnectCompact() || surface !== 'studio' || !activeId) return
    try {
      sessionStorage.setItem(LAST_STUDIO_SESSION, activeId)
      const url = new URL(window.location.href)
      if (url.searchParams.has('session')) {
        url.searchParams.delete('session')
        window.history.replaceState(window.history.state, '', url)
      }
    } catch { /* Storage is optional. */ }
  }, [activeId, surface])
  const [groveSettingsOpen, setGroveSettingsOpen] = useState(false)
  const studioActiveRef = useRef<string | null>(initialSession)
  const switchSurface = useCallback((s: AppSurface) => {
    setSurface((prev) => {
      if (prev === 'studio' && s === 'grove' && activeId) {
        studioActiveRef.current = activeId
      }
      return s
    })
    saveSurface(s)
    if (s === 'studio') {
      const restore = studioActiveRef.current
      if (restore) setActiveId(restore)
    }
  }, [activeId, setActiveId])
  // Goal room Remedy asked to open herself (app_control open_goal); GroveApp
  // consumes it once its board carries the goal, then acks to clear it.
  const [pendingGroveGoal, setPendingGroveGoal] = useState<string | null>(null)
  // Grove place Remedy asked to show (home / alongside / storyline). GroveApp
  // applies it on mount and acks so we don't re-apply every render.
  const [pendingGrovePlace, setPendingGrovePlace] = useState<
    'home' | 'alongside' | 'storyline' | null
  >(null)
  /** Chat / Plan / Build is per-session so switching chats does not stick the pin. */
  type WorkMode = 'chat' | 'plan' | 'build'
  const [workModeBySession, setWorkModeBySession] = useState<Record<string, WorkMode>>({})
  const workMode: WorkMode = (activeId && workModeBySession[activeId]) || 'build'
  const planMode = workMode === 'plan'
  const chatMode = workMode === 'chat'
  const setWorkMode = useCallback(
    (mode: WorkMode, sid?: string) => {
      const id = sid || activeId
      if (!id) return
      setWorkModeBySession((prev) => {
        if (prev[id] === mode) return prev
        return { ...prev, [id]: mode }
      })
    },
    [activeId],
  )
  const setPlanMode = useCallback(
    (value: boolean | ((prev: boolean) => boolean)) => {
      if (!activeId) return
      setWorkModeBySession((prev) => {
        const cur = (prev[activeId] || 'build') === 'plan'
        const next = typeof value === 'function' ? value(cur) : value
        const mode: WorkMode = next ? 'plan' : 'build'
        if ((prev[activeId] || 'build') === mode) return prev
        return { ...prev, [activeId]: mode }
      })
    },
    [activeId],
  )
  /** Latest actionable plan for the active session (reported by PlanBanner). */
  const currentPlanRef = useRef<TaskPlan | null>(null)
  const onPlanChange = useCallback((p: TaskPlan | null) => {
    currentPlanRef.current = p
  }, [])
  /** Leaving Plan mode with a draft on file asks Keep draft / Discard. */
  const [planLeaveConfirm, setPlanLeaveConfirm] = useState<TaskPlan | null>(null)
  const togglePlanMode = useCallback(() => {
    if (!activeId) return
    const cur = workMode
    const draft = currentPlanRef.current
    if (cur === 'plan' && draft?.id && String(draft.status || 'draft').toLowerCase() === 'draft') {
      setPlanLeaveConfirm(draft)
      return
    }
    const order: WorkMode[] = ['chat', 'plan', 'build']
    const next = order[(order.indexOf(cur) + 1) % 3]!
    setWorkMode(next)
  }, [activeId, workMode, setWorkMode])
  const [panel, setPanel] = useState<'memory' | 'skills' | 'settings' | null>(null)
  const {
    wsLayout,
    setWsLayout,
    popout,
    setPopout,
    patchWs,
    openBrowserInRail,
    openSlideInRail,
    swapSides,
  } = useWorkspaceChrome({ setPanel, openWithSessions })
  const narrowRails = useNarrowRails(wsLayout, openWithSessions ? 'left' : null)
  const openNarrowRail = narrowRails.open
  const connectCompact = isConnectCompact()
  const showSharedSessions = useCallback(() => {
    switchSurface('studio')
    openSlideInRail('sessions')
    openNarrowRail('left')
    void refreshSessions()
  }, [switchSurface, openSlideInRail, openNarrowRail, refreshSessions])
  useComputerHost(!connectCompact, openBrowserInRail, activeId)

  /**
   * Settings always open in the **right** workspace rail.
   * Never steals the left (sessions) rail; never uses the floating panel
   * (that used to collapse the chat shell).
   */
  const openSettingsInRail = useCallback(() => {
    openNarrowRail('right')
    setPanel(null)
    setWsLayout((prev) => {
      const next = {
        ...prev,
        // If settings was parked on the left, put sessions back on the left.
        left: prev.left === 'settings' ? ('sessions' as const) : prev.left,
        leftRail:
          prev.left === 'settings'
            ? ('open' as const)
            : prev.leftRail === 'thin'
              ? ('icons' as const)
              : prev.leftRail,
        right: 'settings' as const,
        rightRail: 'open' as const,
        rightOpen: true,
        leftOpen:
          prev.left === 'settings'
            ? true
            : prev.leftRail === 'open' || prev.leftOpen,
      }
      saveWorkspaceLayout(next)
      return next
    })
  }, [openNarrowRail])
  const surfaceRef = useRef(surface)
  surfaceRef.current = surface
  /** Open Settings on the current surface — Grove overlay, Studio rail. Never switch surfaces. */
  const openSettings = useCallback((section?: string) => {
    if (section) {
      saveLastSettingsSection(section)
      window.dispatchEvent(
        new CustomEvent('remedy:settings-section', { detail: { section } }),
      )
    }
    if (surfaceRef.current === 'grove') {
      setGroveSettingsOpen(true)
      return
    }
    setGroveSettingsOpen(false)
    openSettingsInRail()
  }, [openSettingsInRail])
  const closeGroveSettings = useCallback(() => setGroveSettingsOpen(false), [])
  const groveSettingsRef = useDialogFocus<HTMLDivElement>(surface === 'grove' && groveSettingsOpen, closeGroveSettings)
  /** Track recently opened sessions (for archive filter only — no chip strip UI). */
  const [openTabs, setOpenTabs] = useState<Set<string>>(new Set())
  const openTabIds = useMemo(() => [...openTabs], [openTabs])
  const [serverError, setServerError] = useState('')
  const [agentDefs, setAgentDefs] = useState<{ name: string; description: string }[]>([])
  const { notify } = useNotifications()
  // Owner reaction on a reply. When Remedy is idle she answers it, within the chat's mode.
  const handleReact = useCallback(
    (messageId: string, emoji: string) => {
      void reactToMessage(messageId, emoji, workMode).then((ok) => {
        if (!ok) notify('Could not save reaction', { body: 'Please try again.', silent: true })
      })
    },
    [reactToMessage, notify, workMode],
  )
  // Toast when a background (detached) turn finishes.
  useEffect(() => {
    return subscribeStreamJobs((ev) => {
      if (ev.type !== 'update') return
      const j = ev.job
      if (j.status === 'running' || !j.detached) return
      if (j.sessionId === activeId) return
      const title =
        sessions.find((s) => s.id === j.sessionId)?.title || 'Background session'
      if (j.status === 'done') {
        notify('Turn finished', { body: title, silent: true })
        void refreshSessions()
      } else if (j.status === 'error') {
        notify('Background turn failed', {
          body: j.error ? `${title}: ${j.error}` : title,
        })
      }
    })
  }, [activeId, sessions, notify, refreshSessions])
  const {
    updateInfo,
    desktopInfo,
    checking: checkingUpdates,
    check: checkUpdates,
    lastStatus: updateLastStatus,
    updateAvailable,
  } = useUpdateChecker({ ready: serverState === 'ready' })
  // Always run in Tauri — do not wait for serverState or the poller never starts
  // and navigate looks "offline" forever. Loopback host APIs need no SPA token.
  const [showSetupWizard, setShowSetupWizard] = useState(false)
  const [houseRulesOffer, setHouseRulesOffer] = useState<SetupUpdateOffer | null>(null)
  const [showHouseRulesRevisit, setShowHouseRulesRevisit] = useState(false)
  const [showUpdateScreen, setShowUpdateScreen] = useState(false)
  const [userName, setUserName] = useState('')
  const [voiceGender, setVoiceGender] = useState<GenderRole>('female')
  const [studioMicErr, setStudioMicErr] = useState('')
  /** Partner display name (settings.name) for assistant avatar initials */
  const [partnerName, setPartnerName] = useState('Remedy')
  const [askUserName, setAskUserName] = useState(false)
  const [appVersion, setAppVersion] = useState('')
  const {
    aboutOpen,
    setAboutOpen,
    helpOpen,
    setHelpOpen,
    helpArticleId,
    usageOpen,
    setUsageOpen,
    diagnosticsOpen,
    setDiagnosticsOpen,
    paletteOpen,
    setPaletteOpen,
    timeTravelOpen,
    setTimeTravelOpen,
    quitWarnOpen,
    setQuitWarnOpen,
    openHelp,
  } = useAppOverlays()
  const sessionUsage: UsageSnapshot = useMemo(() => {
    let prompt = 0
    let completion = 0
    for (const m of messages) {
      if (m.reverted) continue
      if (m.role === 'user') {
        prompt += estimateTokensText(m.content || '')
      } else if (m.role === 'assistant') {
        if (typeof m.tokens === 'number' && m.tokens > 0) {
          completion += m.tokens
        } else {
          completion += estimateTokensText(
            `${m.content || ''}${m.thinking || ''}`,
          )
        }
      }
    }
    return {
      prompt_tokens: prompt,
      completion_tokens: completion,
      total_tokens: prompt + completion,
      estimated_cost_usd: 0,
      source: 'estimate',
      model,
      provider: llmProvider,
    }
  }, [messages, model, llmProvider])

  /** Live run ticker: provider usage when present, else partial-token estimate. */
  const displayRunUsage = useMemo(
    () =>
      liveRunEstimate(
        partialText,
        partialThinking,
        model,
        llmProvider,
        runUsage,
      ),
    [partialText, partialThinking, model, llmProvider, runUsage],
  )

  const { confirmQuitApp, requestQuitWithWarning } = useQuitFlow({ setQuitWarnOpen })


  /** Run update check with visible UI (settings About section), not a silent focus. */
  const runUpdateCheckVisible = useCallback(async () => {
    openSettings()
    const result = await checkUpdates()
    if (result.updateAvailable && result.desktopInfo?.download_url) {
      setShowUpdateScreen(true)
    }
    return result
  }, [checkUpdates, openSettings])

  const handleMenuAction = useCallback(
    (action: AppMenuAction) => {
      switch (action) {
        case 'settings':
          openSettings()
          break
        case 'memory':
          setPanel('memory')
          break
        case 'skills':
          setPanel('skills')
          break
        case 'help':
          openHelp()
          break
        case 'diagnostics':
          setDiagnosticsOpen(true)
          break
        case 'switch_web_ui':
          void (async () => {
            if (!isTauri()) {
              // Browser already — open API web UI in a new tab
              window.open(getServerUrl() + '/', '_blank', 'noopener,noreferrer')
              return
            }
            try {
              const { tauriInvoke } = await import('./api/tauri')
              await tauriInvoke<string>('switch_to_web_ui')
            } catch (e: unknown) {
              const msg = e instanceof Error ? e.message : String(e)
              console.warn('switch_to_web_ui failed:', msg)
              // Fallback: hide-to-tray + open URL ourselves
              try {
                const { tauriInvoke } = await import('./api/tauri')
                await tauriInvoke('request_close_main_window')
              } catch {
                /* ignore */
              }
              try {
                const { openExternalUrl } = await import('./api/auth')
                await openExternalUrl(getServerUrl() + '/')
              } catch {
                window.open(getServerUrl() + '/', '_blank', 'noopener,noreferrer')
              }
            }
          })()
          break
        case 'new_session':
          void (async () => {
            const s = await create()
            if (s?.id) setOpenTabs((prev) => new Set([...prev, s.id]))
          })()
          break
        case 'check_updates':
          void runUpdateCheckVisible()
          break
        case 'install_update':
          if (desktopInfo?.update_available && desktopInfo.download_url) {
            setShowUpdateScreen(true)
          } else {
            void runUpdateCheckVisible()
          }
          break
        case 'about':
          setAboutOpen(true)
          break
        case 'quit':
          void requestQuitWithWarning()
          break
        default:
          break
      }
    },
    [runUpdateCheckVisible, desktopInfo, create, openHelp, requestQuitWithWarning, openSettings],
  )

  // Tray Quit / window close when not hide-to-tray → show server-stop warning
  useEffect(() => {
    if (!isTauri()) return
    let off: (() => void) | undefined
    let cancelled = false
    // Hydrate "don't show again" from disk → localStorage (survives WebView clears less often)
    void (async () => {
      try {
        const prefs = await tauriInvoke<{ skip_quit_server_warning?: boolean }>(
          'get_desktop_prefs',
        )
        if (prefs?.skip_quit_server_warning) {
          localStorage.setItem('remedy.skipQuitServerWarning', '1')
        }
      } catch {
        /* */
      }
    })()
    void tauriListen('app-quit-requested', () => {
      // Rust only emits when skip is false on disk; still respect localStorage race.
      try {
        if (localStorage.getItem('remedy.skipQuitServerWarning') === '1') {
          void tauriInvoke('quit_app').catch(() => setQuitWarnOpen(true))
          return
        }
      } catch {
        /* */
      }
      setQuitWarnOpen(true)
    }).then((fn) => {
      if (cancelled) {
        fn()
        return
      }
      off = fn
    })
    return () => {
      cancelled = true
      off?.()
    }
  }, [])

  useEffect(() => {
    if (!isTauri()) return
    let off: Array<() => void> = []
    let cancelled = false
    void (async () => {
      const a = await tauriListen('server-ready', () => {
        setServerState('ready')
      })
      const b = await tauriListen('server-error', (payload) => {
        setServerState('error')
        setServerError(typeof payload === 'string' ? payload : 'Server failed to start')
      })
      if (cancelled) {
        a()
        b()
        return
      }
      off.push(a, b)
    })()
    return () => {
      cancelled = true
      for (const u of off) u()
    }
  }, [])

  // Tray menu → themed in-app panels (must open Settings, not just focus chat)
  useEffect(() => {
    if (!isTauri()) return
    let off: Array<() => void> = []
    let cancelled = false
    void (async () => {
      const listeners = await Promise.all([
        tauriListen('tray-open-settings', () => openSettings()),
        tauriListen('tray-check-updates', () => {
          void runUpdateCheckVisible()
        }),
        tauriListen('tray-about', () => setAboutOpen(true)),
      ])
      if (cancelled) {
        for (const u of listeners) u()
        return
      }
      off = listeners
    })()
    return () => {
      cancelled = true
      for (const u of off) u()
    }
  }, [runUpdateCheckVisible, openSettings])

  // OAuth poll lives outside Settings so a rail switch cannot drop the result.
  useEffect(() => {
    return subscribeXaiOAuth((e) => {
      if (e.phase !== 'connected') return
      setWsLayout((prev) => {
        if (prev.right === 'settings' || prev.left === 'settings') return prev
        const next = {
          ...prev,
          right: 'settings' as const,
          rightRail: 'open' as const,
          rightOpen: true,
        }
        saveWorkspaceLayout(next)
        return next
      })
      void getSettings()
        .then((s) => {
          if (s.llm_provider && s.llm_model && !activeId) {
            setLlmProvider(String(s.llm_provider))
            setModel(String(s.llm_model))
          }
          setUserName((s.user_name || '').trim())
          void refreshConnected()
          return refreshModels({
            provider: s.llm_provider ? String(s.llm_provider) : undefined,
          })
        })
        .catch(() => refreshModels())
    })
  }, [activeId, refreshConnected, refreshModels, setLlmProvider, setModel, setUserName, setWsLayout])


  useAppBootstrap({
    serverState,
    refreshSessions,
    refreshModels,
    setModel,
    setLlmProvider,
    setConnectedProviders,
    setThinkingLevel,
    setApprovalMode,
    setPrivacyMode,
    setToolProcessMode,
    setUserName,
    setPartnerName,
    setAppVersion,
    setAskUserName,
    setShowSetupWizard,
    setServerError,
    setAgentDefs,
  })

  // Realtime session sync (messenger + multi-surface). Stable subscription —
  // do not re-open SSE when activeId changes (that froze / fought the UI).
  const activeIdRef = useRef(activeId)
  activeIdRef.current = activeId
  const refreshSessionsRef = useRef(refreshSessions)
  refreshSessionsRef.current = refreshSessions
  const forgetSessionRef = useRef(forgetSession)
  forgetSessionRef.current = forgetSession
  const reloadMessagesRef = useRef(reloadMessages)
  reloadMessagesRef.current = reloadMessages
  // Avoid force-reloading the active thread while a local stream is mid-flight —
  // that fought partialText and felt like "sync stuck" / catch-up thrash.
  const streamingRefForSync = useRef(streaming)
  streamingRefForSync.current = streaming

  useEffect(() => {
    if (serverState !== 'ready') return
    let unsub: (() => void) | undefined
    let cancelled = false
    let debounce: ReturnType<typeof setTimeout> | null = null
    // A batch needs the whole list only when some event could not be patched in place.
    let listNeeded = false
    // Which chats the batch touched: a later event for another chat must not
    // drop the open chat's reload.
    const touched = new Set<string>()
    const scheduleRefresh = (sessionId?: string, needList = true) => {
      listNeeded = listNeeded || needList
      if (sessionId) touched.add(sessionId)
      if (debounce) clearTimeout(debounce)
      debounce = setTimeout(() => {
        if (listNeeded) void refreshSessionsRef.current()
        listNeeded = false
        const active = activeIdRef.current
        const reloadActive = Boolean(active && touched.has(active))
        touched.clear()
        // load() takes { force }, not session id — force-refresh active thread only
        // when we are not streaming that thread (messenger inbound mid-desktop turn).
        if (reloadActive && !streamingRefForSync.current) {
          void reloadMessagesRef.current({ force: true })
        }
      }, 400)
    }
    void import('./api/sessionEvents').then(({ subscribeSessionEvents }) => {
      if (cancelled) return
      unsub = subscribeSessionEvents({
        onEvent: (ev) => {
          if (ev.type === 'projects_updated') {
            void import('./sidebar/layoutSync').then(({ pullLayout }) => pullLayout())
            return
          }
          if (ev.type === 'approvals_changed') {
            // Grove's banner refreshes now instead of on its next board poll.
            window.dispatchEvent(new Event(APPROVALS_CHANGED_EVENT))
            return
          }
          if (ev.type === 'settings_updated') {
            void getSettings()
              .then((s) => {
                if (s.llm_provider && s.llm_model && !activeIdRef.current) {
                  setLlmProvider(String(s.llm_provider))
                  setModel(String(s.llm_model))
                }
                setUserName((s.user_name || '').trim())
                setToolProcessMode(normalizeToolProcess(s.tool_process))
                setPrivacyMode(Boolean(s.privacy_mode))
                const am = String(s.approval_mode || 'ask').toLowerCase()
                setApprovalMode(am === 'auto' || am === 'full' ? am : 'ask')
                const tl = String(s.thinking_level || '').toLowerCase()
                if (tl === 'off' || tl === 'low' || tl === 'medium' || tl === 'high') {
                  setThinkingLevel(tl)
                }
                void refreshConnected()
                return refreshModels({
                  provider: s.llm_provider ? String(s.llm_provider) : undefined,
                })
              })
              .catch(() => {})
            return
          }
          if (ev.type === 'session_deleted') {
            if (ev.session_id) forgetSessionRef.current(ev.session_id)
            // Refresh the list, but do not reload messages for the deleted thread.
            scheduleRefresh()
            return
          }
          if (
            ev.type === 'session_created'
            || ev.type === 'session_updated'
            || ev.type === 'message_added'
            || ev.type === 'turn_started'
            || ev.type === 'turn_finished'
            || ev.type === 'message_reaction'
          ) {
            // The event carries the row as it is now: patch it, list only when new.
            const row = ev.session
            const patched = ev.type !== 'session_created' && row != null && patchSessionRef.current(row)
            scheduleRefresh(ev.session_id, !patched)
          }
        },
      })
    })
    return () => {
      cancelled = true
      if (debounce) clearTimeout(debounce)
      unsub?.()
    }
  }, [serverState])

  const handleSelect = useCallback(
    (id: string) => {
      if (!id) return
      // Always set active — useMessages force-loads history on session change.
      setActiveId(id)
      setOpenTabs((prev) => {
        if (prev.has(id)) return prev
        return new Set([...prev, id])
      })
      // Keep sessions panel open so selection is obvious
      setWsLayout((prev) => {
        if (prev.left === 'sessions' && prev.leftRail !== 'open') {
          const next = { ...prev, leftRail: 'open' as const, leftOpen: true }
          saveWorkspaceLayout(next)
          return next
        }
        return prev
      })
    },
    [setActiveId],
  )

  const handleNewSession = useCallback(async () => {
    // Stamp with *current bar* bind (active session), not a floating global.
    const prov = barProvider
    const mid = barModel
    const s = await create(undefined, { provider: prov, model: mid })
    if (s) {
      setOpenTabs((prev) => new Set([...prev, s.id]))
      setSessionBind(
        s.id,
        String(s.llm_provider || prov),
        String(s.model || mid),
      )
    }
  }, [create, barProvider, barModel, setSessionBind])

  // App control: Remedy drives her own interface. Poll the server bus for
  // UI actions she enqueued (switch surface, open settings/panel/goal, …)
  // and dispatch them — her "within herself" actions happen without clicks.
  useEffect(() => {
    if (serverState !== 'ready') return
    let alive = true
    const tick = async () => {
      const cmd = await takeAppCommand()
      if (!alive || !cmd) return
      try {
        switch (cmd.action) {
          case 'switch_surface': {
            const t = cmd.params?.target
            if (t === 'studio') {
              switchSurface('studio')
              setPendingGrovePlace(null)
            } else if (
              t === 'grove' ||
              t === 'home' ||
              t === 'alongside' ||
              t === 'storyline'
            ) {
              switchSurface('grove')
              setPendingGrovePlace(
                t === 'alongside' || t === 'storyline' ? t : 'home',
              )
            }
            break
          }
          case 'open_settings':
            openSettings(cmd.params?.section)
            break
          case 'open_panel': {
            const p = cmd.params?.panel
            if (p === 'settings') {
              openSettings(cmd.params?.section)
            } else if (p === 'memory' || p === 'skills') {
              switchSurface('studio')
              setPanel(p)
            } else if (p === 'help') {
              openHelp(cmd.params?.article)
            } else if (p === 'diagnostics') {
              setDiagnosticsOpen(true)
            } else if (p === 'usage') {
              setUsageOpen(true)
            } else if (p === 'time_travel') {
              setTimeTravelOpen(true)
            } else if (p === 'about') {
              openSettings('about')
            } else if (
              p === 'browser' ||
              p === 'terminal' ||
              p === 'files' ||
              p === 'scratch' ||
              p === 'sessions'
            ) {
              switchSurface('studio')
              if (p === 'files') {
                const folder = (cmd.params?.path || '').trim()
                if (folder) requestFilesPath(folder)
              }
              if (p === 'terminal') {
                const folder = (cmd.params?.path || '').trim()
                if (folder) requestTerminalCwd(folder)
              }
              if (p === 'browser') {
                const u = (cmd.params?.url || '').trim()
                if (u) requestBrowserUrl(u)
              }
              if (p === 'sessions') {
                const sid = (cmd.params?.session_id || '').trim()
                if (sid) handleSelect(sid)
              }
              if (p === 'scratch') requestScratchReload()
              openSlideInRail(p)
            }
            break
          }
          case 'close_ui':
            setPanel(null)
            setGroveSettingsOpen(false)
            setHelpOpen(false)
            setDiagnosticsOpen(false)
            setUsageOpen(false)
            setTimeTravelOpen(false)
            setAboutOpen(false)
            setPaletteOpen(false)
            break
          case 'open_goal': {
            const gid = cmd.params?.goal_id
            if (gid) {
              switchSurface('grove')
              setPendingGroveGoal(gid)
            }
            break
          }
          case 'new_session':
            void handleNewSession()
            break
          case 'open_session': {
            const sid = (cmd.params?.session_id || '').trim()
            if (sid) {
              switchSurface('studio')
              openSlideInRail('sessions')
              handleSelect(sid)
            }
            break
          }
          case 'focus_composer':
            composerRef.current?.focus()
            window.dispatchEvent(new CustomEvent('remedy:focus-composer'))
            break
          default:
            break
        }
      } catch {
        /* dispatch is best-effort */
      }
    }
    const iv = window.setInterval(() => void tick(), 250)
    return () => {
      alive = false
      window.clearInterval(iv)
    }
  }, [
    serverState,
    switchSurface,
    openSettings,
    setPanel,
    handleNewSession,
    handleSelect,
    openHelp,
    openSlideInRail,
  ])

  const handleCloseTab = useCallback(
    (id: string) => {
      setOpenTabs((prev) => {
        const next = new Set(prev)
        next.delete(id)
        if (activeId === id) {
          if (next.size > 0) {
            // Prefer neighbor in recency order (sessions list is newest-first-ish)
            const ordered = sessions
              .map((s) => s.id)
              .filter((sid) => next.has(sid))
            const fromOpen = [...next]
            const pick = ordered[0] || fromOpen[fromOpen.length - 1]!
            setActiveId(pick)
          } else {
            // Fall back to any remaining session, not a blank middle
            const fallback = sessions.find((s) => s.id !== id)?.id ?? null
            setActiveId(fallback)
            if (fallback) next.add(fallback)
          }
        }
        return next
      })
    },
    [activeId, setActiveId, sessions],
  )

  const handleExport = useCallback(
    async (sessionId: string) => {
      notify('Preparing export…', { silent: true })
      // Yield so the UI can paint before heavy work (large sessions).
      await new Promise<void>((r) => window.requestAnimationFrame(() => r()))
      try {
        const { text, markdown, filename } = await exportSession(sessionId, 'txt')
        const body = text || markdown || ''
        if (!body.trim()) {
          notify('Export failed', { body: 'Session export was empty' })
          return
        }
        const safeName = (
          filename.endsWith('.txt') || filename.endsWith('.md')
            ? filename
            : `${filename || 'remedy-export'}.txt`
        )
          .replace(/[<>:"/\\|?*]/g, '_')
          // Strip C0 controls without a control-class regex (oxlint no-control-regex).
          .replace(/./g, (ch) => (ch.charCodeAt(0) < 32 ? '_' : ch))

        await new Promise<void>((r) => window.requestAnimationFrame(() => r()))

        // Tauri: native rfd Save dialog (no PowerShell cold-start).
        if (isTauri()) {
          try {
            const saved = await tauriInvoke<string | null>('save_text_file', {
              defaultName: safeName,
              contents: body,
            })
            if (saved) {
              notify('Exported session', { body: saved, silent: true })
              return
            }
            notify('Export cancelled', { silent: true })
            return
          } catch (nativeErr) {
            console.warn('Native save failed, trying browser download:', nativeErr)
          }
        }

        const blob = new Blob([body], { type: 'text/plain;charset=utf-8' })
        const url = URL.createObjectURL(blob)
        const a = document.createElement('a')
        a.href = url
        a.download = safeName
        a.rel = 'noopener'
        a.style.display = 'none'
        document.body.appendChild(a)
        a.click()
        window.setTimeout(() => {
          a.remove()
          URL.revokeObjectURL(url)
        }, 1500)
        notify('Exported session', { body: safeName, silent: true })
      } catch (e: unknown) {
        const msg = e instanceof Error ? e.message : String(e)
        console.warn('Export failed:', msg)
        notify('Export failed', { body: msg })
      }
    },
    [notify],
  )

  const handleImport = useCallback(async () => {
    try {
      // Desktop: native open dialog + Rust read (no WebView FileReader / path-jail lag).
      if (isTauri()) {
        try {
          const picked = await tauriInvoke<{
            path: string
            text: string
            name?: string
          } | null>('open_text_file')
          if (!picked) return
          notify('Importing session…', { silent: true })
          await new Promise<void>((r) => window.requestAnimationFrame(() => r()))
          const stem = (picked.name || picked.path)
            .replace(/^.*[\\/]/, '')
            .replace(/\.(txt|md)$/i, '')
            .trim()
          const title =
            stem && !stem.toLowerCase().startsWith('remedy-export') ? stem : undefined
          // Prefer text body (always works); path is optional fallback for API.
          const created = await importSession({
            text: picked.text,
            title,
          })
          await refreshSessions()
          if (created?.id) {
            setActiveId(created.id)
            setOpenTabs((prev) => new Set([...prev, created.id]))
            notify('Session imported', {
              body: created.title || `${created.imported_messages ?? ''} messages`,
              silent: true,
            })
          }
          return
        } catch (nativeErr) {
          console.warn('Native open failed, falling back to file input:', nativeErr)
        }
      }

      const input = document.createElement('input')
      input.type = 'file'
      input.accept = '.txt,.md,text/plain,text/markdown'
      input.style.display = 'none'
      const file = await new Promise<File | null>((resolve) => {
        input.onchange = () => resolve(input.files?.[0] ?? null)
        input.oncancel = () => resolve(null)
        document.body.appendChild(input)
        input.click()
        window.setTimeout(() => {
          if (input.parentNode) input.parentNode.removeChild(input)
        }, 60_000)
      })
      if (!file) return
      notify('Importing session…', { silent: true })
      await new Promise<void>((r) => window.requestAnimationFrame(() => r()))
      const text = await file.text()
      if (!text.trim()) {
        notify('Import failed', { body: 'File is empty' })
        return
      }
      // Guard absurd imports that freeze the process
      if (text.length > 8_000_000) {
        notify('Import failed', {
          body: 'File too large (8 MB max). Export without embedded images or split the session.',
        })
        return
      }
      const stem = file.name.replace(/\.(txt|md)$/i, '').trim()
      const title =
        stem && !stem.toLowerCase().startsWith('remedy-export') ? stem : undefined
      await new Promise<void>((r) => window.requestAnimationFrame(() => r()))
      const created = await importSession({ text, title })
      await refreshSessions()
      if (created?.id) {
        setActiveId(created.id)
        setOpenTabs((prev) => new Set([...prev, created.id]))
        notify('Session imported', {
          body: created.title || `${created.imported_messages ?? ''} messages`,
          silent: true,
        })
      }
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : String(e)
      console.warn('Import failed:', msg)
      notify('Import failed', { body: msg })
    }
  }, [refreshSessions, setActiveId, notify])

  const {
    editDraft,
    setEditDraft,
    concurrentConfirm,
    setConcurrentConfirm,
    skipConcurrentConfirmRef,
    handleCommand,
    handleSend,
    handleEditUserMessage,
    handleRegenerate,
    stickNonce,
  } = useChatSendFlow({
    activeId,
    setActiveId,
    sessions,
    create,
    rename,
    refreshSessions,
    send,
    runCommand,
    addCommandMessage,
    handleExport,
    handleImport,
    handleNewSession,
    stop,
    clearQueue,
    clearLocalHistory,
    reloadMessages,
    beginEdit,
    messages,
    streaming,
    model,
    planMode,
    chatMode,
    setPlanMode,
    notify,
    runningCount,
    sessionLlmMap,
    llmProvider,
    barProvider,
    barModel,
    setSessionBind,
    setOpenTabs,
  })

  // Studio/WebUI voice: Grove has its own instance and unmounts off-surface.
  // Feeds the status bar on both surfaces (the 🔊 state must be live on
  // Grove too); Studio's auto-speak effect below is what stays Studio-only.
  const studioVoice = useVoice({
    gender: voiceGender,
    enabled: serverState === 'ready',
  })
  const studioSpeakReplies = studioVoice.status?.settings?.speak_replies ?? false
  const [groveSpeaking, setGroveSpeaking] = useState(false)
  // Plan card live refresh: bump when a plan_* tool finishes in the stream
  // or the turn ends (plan_save / plan_step_status land in the store).
  const planToolDone = useMemo(
    () =>
      processSteps.filter(
        (st) => /^plan_/i.test(st.name || '') && st.status !== 'running',
      ).length,
    [processSteps],
  )
  const [planRefreshSignal, setPlanRefreshSignal] = useState(0)
  const planToolDonePrevRef = useRef(planToolDone)
  const planStreamPrevRef = useRef(streaming)
  useEffect(() => {
    const toolBump = planToolDone !== planToolDonePrevRef.current
    const turnEnded = planStreamPrevRef.current && !streaming
    planToolDonePrevRef.current = planToolDone
    planStreamPrevRef.current = streaming
    if (toolBump || turnEnded) setPlanRefreshSignal((n) => n + 1)
  }, [planToolDone, streaming])

  const studioSpeakPrevRef = useRef(false)
  useEffect(() => {
    if (serverState !== 'ready') return
    getSettings()
      .then((s) => {
        const g = String(s.agent_gender || 'female').toLowerCase()
        setAgentIdentity({ gender: g, name: s.name })
        setVoiceGender(g === 'male' ? 'male' : g === 'neutral' ? 'neutral' : 'female')
      })
      .catch(() => {})
  }, [serverState])
  useEffect(() => {
    if (surface !== 'studio') {
      studioSpeakPrevRef.current = streaming
      return
    }
    if (studioSpeakPrevRef.current && !streaming && studioSpeakReplies) {
      for (let i = messages.length - 1; i >= 0; i--) {
        const m = messages[i]
        if (m.role === 'assistant' && (m.content || '').trim() && !m.reverted) {
          void studioVoice.speak(m.content)
          break
        }
      }
    }
    studioSpeakPrevRef.current = streaming
  }, [surface, streaming, studioSpeakReplies, messages, studioVoice])
  const toggleStudioSpeak = useCallback(() => {
    const next = !studioSpeakReplies
    if (!next) studioVoice.stopSpeaking()
    patchVoiceSettings({ speak_replies: next })
      .then(() => announceVoiceSettingsChanged())
      .catch(() => {})
  }, [studioSpeakReplies, studioVoice])
  const handleStudioMic = useCallback(async () => {
    if (studioVoice.transcribing) return
    if (studioVoice.recording) {
      const text = await studioVoice.stopRecording()
      if (text.trim()) {
        await handleSend(text)
      }
    } else {
      studioVoice.stopSpeaking()
      setStudioMicErr('')
      const ok = await studioVoice.startRecording()
      if (!ok) {
        setStudioMicErr(
          'Microphone is blocked in this browser. Allow it for this site, or type instead.',
        )
      }
    }
  }, [studioVoice, handleSend])
  useEffect(() => {
    if (surface === 'studio' && groveSettingsOpen) {
      setGroveSettingsOpen(false)
      openSettingsInRail()
    }
  }, [surface, groveSettingsOpen, openSettingsInRail])

  const paletteCommands: CommandItem[] = useMemo(() => {
    const items: CommandItem[] = [
      { id: 'new', label: 'New Session', description: 'Start a new chat session', category: 'session', action: handleNewSession },
      {
        id: 'time-travel',
        label: 'Time Travel',
        description: 'Timeline: restore chat & files to an earlier step',
        category: 'session',
        action: () => setTimeTravelOpen(true),
      },
      {
        id: 'export',
        label: 'Export Session',
        description: 'Download active session as .txt',
        category: 'session',
        action: () => {
          if (activeId) void handleExport(activeId)
        },
      },
      {
        id: 'import',
        label: 'Import Session',
        description: 'Import a session from .txt / .md',
        category: 'session',
        action: () => void handleImport(),
      },
      { id: 'palette', label: 'Command palette', description: 'Open this palette', category: 'general', action: () => setPaletteOpen(true) },
      { id: 'plan', label: 'Cycle Chat / Plan / Build', description: 'Pin conversation, planning, or building', category: 'general', action: () => togglePlanMode() },
      { id: 'memory', label: 'Memory', description: 'Toggle memory panel', category: 'panel', action: () => setPanel((p) => (p === 'memory' ? null : 'memory')) },
      { id: 'skills', label: 'Skills', description: 'Toggle skills panel', category: 'panel', action: () => setPanel((p) => (p === 'skills' ? null : 'skills')) },
      { id: 'settings', label: 'Settings', description: 'Open Settings', category: 'panel', action: () => openSettings() },
      {
        id: 'help',
        label: 'Help',
        description: 'Searchable offline wiki (F1 / Ctrl+/)',
        category: 'general',
        action: () => openHelp(),
      },
      {
        id: 'diagnostics',
        label: 'Diagnostics',
        description: 'Server, local host, hardware, hive',
        category: 'panel',
        action: () => setDiagnosticsOpen(true),
      },
      {
        id: 'help-troubleshoot',
        label: 'Troubleshooting',
        description: 'Open Help → Troubleshooting',
        category: 'general',
        action: () => openHelp('09-troubleshooting'),
      },
      {
        id: 'help-commands',
        label: 'Slash commands reference',
        description: 'Open Help → Commands',
        category: 'general',
        action: () => openHelp('11-reference-commands'),
      },
      ...sessions.map((s) => ({
        id: `session-${s.id}`,
        label: s.title || 'Untitled',
        description: `${s.message_count} messages`,
        category: 'session',
        action: () => handleSelect(s.id),
      })),
      ...agentDefs.map((a) => ({
        id: `agent-${a.name}`,
        label: `@${a.name}`,
        description: a.description || '',
        category: 'agent',
        action: () => {},
      })),
      ...models.map((m) => ({
        id: `model-${m.id}`,
        label: m.name,
        description: m.provider,
        category: 'model',
        action: () => setModel(m.id),
      })),
    ]
    return items
  }, [
    sessions,
    agentDefs,
    models,
    handleNewSession,
    handleSelect,
    handleExport,
    handleImport,
    activeId,
    openHelp,
    openSettings,
    togglePlanMode,
  ])

  // Wire global shortcuts from hotkeys.ts (single source of truth for labels + keys).
  const globalShortcuts: ShortcutDef[] = useMemo(() => {
    const togglePlan = () => togglePlanMode()
    // Studio-only shortcuts are no-ops in Grove — they mutate the hidden
    // Studio layout / plan mode with no visible effect and would confuse a
    // partner-surface user (reviewer: Grove polish #1).
    const studioOnly = (fn: () => void) => () => {
      if (surface !== 'grove') fn()
    }
    const byAction: Record<string, () => void> = {
      'New chat session': studioOnly(() => {
        void handleNewSession()
      }),
      'Open command palette': studioOnly(() => setPaletteOpen((o) => !o)),
      'Toggle plan mode': studioOnly(togglePlan),
      'Open settings': () => openSettings(),
      "Open Help wiki (owner's manual)": () => openHelp(),
      'Larger text': () => bumpFontScale(1),
      'Smaller text': () => bumpFontScale(-1),
      'Reset text size': () => setFontScale('md'),
      'Close panels and command palette': () => {
        // HelpPanel also handles Esc while open; this covers palette / side panels.
        if (helpOpen) {
          setHelpOpen(false)
          return
        }
        if (groveSettingsOpen) {
          setGroveSettingsOpen(false)
          return
        }
        setPaletteOpen(false)
        setPanel(null)
      },
    }
    const out: ShortcutDef[] = []
    for (const h of HOTKEYS) {
      if (!h.match || h.scope !== 'global') continue
      const handler = byAction[h.action]
      if (!handler) continue
      // Plan toggle + help must work while the composer (textarea) is focused.
      const allowInInput =
        h.match.key === 'F1'
        || h.match.key === 'Escape'
        || h.match.key === 'Tab'
        || (h.match.key === 'b' && h.match.ctrl)
        || (h.match.key === '/' && h.match.ctrl)
        || (h.match.ctrl && (h.match.key === '=' || h.match.key === '+' || h.match.key === '-' || h.match.key === '0'))
      out.push({
        key: h.match.key,
        ctrl: h.match.ctrl ?? false,
        shift: h.match.shift ?? false,
        alt: h.match.alt ?? false,
        allowInInput,
        handler,
      })
    }
    return out
  }, [handleNewSession, openHelp, helpOpen, groveSettingsOpen, openSettings, togglePlanMode, bumpFontScale, setFontScale, surface])

  useKeyboardShortcuts(globalShortcuts)

  // Native Browser embed HWND paints above React — hide while full-window overlays open.
  useEffect(() => {
    browserStackSet('help', helpOpen)
    browserStackSet('palette', paletteOpen)
    browserStackSet('about', aboutOpen)
    browserStackSet('quit-warn', quitWarnOpen)
    browserStackSet('time-travel', timeTravelOpen)
    browserStackSet('usage', usageOpen)
    browserStackSet('diagnostics', diagnosticsOpen)
    browserStackSet('concurrent-turn', Boolean(concurrentConfirm))
    browserStackSet('ask-user-name', askUserName)
    browserStackSet('grove-settings', groveSettingsOpen)
    return () => {
      browserStackSet('help', false)
      browserStackSet('palette', false)
      browserStackSet('about', false)
      browserStackSet('quit-warn', false)
      browserStackSet('time-travel', false)
      browserStackSet('usage', false)
      browserStackSet('diagnostics', false)
      browserStackSet('concurrent-turn', false)
      browserStackSet('ask-user-name', false)
      browserStackSet('grove-settings', false)
    }
  }, [
    helpOpen,
    paletteOpen,
    aboutOpen,
    quitWarnOpen,
    timeTravelOpen,
    usageOpen,
    diagnosticsOpen,
    concurrentConfirm,
    askUserName,
    groveSettingsOpen,
  ])

  const shellProps = {
    version: appVersion || updateInfo?.current_version || desktopInfo?.current_version,
    updateAvailable,
    onMenuAction: handleMenuAction,
    helpOpen,
    helpArticleId,
    onCloseHelp: () => setHelpOpen(false),
  }

  useEffect(() => {
    if (serverState !== 'ready' || showSetupWizard) return
    let cancelled = false
    void getSetupSession()
      .then((session) => {
        if (cancelled) return
        if (session.update_offer?.available) {
          setHouseRulesOffer(session.update_offer)
        }
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [serverState, showSetupWizard])

  const dismissHouseRulesOffer = useCallback((go: boolean) => {
    setHouseRulesOffer(null)
    void updateSetupSession({ action: go ? 'update_offer_go' : 'update_offer_later' })
      .then((session) => {
        // Finished installs just acknowledge the notice. Only reopen setup
        // when the sidecar actually starts onboarding (setup still incomplete).
        if (go && session.onboarding_pending) {
          setShowHouseRulesRevisit(true)
        }
      })
      .catch(() => {})
  }, [])

  if (serverState === 'connecting') {

    return (
      <AppShell {...shellProps}>
        <SplashScreen
          onReady={() => {
            // Mark document ready so light theme CSS (if any) can apply after splash.
            try {
              document.documentElement.classList.add('app-ready')
            } catch {
              // ignore
            }
            setServerState('ready')
          }}
          onError={(msg) => {
            setServerState('error')
            setServerError(msg)
          }}
        />
      </AppShell>
    )
  }

  // First-run setup takes priority over hard error when possible
  if (showSetupWizard) {
    return (
      <AppShell {...shellProps}>
        <Suspense
          fallback={
            <div className="flex items-center justify-center h-full text-sm" style={{ color: 'var(--text-muted)' }}>
              Loading setup…
            </div>
          }
        >
          <SetupFlow
            open={showSetupWizard}
            onComplete={() => {
              setShowSetupWizard(false)
              void getSettings()
                .then((s) => {
                  if (s.llm_model) setModel(s.llm_model)
                  if (s.llm_provider) setLlmProvider(s.llm_provider)
                  const un = (s.user_name || '').trim()
                  setUserName(un)
                  if (!un) setAskUserName(true)
                  void refreshConnected()
                  return refreshModels({
                    provider: s.llm_provider ? String(s.llm_provider) : undefined,
                  })
                })
                .catch(() => refreshModels())
            }}
          />
        </Suspense>
      </AppShell>
    )
  }

  if (serverState === 'error') {
    return (
      <AppShell {...shellProps}>
        <div
          className="flex items-center justify-center h-full flex-col gap-4 px-6"
          style={{ background: 'var(--bg-primary)', color: 'var(--text-primary)' }}
        >
          <div style={{ color: 'var(--error)' }} className="text-lg font-medium text-center">
            {serverError || 'Server connection failed'}
          </div>
          <div className="text-sm text-center max-w-md" style={{ color: 'var(--text-muted)' }}>
            The Remedy server could not start or respond. On a fresh install, try
            Retry (starts the local API), then complete setup.
          </div>
          <div className="flex flex-wrap gap-3 justify-center">
            <button
              type="button"
              onClick={() => {
                setServerError('')
                setServerState('connecting')
                if (isTauri()) {
                  void tauriInvoke('restart_server').catch((e: unknown) => {
                    const msg = e instanceof Error ? e.message : String(e)
                    setServerState('error')
                    setServerError(msg || 'Failed to restart server')
                  })
                }
              }}
              className="px-5 py-2 rounded-md text-sm"
              style={{ background: 'var(--accent)', color: '#fff' }}
            >
              Retry
            </button>
            <button
              type="button"
              onClick={() => {
                // Always offer setup on error (first run / wipe). Warm token first.
                void (async () => {
                  try {
                    const { clearApiToken, ensureApiToken } = await import('./api/client')
                    clearApiToken()
                    await ensureApiToken()
                  } catch {
                    /* wizard will surface save/oauth errors */
                  }
                  setServerError('')
                  setServerState('ready')
                  setShowSetupWizard(true)
                })()
              }}
              className="px-5 py-2 rounded-md text-sm"
              style={{
                background: 'var(--bg-tertiary)',
                color: 'var(--text-secondary)',
                border: '1px solid var(--border)',
              }}
            >
              Open setup
            </button>
            <button
              type="button"
              onClick={() => {
                if (!isTauri()) return
                void tauriInvoke('open_data_folder').catch((e: unknown) => {
                  const msg = e instanceof Error ? e.message : String(e)
                  setServerError((prev) =>
                    `${prev ? prev + ' - ' : ''}Could not open data folder: ${msg || 'Tauri bridge unavailable'}`,
                  )
                })
              }}
              className="px-5 py-2 rounded-md text-sm"
              style={{
                background: 'var(--bg-tertiary)',
                color: 'var(--text-secondary)',
                border: '1px solid var(--border)',
              }}
            >
              Open data folder
            </button>
            <button
              type="button"
              onClick={() => openHelp('09-troubleshooting')}
              className="px-5 py-2 rounded-md text-sm"
              style={{
                background: 'var(--bg-tertiary)',
                color: 'var(--text-secondary)',
                border: '1px solid var(--border)',
              }}
            >
              Troubleshooting help
            </button>
          </div>
        </div>
      </AppShell>
    )
  }

  if (showUpdateScreen && desktopInfo?.update_available && desktopInfo.download_url) {
    return (
      <AppShell {...shellProps}>
        <Suspense
          fallback={
            <div className="flex items-center justify-center h-full text-sm" style={{ color: 'var(--text-muted)' }}>
              Loading update…
            </div>
          }
        >
          <UpdateScreen
            info={desktopInfo}
            autoStart
            onClose={() => setShowUpdateScreen(false)}
          />
        </Suspense>
      </AppShell>
    )
  }

  const sessionsSlide = (
    <Sidebar
      embedded
      sessions={studioSessions}
      activeId={activeId}
      busySessionIds={busyIds}
      onSelect={handleSelect}
      onNew={handleNewSession}
      onNewInProject={(projectPath, opts) => {
        void (async () => {
          // New project session starts with whatever is on the bar *now*;
          // user can switch provider immediately — map entry is sticky after that.
          const prov = barProvider
          const mid = barModel
          const s = await createInProject(projectPath, undefined, {
            ...opts,
            llm: { provider: prov, model: mid },
          })
          if (s?.id) {
            setOpenTabs((prev) => new Set([...prev, s.id]))
            setSessionBind(
              s.id,
              String(s.llm_provider || prov),
              String(s.model || mid),
            )
          }
        })()
      }}
      onSetSessionProject={(id, projectPath) => {
        void setSessionProject(id, projectPath)
      }}
      onBulkSetProject={(ids, projectPath) => {
        void bulkSetProject(ids, projectPath)
      }}
      onBrowseProject={async () => {
        if (!isTauri()) {
          const typed = window.prompt('Project folder path')
          return typed && typed.trim() ? typed.trim() : null
        }
        const path = await tauriInvoke<string | null>('pick_folder')
        return path && path.trim() ? path.trim() : null
      }}
      hasMore={sessionsHasMore}
      loading={sessionsLoading}
      loadError={sessionsLoadError}
      onRetry={() => void refreshSessions()}
      loadingMore={sessionsLoadingMore}
      onLoadMore={() => void loadMoreSessions()}
      onDelete={(id) => {
        remove(id)
        handleCloseTab(id)
      }}
      onRename={(id, title) => {
        void rename(id, title)
      }}
      onExport={handleExport}
      onImport={() => void handleImport()}
      openTabIds={openTabIds}
      footer={
        uiMode === 'advanced' ? <TokenCostTicker
          placement="sidebar"
          run={displayRunUsage}
          session={sessionUsage}
          streaming={streaming}
          model={barModel}
          provider={barProvider}
        /> : null
      }
    />
  )

  const renderSettingsPanel = (opts: { embedded: boolean; onClose: () => void }) => (
    <Suspense fallback={<div className="p-4 text-xs" style={{ color: 'var(--text-muted)' }}>Loading settings…</div>}>
      <SettingsPanel
        open
        embedded={opts.embedded}
        onClose={opts.onClose}
        themeId={themeId}
        onThemeChange={setTheme}
        density={density}
        onDensityChange={setDensity}
        customAccent={customAccent}
        onCustomAccentChange={setCustomAccent}
        fontScale={fontScale}
        onFontScaleChange={setFontScale}
        reduceMotion={reduceMotion}
        onReduceMotionChange={setReduceMotion}
        highContrast={highContrast}
        onHighContrastChange={setHighContrast}
        updateInfo={updateInfo}
        checkingUpdates={checkingUpdates}
        updateStatus={updateLastStatus}
        onCheckUpdates={() => {
          void runUpdateCheckVisible()
        }}
        onInstallUpdate={() => {
          if (desktopInfo?.update_available && desktopInfo.download_url) {
            setShowUpdateScreen(true)
          } else {
            void runUpdateCheckVisible()
          }
        }}
        models={models}
        toolProcessMode={toolProcessMode}
        onToolProcessChange={(mode) => {
          setToolProcessMode(mode)
          updateSettings({ tool_process: mode }).catch(() => {})
        }}
        onOpenHelp={openHelp}
        onSettingsSaved={() => {
          void getSettings()
            .then((s) => {
              // Settings is the default for *new* sessions only.
              // Never rewrite the open chat's provider bind.
              if (s.llm_provider && s.llm_model && !activeId) {
                setLlmProvider(String(s.llm_provider))
                setModel(String(s.llm_model))
              }
              setUserName((s.user_name || '').trim())
              setToolProcessMode(normalizeToolProcess(s.tool_process))
              setPrivacyMode(Boolean(s.privacy_mode))
              setApprovalMode(
                (() => {
                  const am = String(s.approval_mode || 'ask').toLowerCase()
                  return am === 'auto' || am === 'full' ? am : 'ask'
                })(),
              )
              void refreshConnected()
              return refreshModels({
                provider: s.llm_provider ? String(s.llm_provider) : undefined,
              })
            })
            .catch(() => refreshModels())
        }}
      />
    </Suspense>
  )

  const renderSlide = (id: SlideId) => {
    switch (id) {
      case 'sessions':
        return sessionsSlide
      case 'settings':
        return renderSettingsPanel({ embedded: true, onClose: () => {} })
      case 'files':
        return <FilesSlide sessionId={activeId} />
      case 'terminal':
        return <TerminalSlide sessionId={activeId} />
      case 'browser':
        return <BrowserSlide />
      case 'scratch':
        return <ScratchSlide sessionId={activeId} />
      case 'automations':
        return <AutomationsSlide />
      default:
        return null
    }
  }

  return (
    <AppShell {...shellProps}>
    <div className="flex flex-col flex-1 min-h-0" style={{ background: 'var(--bg-primary)' }}>
      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        commands={paletteCommands}
      />

      {/* Grove: partner surface (default). Studio stays mounted underneath
          (display:none) so terminals / streams / the computer-host loop
          survive the switch. */}
      {surface === 'grove' && !connectCompact && (
        <GroveApp
          sessions={sessions}
          activeId={activeId}
          setActiveId={setActiveId}
          createSession={create}
          messages={messages}
          partialText={partialText}
          textBreaks={textBreaks}
          streaming={streaming}
          messagesLoading={messagesLoading}
          buildTodos={buildTodos}
          processSteps={processSteps}
          toolProcessMode={toolProcessMode}
          handleSend={handleSend}
          stickNonce={stickNonce}
          onReact={handleReact}
          stop={stop}
          serverReady={serverState === 'ready'}
          userName={userName}
          partnerName={partnerName}
          onSwitchToStudio={() => switchSurface('studio')}
          onShowSessions={!isTauri() ? showSharedSessions : undefined}
          onSpeakingChange={setGroveSpeaking}
          openGoalId={pendingGroveGoal}
          onGoalOpened={() => setPendingGroveGoal(null)}
          openPlace={pendingGrovePlace}
          onPlaceOpened={() => setPendingGrovePlace(null)}
          workMode={workMode}
          onWorkModeChange={setWorkMode}
        />
      )}

      {/* True three-column shell: Left | Chat | Right (rails on outer edges) */}
      <div
        className="studio-shell flex flex-1 min-h-0 h-full items-stretch"
        style={surface === 'grove' && !connectCompact ? { display: 'none' } : undefined}>
        <WorkspaceSide
          side="left"
          active={wsLayout.left}
          width={wsLayout.leftWidth}
          railMode={narrowRails.leftRail}
          onSelect={(id) => patchWs({ left: id })}
          onWidth={(w) => patchWs({ leftWidth: w })}
          onRailMode={(mode) => {
            if (narrowRails.narrow) openNarrowRail(mode === 'open' ? 'left' : null)
            else patchWs({ leftRail: mode, leftOpen: mode === 'open' })
          }}
          onSwap={swapSides}
          onPopout={
            SLIDE_META[wsLayout.left]?.popout
              ? () => setPopout({ id: wsLayout.left, fullscreen: false })
              : undefined
          }
          onFullscreen={
            SLIDE_META[wsLayout.left]?.popout
              ? () => setPopout({ id: wsLayout.left, fullscreen: true })
              : undefined
          }
        >
          {/* Unmount Browser on Grove (native HWND bounds). Keep TerminalSlide
              mounted so a live PTY survives Grove ↔ Studio. */}
          {narrowRails.leftRail === 'open'
          && popout?.id !== wsLayout.left
          && (surface !== 'grove' || wsLayout.left === 'terminal')
            ? renderSlide(wsLayout.left)
            : null}
        </WorkspaceSide>

        {/* Middle: CSS grid rows auto/1fr/auto — flex was collapsing the message feed to 0px. */}
        <div
          className="chat-middle"
          style={{
            display: 'grid',
            gridTemplateRows: 'auto auto minmax(0, 1fr) auto',
            flex: '1 1 0%',
            minWidth: 240,
            minHeight: 0,
            height: '100%',
            alignSelf: 'stretch',
            overflow: 'hidden',
            position: 'relative',
          }}
        >
          <ChatSessionHeader
            title={
              (activeId
                && sessions.find((s) => s.id === activeId)?.title)
              || 'New chat'
            }
            partnerName={partnerName}
            modelLabel={barModel || model}
            providerLabel={barProvider || llmProvider}
            planMode={planMode}
            chatMode={chatMode}
            streaming={streaming}
            messageCount={
              activeId
                ? sessions.find((s) => s.id === activeId)?.message_count
                : messages.length
            }
            onTogglePlanMode={togglePlanMode}
            onOpenGrove={() => switchSurface('grove')}
          />

          <div className="chat-middle-banners" style={{ position: 'relative', zIndex: 6 }}>
            <ApprovalBanner sessionId={activeId} />
            <LifeTaskBanner
              sessionId={activeId}
              refreshSignal={planRefreshSignal}
              onSpeak={
                studioSpeakReplies
                  ? (spoken) => {
                      void studioVoice.speak(spoken)
                    }
                  : undefined
              }
            />
            <PlanBanner
              planMode={planMode}
              sessionId={activeId}
              streaming={streaming}
              refreshSignal={planRefreshSignal}
              onPlanChange={onPlanChange}
              onApproveBuild={({ edit }) => {
                // Leave Plan mode → Build. Banner hides once status is
                // approved/active so the plan card does not stick over chat
                // while implementation is in motion (re-open Plan via Ctrl+B).
                setPlanMode(false)
                const text = 'Implement the approved plan. Follow the saved steps carefully.'
                if (edit) {
                  // Shift+click: pre-fill so the owner can add to it.
                  setEditDraft({ text, key: Date.now() })
                  return
                }
                // One click = sent. handleSend treats "implement" as a build
                // kick so the turn runs with Build tools even before the
                // planMode state above has re-rendered.
                void handleSend(text)
              }}
              onRequestChanges={(hint) => {
                setPlanMode(true)
                // Composer focuses + places the caret at the end on editDraft.
                setEditDraft({ text: hint, key: Date.now() })
                composerRef.current?.focus()
              }}
              onCancelled={() => {
                // Durable cancel already persisted; leave Plan mode so tools unlock.
                setPlanMode(false)
              }}
            />
          </div>

          <div
            className="chat-middle-feed"
            style={{
              minHeight: 0,
              overflow: 'hidden',
              position: 'relative',
            }}
          >
            {/* Grove has its own feed: skip rendering this hidden one while
                Grove is the surface, so streaming chunks aren't rendered
                twice. Remount on switch-back re-sticks to bottom. */}
            {surface !== 'grove' && (
            <ChatWorkspace
              messages={messages}
              partialText={partialText}
              textBreaks={textBreaks}
              partialThinking={partialThinking}
              liveMessageId={liveMessageId}
              streaming={streaming}
              loading={messagesLoading}
              loadError={messagesLoadError}
              planMode={planMode}
              activeTools={activeTools}
              processSteps={processSteps}
              taskProgress={taskProgress}
              buildTodos={buildTodos}
              toolProcessMode={toolProcessMode}
              onEditUserMessage={handleEditUserMessage}
              onQuickPrompt={(text) => void handleSend(text)}
              onRegenerate={(id) => void handleRegenerate(id)}
              onReact={handleReact}
              userName={userName}
              partnerName={partnerName}
              onAttachMarkup={handleAttachMarkup}
              hasOlder={messagesHasOlder}
              loadingOlder={messagesLoadingOlder}
              onLoadOlder={() => void loadOlderMessages()}
              stickNonce={stickNonce}
              projectPath={
                (activeId && sessions.find((s) => s.id === activeId)?.project_path)
                || null
              }
              sessionId={activeId}
            />
            )}
          </div>

          <div
            className="chat-middle-composer flex flex-col"
            style={{ position: 'relative', zIndex: 5 }}
          >
            {/* The session is claimed but the server named no turn to attach
                to (older sidecar / claim ahead of the log): not idle, and the
                reply lands over the session-events refresh. */}
            {!streaming && remoteBusy && (
              <div className="chat-status-banner chat-status-banner-accent" role="status">
                <span className="flex-1 min-w-[12rem]">
                  Remedy is working… the reply will appear here when it lands.
                </span>
              </div>
            )}
            {!streaming
              && activeId
              && getStreamJob(activeId)?.status === 'running' && (
              <div className="chat-status-banner chat-status-banner-accent" role="status">
                <span className="flex-1 min-w-[12rem]">
                  Still working in the background — switch away anytime; Stop
                  ends this session&apos;s turn only.
                </span>
                <button
                  type="button"
                  className="chat-status-btn chat-status-btn-danger"
                  onClick={() => stop()}
                >
                  Stop
                </button>
              </div>
            )}
            {streaming && streamStalled && !stallBannerDismissed && (
              <div className="chat-status-banner chat-status-banner-muted" role="status">
                <span className="flex-1 min-w-[12rem]">
                  Quiet for {stallSeconds}s — model may still be thinking. You can keep waiting
                  or stop if nothing new arrives.
                </span>
                <button
                  type="button"
                  className="chat-status-btn chat-status-btn-ghost"
                  onClick={() => dismissStallBanner()}
                  title="Hide this notice for the rest of this turn"
                >
                  Hide
                </button>
                <button
                  type="button"
                  className="chat-status-btn chat-status-btn-danger"
                  onClick={() => stop()}
                >
                  Stop
                </button>
                <button
                  type="button"
                  className="chat-status-btn chat-status-btn-primary"
                  onClick={() => stopAndRetry()}
                  title="Abort this turn and send the same prompt again"
                >
                  Stop &amp; retry
                </button>
              </div>
            )}
            <TokenCostTicker
              placement="sidebar"
              run={displayRunUsage}
              session={sessionUsage}
              streaming={streaming}
              model={barModel}
              provider={barProvider}
            />
            <LibrarySuggestChip
              suggestion={librarySuggest}
              sessionId={activeId}
              onDismiss={clearLibrarySuggest}
              onOpenLibrary={() => {
                setPanel('skills')
              }}
              onInstalled={() => {
                // Open Skills so the pack is visible; chip auto-clears after success
                setPanel('skills')
              }}
            />
            <Composer
              ref={composerRef}
              acceptNativeDrops={surface !== 'grove'}
              onSend={handleSend}
              onStop={stop}
              onCommand={handleCommand}
              streaming={streaming}
              queue={queue}
              onCancelQueued={cancelQueued}
              onClearQueue={clearQueue}
              onPromoteQueued={promoteQueued}
              onUpdateQueued={updateQueued}
              disabled={serverState !== 'ready'}
              sendBlockedReason={modelSwitching ? 'Connecting to the selected model… Your draft is safe.' : undefined}
              planMode={planMode}
              chatMode={chatMode}
              onTogglePlanMode={togglePlanMode}
              agents={agentDefs}
              editDraft={editDraft}
              sessionId={activeId}
              llmProvider={barProvider || llmProvider}
              llmModel={barModel || model}
              onOpenSettings={openSettings}
              onMic={() => void handleStudioMic()}
              micSupported={studioVoice.micSupported}
              recording={studioVoice.recording}
              transcribing={studioVoice.transcribing}
              micError={studioMicErr}
              ensureSession={async () => {
                if (activeIdRef.current) return activeIdRef.current
                const s = await create(undefined, undefined, { focus: false })
                if (activeIdRef.current) return activeIdRef.current
                if (s?.id) {
                  activeIdRef.current = s.id
                  setActiveId(s.id)
                  setOpenTabs((prev) => new Set([...prev, s.id]))
                }
                return s?.id ?? activeIdRef.current ?? null
              }}
            />
          </div>
        </div>

        <WorkspaceSide
          side="right"
          active={wsLayout.right}
          width={wsLayout.rightWidth}
          railMode={narrowRails.rightRail}
          onSelect={(id) => patchWs({ right: id })}
          onWidth={(w) => patchWs({ rightWidth: w })}
          onRailMode={(mode) => {
            if (narrowRails.narrow) openNarrowRail(mode === 'open' ? 'right' : null)
            else patchWs({ rightRail: mode, rightOpen: mode === 'open' })
          }}
          onSwap={swapSides}
          onPopout={
            SLIDE_META[wsLayout.right]?.popout
              ? () => setPopout({ id: wsLayout.right, fullscreen: false })
              : undefined
          }
          onFullscreen={
            SLIDE_META[wsLayout.right]?.popout
              ? () => setPopout({ id: wsLayout.right, fullscreen: true })
              : undefined
          }
        >
          {narrowRails.rightRail === 'open'
          && popout?.id !== wsLayout.right
          && (surface !== 'grove' || wsLayout.right === 'terminal')
            ? renderSlide(wsLayout.right)
            : null}
        </WorkspaceSide>

        {/* Shared by Terminal / Browser / Scratch — same exit chrome + Esc.
            Unmount while Grove is up: a leftover browser popout would fight
            Grove's BrowserSlide for the single native WebView2. */}
        {popout && (surface !== 'grove' || popout.id === 'terminal') && (
          <PopoutOverlay
            title={(SLIDE_META[popout.id] ?? SLIDE_META.sessions).label}
            fullscreen={popout.fullscreen}
            onClose={() => setPopout(null)}
            onToggleFullscreen={() =>
              setPopout((p) => (p ? { ...p, fullscreen: !p.fullscreen } : null))
            }
          >
            {renderSlide(popout.id)}
          </PopoutOverlay>
        )}
      </div>

      {/* Overlays outside three-column flex so they never collapse chat feed height */}
      <Suspense fallback={null}>
      <TimeTravelTimeline
        open={timeTravelOpen}
        onClose={() => setTimeTravelOpen(false)}
        sessionId={activeId}
        onRestored={() => {
          void reloadMessages()
          void refreshSessions()
        }}
      />
      <MemoryPanel
        open={panel === 'memory'}
        onClose={() => setPanel(null)}
        sessionId={activeId}
      />
      <SkillsPanel
        open={panel === 'skills'}
        onClose={() => setPanel(null)}
        onOpenHelp={openHelp}
      />
      </Suspense>

      {surface === 'grove' && groveSettingsOpen ? (
        <>
          <button
            type="button"
            className="grove-settings-backdrop"
            aria-label="Close settings"
            onClick={closeGroveSettings}
          />
          <div
            className="grove-settings-sheet"
            ref={groveSettingsRef}
            tabIndex={-1}
            role="dialog"
            aria-modal="true"
            aria-label="Settings"
            data-testid="grove-settings"
          >
            <div className="grove-settings-sheet-head">
              <span>Settings</span>
              <button
                type="button"
                className="ui-btn ui-btn-ghost"
                style={{ padding: '0.15rem 0.4rem' }}
                aria-label="Close settings"
                onClick={closeGroveSettings}
              >
                {'\u00D7'}
              </button>
            </div>
            <div className="grove-settings-sheet-body">
              {renderSettingsPanel({ embedded: true, onClose: closeGroveSettings })}
            </div>
          </div>
        </>
      ) : null}

      {/* One status bar for both surfaces: provider/model, thinking, approval,
          privacy, theme, usage, updates, voice. On Grove the Settings toggle
          opens Grove's own sheet and the surface button offers Studio. */}
      <StatusBar
          surface={surface === 'grove' ? 'grove' : 'studio'}
          onOpenStudio={() => switchSurface('studio')}
          sessionId={activeId}
          streaming={streaming}
          model={barModel}
          models={models}
          uiMode={uiMode}
          onUiModeChange={(mode) => {
            setUiMode(mode)
            saveUiMode(mode)
          }}
          provider={barProvider}
          connectedProviders={connectedProviders}
          modelsError={modelsError}
          onProviderModelChange={onProviderModelChange}
          onModelChange={onModelChange}
          onOpenUsage={() => setUsageOpen(true)}
          thinkingLevel={thinkingLevel}
          onThinkingLevelChange={(level) => {
            setThinkingLevel(level)
            updateSettings({ thinking_level: level }).catch(() => {})
          }}
          approvalMode={approvalMode}
          onApprovalModeChange={(mode) => {
            setApprovalMode(mode)
            updateSettings({ approval_mode: mode }).catch(() => {})
          }}
          privacyMode={privacyMode}
          onPrivacyModeChange={(on) => {
            setPrivacyMode(on)
            updateSettings({ privacy_mode: on }).catch(() => {})
          }}
          toolProcessMode={toolProcessMode}
          onToolProcessChange={(mode) => {
            setToolProcessMode(mode)
            updateSettings({ tool_process: mode }).catch(() => {})
          }}
          themeId={themeId}
          theme={theme}
          onThemeChange={setTheme}
          planMode={planMode}
          chatMode={chatMode}
          onTogglePlanMode={togglePlanMode}
          panel={
            wsLayout.right === 'settings' && wsLayout.rightRail === 'open'
              ? 'settings'
              : panel === 'settings'
                ? null
                : panel
          }
          onTogglePanel={(p) => {
            if (p === 'settings' && surface === 'grove') {
              // Grove has no rail: Settings is a sheet over the surface.
              openSettings()
              return
            }
            if (p === 'settings') {
              // Toggle right-rail settings; never collapse chat.
              setPanel(null)
              setWsLayout((prev) => {
                const already =
                  prev.right === 'settings' && prev.rightRail === 'open'
                if (already) {
                  const next = {
                    ...prev,
                    rightRail: 'thin' as const,
                    rightOpen: false,
                  }
                  saveWorkspaceLayout(next)
                  return next
                }
                const next = {
                  ...prev,
                  left: prev.left === 'settings' ? ('sessions' as const) : prev.left,
                  leftRail:
                    prev.left === 'settings' ? ('open' as const) : prev.leftRail,
                  right: 'settings' as const,
                  rightRail: 'open' as const,
                  rightOpen: true,
                }
                saveWorkspaceLayout(next)
                return next
              })
              return
            }
            setPanel((prev) => (prev === p ? null : p))
          }}
          onOpenHelp={() => openHelp()}
          updateAvailable={updateAvailable}
          onCheckUpdates={() => {
            void runUpdateCheckVisible()
          }}
          onInstallUpdate={() => {
            if (desktopInfo?.update_available && desktopInfo.download_url) {
              setShowUpdateScreen(true)
            } else {
              void runUpdateCheckVisible()
            }
          }}
          timeTravelOpen={timeTravelOpen}
          onToggleTimeTravel={() => setTimeTravelOpen((v) => !v)}
          onOpenGrove={() => switchSurface('grove')}
          speakReplies={studioSpeakReplies}
          speaking={surface === 'grove' ? groveSpeaking : studioVoice.speaking}
          onToggleSpeak={toggleStudioSpeak}
        />

        <Suspense fallback={null}>
          <UsageDashboard
            open={usageOpen}
            onClose={() => setUsageOpen(false)}
            sessionId={activeId}
            provider={barProvider}
            model={barModel}
          />
        </Suspense>

        <Suspense fallback={null}>
          <DiagnosticsPanel
            open={diagnosticsOpen}
            onClose={() => setDiagnosticsOpen(false)}
          />
        </Suspense>

        {switchToast && (
          <div
            className="fixed bottom-16 left-1/2 -translate-x-1/2 z-50 px-3 py-2 rounded-lg text-xs shadow-lg max-w-[90vw]"
            style={{
              background: 'var(--bg-secondary)',
              border: '1px solid var(--accent)',
              color: 'var(--text-primary)',
            }}
            role="status"
          >
            {switchToast}
          </div>
        )}
    </div>

    <HouseRulesUpdateOffer
      open={Boolean(houseRulesOffer) && !showSetupWizard && !showHouseRulesRevisit}
      offer={houseRulesOffer}
      onGo={() => dismissHouseRulesOffer(true)}
      onLater={() => dismissHouseRulesOffer(false)}
    />

    {showHouseRulesRevisit && !showSetupWizard ? (
      <div className="fixed inset-0 z-[85]" style={{ background: 'var(--bg-primary)' }}>
        <Suspense fallback={null}>
          <SetupFlow
            open
            revisit
            onComplete={() => setShowHouseRulesRevisit(false)}
          />
        </Suspense>
      </div>
    ) : null}

    <UserNamePrompt
      open={askUserName && !showSetupWizard && !houseRulesOffer && !showHouseRulesRevisit}
      initial={userName}
      onSave={(n) => {
        setUserName(n)
        setAskUserName(false)
        void updateSettings({ user_name: n }).catch(() => {})
        try {
          localStorage.removeItem('remedy.userName.skipped')
        } catch {
          /* */
        }
      }}
      onSkip={() => {
        setAskUserName(false)
        try {
          localStorage.setItem('remedy.userName.skipped', '1')
        } catch {
          /* */
        }
      }}
    />

    <QuitServerWarning
      open={quitWarnOpen}
      onCancel={() => setQuitWarnOpen(false)}
      onConfirmQuit={(dont) => {
        void confirmQuitApp(dont)
      }}
    />

    <ConcurrentTurnDialog
      open={Boolean(concurrentConfirm)}
      runningCount={runningCount}
      onCancel={() => {
        concurrentConfirm?.resolve?.(false)
        setConcurrentConfirm(null)
      }}
      onContinue={() => {
        const pending = concurrentConfirm
        setConcurrentConfirm(null)
        if (!pending) return
        skipConcurrentConfirmRef.current = true
        void Promise.resolve(handleSend(pending.text, pending.attachments, pending.opts)).then((sent) =>
          pending.resolve?.(sent !== false),
        )
      }}
    />

    <ConfirmDialog
      open={Boolean(planLeaveConfirm)}
      title="Leave Plan mode?"
      body={
        planLeaveConfirm
          ? `The draft plan "${planLeaveConfirm.title}" is still waiting for approval.

Keep it and you can Approve → Build later from the plan card. Discard cancels it for good.`
          : ''
      }
      confirmLabel="Discard"
      cancelLabel="Keep draft"
      danger
      onCancel={() => {
        // Keep draft: leave Plan mode, plan stays on file (card shows "Plan ready").
        setPlanLeaveConfirm(null)
        setPlanMode(false)
      }}
      onConfirm={() => {
        const p = planLeaveConfirm
        setPlanLeaveConfirm(null)
        if (p?.id) {
          void cancelPlan(p.id).catch(() => {})
          currentPlanRef.current = null
          setPlanRefreshSignal((n) => n + 1)
        }
        setPlanMode(false)
      }}
    />

    <AboutDialog
      open={aboutOpen}
      onClose={() => setAboutOpen(false)}
      version={
        appVersion || updateInfo?.current_version || desktopInfo?.current_version || undefined
      }
      userName={userName}
      onOpenHelp={openHelp}
      onOpenSettings={openSettings}
      onOpenDiagnostics={() => setDiagnosticsOpen(true)}
    />
    </AppShell>
  )
}
