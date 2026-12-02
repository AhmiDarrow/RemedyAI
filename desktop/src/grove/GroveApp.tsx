/** Grove — the partner surface and default home (docs/LIFE_TASK_PARTNER.md).
 *
 * Home is the owner's life, not a chat log: goals as living plots Remedy
 * tends. Opening a plot is a room with two tabs — Alongside (the live stage:
 * Browser rail + talk strip) and Storyline (the goal's co-written record).
 * Studio (the full workbench) is one tap away; the choice persists.
 */

import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useI18n } from '../i18n'
import {
  getLifeBoard,
  APPROVALS_CHANGED_EVENT,
  listApprovals,
  createLifeGoal,
  clearLifeActivity,
  deleteLifeGoal,
  renameLifeGoal,
  patchLifeGoal,
  type LifeBoard,
  type LifeGoal,
  type PendingApproval,
} from '../api/partner'
import { DecisionCard } from './DecisionCard'
import { LifeTaskBanner } from '../components/LifeTaskBanner'
import { COMPUTER_UI_EVENT } from '../api/computer'
import { RemedyLogo } from '../components/RemedyLogo'
import { BrowserSlide } from '../components/slides/BrowserSlide'
import { GroveChat } from './GroveChat'
import type { BuildTodo } from '../components/BuildTodos'
import { useSplit } from './useSplit'
import type { SendAttachment } from '../components/Composer'
import { messagesToMoments, latestExchange } from './storylineMoments'
import { getSettings } from '../api/settings'
import { useVoice } from '../voice/useVoice'
import type { GenderRole } from '../voice/pickVoice'
import type { ChatMessage, ChatSession } from '../types'
import type { ProcessStep, ToolProcessMode } from '../utils/toolLabels'
import './grove.css'
import { setAgentIdentity } from '../i18n/pronouns'
import {
  ensureHeadSession,
  getHead,
  needsOwner,
  setGoalLink,
  stateWords,
  stepGoalNow,
  type HeadChild,
  type HeadOverview,
} from '../api/head'
import { RemedyHead } from './RemedyHead'
import { ChildRoom } from './ChildRoom'

const GOAL_SESSIONS_KEY = 'remedy.grove.goalSessions.v1'
const HOME_SESSION_KEY = 'remedy.grove.homeSession.v1'

function loadHomeSession(): string {
  try {
    return localStorage.getItem(HOME_SESSION_KEY) || ''
  } catch {
    return ''
  }
}

function saveHomeSession(id: string): void {
  try {
    localStorage.setItem(HOME_SESSION_KEY, id)
  } catch {
    /* */
  }
}

// Shown only when the board is empty — illustrations of what Grove is for,
// not real goals. Clicking one seeds a real goal with that title.
const EXAMPLE_PLOTS: { icon: string; title: string; hint: string }[] = [
  { icon: '🧾', title: 'Sort out this month’s receipts', hint: 'Drop a photo — I’ll total and organize them' },
  { icon: '✈️', title: 'Plan a weekend trip', hint: 'Tell me where and when; I’ll research and draft it' },
  { icon: '📄', title: 'Polish my resume', hint: 'Share it and the role — we’ll tailor it together' },
  { icon: '🛒', title: 'Reorder the usuals', hint: 'I can shop with you, you approve the checkout' },
]

function loadGoalSessions(): Record<string, string> {
  try {
    const raw = localStorage.getItem(GOAL_SESSIONS_KEY)
    const obj = raw ? JSON.parse(raw) : null
    return obj && typeof obj === 'object' ? obj : {}
  } catch {
    return {}
  }
}

function saveGoalSessions(map: Record<string, string>): void {
  try {
    localStorage.setItem(GOAL_SESSIONS_KEY, JSON.stringify(map))
  } catch {
    /* */
  }
}

function timeOfDayGreeting(name: string, t: (key: string) => string): string {
  const h = new Date().getHours()
  const key =
    h < 5
      ? 'grove.helloLate'
      : h < 12
        ? 'grove.helloMorning'
        : h < 18
          ? 'grove.helloAfternoon'
          : 'grove.helloEvening'
  const part = t(key)
  return name ? `${part}, ${name}` : part
}

export interface GroveAppProps {
  sessions: ChatSession[]
  activeId: string | null
  setActiveId: (id: string) => void
  createSession: (
    title?: string,
    llm?: { provider?: string; model?: string },
    opts?: { focus?: boolean; origin?: string },
  ) => Promise<ChatSession | null>
  messages: ChatMessage[]
  partialText: string
  textBreaks?: number[]
  streaming: boolean
  messagesLoading: boolean
  buildTodos?: BuildTodo[]
  processSteps?: ProcessStep[]
  toolProcessMode?: ToolProcessMode
  handleSend: (
    text: string,
    attachments?: SendAttachment[],
    opts?: { mode?: 'after' | 'interrupt' | 'steer'; sessionId?: string },
  ) => Promise<void | boolean> | void | boolean
  stickNonce: number
  /** Owner reacts to one of Remedy's messages ('' clears). */
  onReact?: (messageId: string, emoji: string) => void
  stop: () => void
  serverReady: boolean
  userName: string
  partnerName: string
  onSwitchToStudio: () => void
  onShowSessions?: () => void
  /** Mirror of this surface's playback state for the shared status bar. */
  onSpeakingChange?: (speaking: boolean) => void
  /** Goal room Remedy asked to open herself (app_control open_goal). */
  openGoalId?: string | null
  /** Ack once the requested goal has been opened (or found absent). */
  onGoalOpened?: () => void
  /** Grove place Remedy asked to show (app_control switch_surface). */
  openPlace?: 'home' | 'alongside' | 'storyline' | null
  /** Ack once the requested Grove tab is on screen. */
  onPlaceOpened?: () => void
  workMode?: 'chat' | 'plan' | 'build'
  onWorkModeChange?: (mode: 'chat' | 'plan' | 'build', sessionId?: string) => void
}

type GroveView =
  | { kind: 'home' }
  | { kind: 'goal'; goal: LifeGoal }
  | { kind: 'child'; childId: string }
type RoomTab = 'alongside' | 'storyline'

export function GroveApp({
  sessions,
  activeId,
  setActiveId,
  createSession,
  messages,
  partialText,
  textBreaks = [],
  streaming,
  messagesLoading,
  buildTodos = [],
  processSteps = [],
  toolProcessMode = 'off',
  handleSend,
  stickNonce,
  onReact,
  stop,
  serverReady,
  userName,
  partnerName,
  onSwitchToStudio,
  onShowSessions,
  onSpeakingChange,
  openGoalId,
  onGoalOpened,
  openPlace,
  onPlaceOpened,
  workMode = 'build',
  onWorkModeChange,
}: GroveAppProps) {
  const { t } = useI18n()
  const [view, setView] = useState<GroveView>({ kind: 'home' })
  const [tab, setTab] = useState<RoomTab>('alongside')
  // Home surface mirrors a goal room's tabs: plots (default) · Alongside
  // (live browser stage — shop/browse together) · Storyline (the record).
  const [homeTab, setHomeTab] = useState<'plots' | 'alongside' | 'storyline'>('plots')

  // When Remedy starts driving the Browser rail (shopping, forms), bring the
  // stage on screen: an unmounted rail has no bounds, so her page snapshots
  // degrade to desktop captures and she loses her eyes. Alongside = watching.
  const viewKindRef = useRef(view.kind)
  viewKindRef.current = view.kind
  useEffect(() => {
    const onComputerUi = (e: Event) => {
      const detail = (e as CustomEvent).detail as { openBrowser?: boolean } | undefined
      if (!detail?.openBrowser) return
      if (viewKindRef.current === 'home') {
        setHomeTab((cur) => (cur === 'alongside' ? cur : 'alongside'))
      } else {
        setTab((cur) => (cur === 'alongside' ? cur : 'alongside'))
      }
    }
    window.addEventListener(COMPUTER_UI_EVENT, onComputerUi)
    return () => window.removeEventListener(COMPUTER_UI_EVENT, onComputerUi)
  }, [])
  const [board, setBoard] = useState<LifeBoard | null>(null)
  const [approvals, setApprovals] = useState<PendingApproval[]>([])
  // Remedy at the head: her children, routines, heartbeat, goal links.
  const [head, setHead] = useState<HeadOverview | null>(null)
  // Decisions surface as one card at a time; this brings a tucked card back.
  const [decisionTucked, setDecisionTucked] = useState(false)
  const decisionSeen = useRef<Set<string>>(new Set())
  // Draft lives inside GroveChat now; mic transcripts send directly.
  const [, setDraft] = useState('')
  const [busy, setBusy] = useState(false)
  const [micErr, setMicErr] = useState('')
  const goalSessionsRef = useRef<Record<string, string>>(loadGoalSessions())

  // ---- voice: speak-back (gender-matched) + hearing ----
  const [gender, setGender] = useState<GenderRole>('female')
  useEffect(() => {
    getSettings()
      .then((s) => {
        const g = String(s.agent_gender || 'female').toLowerCase()
        setAgentIdentity({ gender: g, name: s.name })
        setGender(g === 'male' ? 'male' : g === 'neutral' ? 'neutral' : 'female')
      })
      .catch(() => {})
  }, [])
  const voice = useVoice({ gender, enabled: serverReady })
  const speakReplies = voice.status?.settings?.speak_replies ?? false

  useEffect(() => {
    onSpeakingChange?.(voice.speaking)
  }, [voice.speaking, onSpeakingChange])

  // Speak each finished reply aloud when the owner chose speak-back.
  const prevStreamingRef = useRef(false)
  useEffect(() => {
    if (prevStreamingRef.current && !streaming && speakReplies) {
      for (let i = messages.length - 1; i >= 0; i--) {
        const m = messages[i]
        if (m.role === 'assistant' && (m.content || '').trim() && !m.reverted) {
          void voice.speak(m.content)
          break
        }
      }
    }
    prevStreamingRef.current = streaming
  }, [streaming, speakReplies, messages, voice])

  const sendFromGroveRef = useRef<((t: string) => Promise<void>) | null>(null)
  const handleMic = useCallback(async () => {
    if (voice.transcribing) return
    if (voice.recording) {
      const text = await voice.stopRecording()
      if (text) {
        setDraft(text)
        // Hands-free: heard speech sends (payment/credential steps still
        // stop at their non-waivable checkpoints server-side).
        try {
          await sendFromGroveRef.current?.(text)
        } catch (e) {
          // The words stay in the box (setDraft above); say why they did not go.
          setMicErr(e instanceof Error ? e.message : 'Send failed — try again.')
        }
      }
    } else {
      voice.stopSpeaking()
      setMicErr('')
      const ok = await voice.startRecording()
      if (!ok) {
        setMicErr('Microphone is blocked in this browser. Allow it for this site, or type instead.')
      }
    }
  }, [voice])

  const refreshHead = useCallback(() => {
    if (!serverReady) return
    getHead()
      .then(setHead)
      .catch(() => {})
  }, [serverReady])

  // Board polls and pushed changes both list approvals; only the newest
  // request may set them, so an older answer cannot bring back a resolved one.
  const approvalsGenRef = useRef(0)
  const refreshApprovals = useCallback(() => {
    const gen = ++approvalsGenRef.current
    listApprovals()
      .then((list) => {
        if (gen === approvalsGenRef.current) setApprovals(list)
      })
      .catch(() => {})
  }, [])

  const refreshBoard = useCallback(() => {
    if (!serverReady) return
    getLifeBoard()
      .then(setBoard)
      .catch(() => {})
    refreshApprovals()
    refreshHead()
  }, [serverReady, refreshHead, refreshApprovals])

  // Poll lightly, and not at all while the window is hidden — nothing to
  // draw, nothing to spend. Faster while one of her children is working.
  const someoneWorking =
    head?.head.state === 'working' || (head?.children || []).some((c) => c.state === 'working' || c.state === 'queued')
  useEffect(() => {
    refreshBoard()
    const t = setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return
      refreshBoard()
    }, someoneWorking ? 5_000 : 12_000)
    return () => clearInterval(t)
  }, [refreshBoard, someoneWorking])

  // The runtime pushes every approval change (App relays it), so a request
  // shows the moment it is asked, not on the next board poll.
  useEffect(() => {
    if (!serverReady) return
    window.addEventListener(APPROVALS_CHANGED_EVENT, refreshApprovals)
    return () => window.removeEventListener(APPROVALS_CHANGED_EVENT, refreshApprovals)
  }, [serverReady, refreshApprovals])

  // One-time move of goal↔conversation links from this browser to Remedy,
  // so routines and autopilot (which run on the PC) find the same rooms.
  const migratedRef = useRef(false)
  useEffect(() => {
    if (!head || migratedRef.current) return
    migratedRef.current = true
    const local = goalSessionsRef.current
    for (const [gid, sid] of Object.entries(local)) {
      if (!head.goals[gid]?.session_id && sessions.some((x) => x.id === sid)) {
        void setGoalLink(gid, { session_id: sid }).catch(() => {})
      }
    }
  }, [head, sessions])

  /** Session bound to a goal's room — reuse if it still exists, else create.
   *
   * In-flight promises are de-duped per goal so a double-click (or mic +
   * re-click) can't create two sessions and orphan the first. */
  const goalPendingRef = useRef<Map<string, Promise<string | null>>>(new Map())
  const ensureGoalSession = useCallback(
    (goal: LifeGoal): Promise<string | null> => {
      const map = goalSessionsRef.current
      const serverLinked = head?.goals[goal.id]?.session_id
      if (serverLinked && sessions.some((s) => s.id === serverLinked)) {
        map[goal.id] = serverLinked
        setActiveId(serverLinked)
        return Promise.resolve(serverLinked)
      }
      const existing = map[goal.id]
      if (existing && sessions.some((s) => s.id === existing)) {
        setActiveId(existing)
        return Promise.resolve(existing)
      }
      const inflight = goalPendingRef.current.get(goal.id)
      if (inflight) return inflight
      const p = (async () => {
        const s = await createSession(`🌿 ${goal.title}`, undefined, { focus: true, origin: 'grove' })
        if (s?.id) {
          map[goal.id] = s.id
          saveGoalSessions(map)
          void setGoalLink(goal.id, { session_id: s.id }).catch(() => {})
          return s.id
        }
        return null
      })().finally(() => goalPendingRef.current.delete(goal.id))
      goalPendingRef.current.set(goal.id, p)
      return p
    },
    [sessions, setActiveId, createSession, head],
  )

  const openGoal = useCallback(
    (goal: LifeGoal) => {
      setView({ kind: 'goal', goal })
      setTab('alongside')
      void ensureGoalSession(goal)
    },
    [ensureGoalSession],
  )

  // Remedy opening a goal room "within herself" (app_control open_goal). Wait
  // for the board so a just-created goal resolves; ack once handled (found or
  // not) so App clears the request and we don't reopen on every board refresh.
  useEffect(() => {
    if (!openGoalId || !board) return
    const g = (board.goals || []).find((x) => x.id === openGoalId)
    if (g) openGoal(g)
    onGoalOpened?.()
  }, [openGoalId, board, openGoal, onGoalOpened])

  // Remedy going to Grove home / Alongside / Storyline without a click.
  useEffect(() => {
    if (!openPlace) return
    setView({ kind: 'home' })
    if (openPlace === 'alongside') {
      setHomeTab('alongside')
      setTab('alongside')
    } else if (openPlace === 'storyline') {
      setHomeTab('storyline')
      setTab('storyline')
    } else {
      setHomeTab('plots')
    }
    onPlaceOpened?.()
  }, [openPlace, onPlaceOpened])

  /** The runtime owns Grove's shared home session across clients. */
  const homeSessionPendingRef = useRef<Promise<string | null> | null>(null)
  const homeSessionRef = useRef<string>(loadHomeSession())
  const homeMounted = useRef(false)
  useEffect(() => {
    homeMounted.current = true
    return () => { homeMounted.current = false }
  }, [])
  const ensureHomeSession = useCallback((): Promise<string | null> => {
    const headId = head?.head.session_id
    const headSess = headId ? sessions.find((s) => s.id === headId) : undefined
    if (headId && (headId === homeSessionRef.current || (headSess && !headSess.project_path))) {
      homeSessionRef.current = headId
      saveHomeSession(headId)
      if (activeId !== headId) setActiveId(headId)
      return Promise.resolve(headId)
    }
    if (homeSessionPendingRef.current) return homeSessionPendingRef.current
    const remembered = sessions.find((s) => s.id === homeSessionRef.current && !s.project_path)
    const p = ensureHeadSession(remembered?.id)
      .then((sid) => {
        homeSessionRef.current = sid
        saveHomeSession(sid)
        if (homeMounted.current) {
          setActiveId(sid)
          refreshHead()
        }
        return sid
      })
      .catch(() => null)
      .finally(() => { homeSessionPendingRef.current = null })
    homeSessionPendingRef.current = p
    return p
  }, [activeId, sessions, setActiveId, head?.head.session_id, refreshHead])

  const openChild = useCallback((c: HeadChild) => {
    setView({ kind: 'child', childId: c.child_id })
  }, [])

  /** Timeline rows open the room they belong to: a child, a goal, or Remedy. */
  const openAnySession = useCallback(
    (sid: string) => {
      const child = head?.children.find((c) => c.session_id === sid)
      if (child) {
        setView({ kind: 'child', childId: child.child_id })
        return
      }
      const gid = Object.values(head?.goals || {}).find((l) => l.session_id === sid)?.goal_id
      const g = gid ? (board?.goals || []).find((x) => x.id === gid) : undefined
      if (g) {
        openGoal(g)
        return
      }
      setView({ kind: 'home' })
      setHomeTab('plots')
      if (sessions.some((x) => x.id === sid)) setActiveId(sid)
    },
    [head, board, openGoal, sessions, setActiveId],
  )

  const sendFromGrove = useCallback(
    async (text: string, attachments?: SendAttachment[]) => {
      const t = text.trim()
      if (!t && !attachments?.length) return
      // A send already running (a voice message): say so, so the box keeps
      // what was typed instead of clearing it as if it had gone.
      if (busy) throw new Error('Still sending — try again in a moment.')
      setBusy(true)
      try {
        let sid: string | null = null
        if (view.kind === 'goal') {
          sid = await ensureGoalSession(view.goal)
        } else if (view.kind === 'child') {
          sid = await ensureHomeSession()
        } else {
          sid = await ensureHomeSession()
        }
        // Grove has no queue UI: a message sent while she is working steers
        // her — the words join the running turn at its next step (she keeps
        // going and folds them in). With an attachment, or if the turn just
        // ended, it falls back to stop-and-send. Idle sends are unaffected.
        // Without this room's own conversation the send would fall back to
        // whatever chat was open last.
        if (!sid) throw new Error('Could not open this conversation — try again.')
        const sent = await handleSend(t, attachments, { sessionId: sid, mode: 'steer' })
        if (sent === false) throw new Error('The message was not sent.')
        setDraft('')
      } finally {
        setBusy(false)
      }
    },
    [busy, view, ensureGoalSession, ensureHomeSession, handleSend],
  )
  sendFromGroveRef.current = sendFromGrove

  // Base Grove home is the ongoing meeting place — one continuous, project-
  // free conversation. On entering home, bind to the home session (never a
  // Studio project chat). Her memory (Soul Field + Partner Memory) carries
  // the relationship across it, so it never feels like it has limits.
  useEffect(() => {
    if ((view.kind !== 'home' && view.kind !== 'child') || !serverReady) return
    // Let the runtime resolve the shared home before the session list finishes loading.
    void ensureHomeSession()
  }, [view.kind, serverReady, ensureHomeSession])

  // Slide-able bars: the owner sizes their own windows; sizes persist.
  const homeSplit = useSplit({
    storageKey: 'remedy.grove.split.home.v1',
    axis: 'x',
    initial: 0.44,
    min: 0.28,
    max: 0.72,
    label: 'Resize plots and chat',
  })
  const roomSplit = useSplit({
    storageKey: 'remedy.grove.split.room.v1',
    axis: 'y',
    initial: 0.6,
    min: 0.3,
    max: 0.8,
    label: 'Resize stage and chat',
  })

  const [plantError, setPlantError] = useState('')
  const plantGoal = useCallback(
    async (title: string): Promise<boolean> => {
      const t = title.trim()
      if (!t) return false
      setPlantError('')
      try {
        const g = await createLifeGoal(t)
        refreshBoard()
        if (g?.id) openGoal(g)
        return true
      } catch {
        setPlantError("I couldn't plant that goal just now — try again in a moment.")
        return false
      }
    },
    [refreshBoard, openGoal],
  )

  const removeGoal = useCallback(
    async (id: string) => {
      try {
        await deleteLifeGoal(id)
      } catch {
        /* best-effort; refresh reflects truth */
      }
      refreshBoard()
    },
    [refreshBoard],
  )

  const editGoal = useCallback(
    async (id: string, current: string) => {
      const next = window.prompt('Rename this plot', current)
      if (next == null) return
      const t = next.trim()
      if (!t || t === current) return
      try {
        await renameLifeGoal(id, t)
      } catch {
        /* best-effort */
      }
      refreshBoard()
    },
    [refreshBoard],
  )

  const goals = board?.goals || []
  const needsYou = approvals.length
  const waitingOnYou = useMemo(() => {
    if (!activeId) return needsYou > 0
    return approvals.some((a) => !a.session_id || a.session_id === activeId)
  }, [approvals, activeId, needsYou])
  const lastStep = board?.last_step || null
  const exchange = useMemo(() => latestExchange(messages), [messages])
  const moments = useMemo(() => messagesToMoments(messages), [messages])

  // Storyline keeps the newest moment (and "Happening now") in view.
  const storyRef = useRef<HTMLDivElement | null>(null)
  useEffect(() => {
    const el = storyRef.current
    if (el && (tab === 'storyline' || homeTab === 'storyline'))
      el.scrollTop = el.scrollHeight
  }, [moments.length, partialText, streaming, tab, homeTab])

  /** Talk / Plan / Build for whichever conversation this view talks to.
   * Lives in the view itself (home row, room top bars) — the bottom bar no
   * longer carries a mode toggle. Ctrl+B still cycles it everywhere. */
  const modeChips = (ensureSid: () => Promise<string | null>, compact = false) => (
    <div className={`grove-mode-row${compact ? ' compact' : ''}`} role="group" aria-label="How we work">
      {(
        [
          ['chat', 'Talk', 'Just talk — no tools unless you ask'],
          ['plan', 'Plan', 'Outline first, then build'],
          ['build', 'Build', 'Do the work when you ask'],
        ] as const
      ).map(([id, label, title]) => (
        <button
          key={id}
          type="button"
          className={`grove-mode-chip${workMode === id ? ' on' : ''}`}
          aria-pressed={workMode === id}
          title={title}
          onClick={() => {
            void ensureSid().then((sid) => {
              if (sid) onWorkModeChange?.(id, sid)
            })
          }}
        >
          {label}
        </button>
      ))}
    </div>
  )

  const decisionCard = (
    <DecisionCard
      serverReady={serverReady}
      onResolved={refreshBoard}
      tucked={decisionTucked}
      onTucked={setDecisionTucked}
      seen={decisionSeen.current}
    />
  )

  const workspaceLinks = (
    <div className="grove-workspace-links">
      {onShowSessions && (
        <button type="button" className="grove-switch" onClick={onShowSessions}>
          {t('bar.sessions')}
        </button>
      )}
      <button type="button" className="grove-switch" onClick={onSwitchToStudio}>
        {t('bar.studio')}
      </button>
    </div>
  )

  // ---------------- home ----------------
  if (view.kind === 'home') {
    return (
      <div className="grove-surface" data-testid="grove-home">
        <div className="grove-topbar">
          {/* Circuit-R monogram — never the ✚ cross (non-medical branding). */}
          <div className="grove-brand">
            <RemedyLogo size={18} variant="auto" title="Remedy" />
            {partnerName || 'Remedy'}
          </div>
          <div className="grove-tabs home" role="group" aria-label="Grove views">
            <button
              type="button"
              className={homeTab === 'plots' ? 'on' : ''}
              aria-pressed={homeTab === 'plots'}
              onClick={() => setHomeTab('plots')}
            >
              Home
            </button>
            <button
              type="button"
              className={homeTab === 'alongside' ? 'on' : ''}
              aria-pressed={homeTab === 'alongside'}
              onClick={() => setHomeTab('alongside')}
              title="Live stage — I drive the browser, you watch (shop, forms, email)"
            >
              {t('grove.alongside')}
            </button>
            <button
              type="button"
              className={homeTab === 'storyline' ? 'on' : ''}
              aria-pressed={homeTab === 'storyline'}
              onClick={() => setHomeTab('storyline')}
              title="Everything we say and do, in order, in plain words"
            >
              {t('grove.storyline')}
            </button>
          </div>
          {workspaceLinks}
        </div>

        {homeTab === 'plots' && (
        <div
          className={`grove-split${homeSplit.dragging ? ' dragging' : ''}`}
          ref={homeSplit.containerRef}
        >
        <div className="grove-scroll" style={{ width: `${homeSplit.ratio * 100}%` }}>
          <header className="grove-hello">
            <p className="grove-eyebrow">Your space</p>
            <h1>{timeOfDayGreeting(userName, t)}</h1>
            <p className="grove-intro">
              {goals.length
                ? `${goals.length} ${goals.length === 1 ? 'goal' : 'goals'} in progress${needsYou ? ` · ${needsYou} waiting for you` : ''}`
                : 'Bring a goal, a question, or something you’d like a hand with.'}
            </p>
          </header>

          <div className="grove-away">
            {goals.length > 0 && lastStep?.did && (
              <div className="grove-pill">
                <span className="k" /> Last: {lastStep.did}
                {lastStep.goal ? ` — ${lastStep.goal}` : ''}
                <button
                  type="button"
                  className="grove-pill-x"
                  title="Clear this"
                  aria-label="Clear last activity"
                  onClick={() => {
                    void clearLifeActivity().then(refreshBoard).catch(() => {})
                  }}
                >
                  ×
                </button>
              </div>
            )}
            {needsYou > 0 && (
              <button type="button" className="grove-pill needs" onClick={() => setDecisionTucked(false)}>
                <span className="k" /> Needs you: {needsYou} decision
                {needsYou > 1 ? 's' : ''} waiting
              </button>
            )}
          </div>

          <div className="grove-approvals">
            <LifeTaskBanner
              sessionId={null}
              onSpeak={(spoken) => {
                void voice.speak(spoken)
              }}
            />
          </div>

          <RemedyHead
            overview={head}
            partnerName={partnerName}
            onChanged={refreshHead}
            onOpenChild={(c) => openChild(c)}
            onOpenHead={() => {
              setHomeTab('plots')
              void ensureHomeSession()
            }}
            onOpenSession={openAnySession}
          />

          {modeChips(ensureHomeSession)}

          <h2 className="grove-section-label">{goals.length ? 'Your goals' : 'A few places to start'}</h2>
          <div className="grove-plots">
            {goals.map((g) => (
              <div
                key={g.id}
                className="grove-plot"
                data-testid="grove-plot"
              >
                <div className="grove-plot-actions">
                  <button
                    type="button"
                    className="grove-plot-act"
                    title="Rename"
                    aria-label={`Rename ${g.title}`}
                    onClick={(e) => {
                      e.stopPropagation()
                      void editGoal(g.id, g.title)
                    }}
                  >
                    ✎
                  </button>
                  <button
                    type="button"
                    className="grove-plot-act del"
                    title="Remove"
                    aria-label={`Remove ${g.title}`}
                    onClick={(e) => {
                      e.stopPropagation()
                      void removeGoal(g.id)
                    }}
                  >
                    ×
                  </button>
                </div>
                <button type="button" className="grove-plot-open" onClick={() => openGoal(g)} aria-label={`Open goal: ${g.title}`}>
                <div className="kind">
                  🌿 {g.horizon || g.status || 'growing'}
                </div>
                <h2>{g.title}</h2>
                {(g.next_action || g.done_looks_like) && (
                  <div className="last">
                    {g.next_action
                      ? `Next: ${g.next_action}`
                      : `Done looks like: ${g.done_looks_like}`}
                  </div>
                )}
                {head?.goals[g.id]?.last_update && (
                  <div className="last autopilot-note">
                    <b>{stateWords(head.goals[g.id].state || 'idle')}</b> · {head.goals[g.id].last_update}
                  </div>
                )}
                <span className="livechip">Continue <span aria-hidden>→</span></span>
                </button>
                <div className="grove-plot-foot">
                  <label
                    className="rh-switch mini"
                    title="Keep going on its own — Remedy takes a step now and then, and stops when she needs you"
                  >
                    <input
                      type="checkbox"
                      checked={!!head?.goals[g.id]?.autopilot}
                      onChange={(e) => {
                        void setGoalLink(g.id, { autopilot: e.target.checked })
                          .then(refreshHead)
                          .catch(() => {})
                      }}
                      aria-label={`Keep going on ${g.title} on its own`}
                    />
                    <span className="rh-switch-track" aria-hidden />
                    <span>On its own</span>
                  </label>
                  {head?.goals[g.id]?.state && head.goals[g.id].state !== 'idle' && (
                    <span className={`grove-plot-state s-${head.goals[g.id].state}${needsOwner(head.goals[g.id].state) ? ' needs' : ''}`}>
                      {stateWords(head.goals[g.id].state)}
                    </span>
                  )}
                  {head?.goals[g.id]?.state === 'done' && g.status !== 'done' ? (
                    <button
                      type="button"
                      className="rh-link small"
                      title="Remedy thinks this is finished — confirm it"
                      onClick={() => {
                        void patchLifeGoal(g.id, { status: 'done' })
                          .then(refreshBoard)
                          .catch(() => {})
                      }}
                    >
                      Mark complete
                    </button>
                  ) : (
                    <button
                      type="button"
                      className="rh-link small"
                      title="Remedy takes one step on this now, in the background"
                      onClick={() => {
                        void stepGoalNow(g.id).then(refreshHead).catch(() => {})
                      }}
                    >
                      Step now
                    </button>
                  )}
                </div>
              </div>
            ))}

            {goals.length === 0 &&
              EXAMPLE_PLOTS.map((ex) => (
                <button
                  type="button"
                  key={ex.title}
                  className="grove-plot example"
                  onClick={() => void plantGoal(ex.title)}
                  title="Start this — I'll make it a real plot"
                >
                  <div className="kind" aria-hidden>{ex.icon}</div>
                  <h2>
                    {ex.title}
                  </h2>
                  <div className="last">{ex.hint}</div>
                  <span className="livechip">Start here <span aria-hidden>→</span></span>
                </button>
              ))}

            <div className="grove-plot seed">
              <div>
                Something else in mind?
              </div>
              <button
                type="button"
                className="seedbtn"
                onClick={() => {
                  window.dispatchEvent(new Event('remedy:focus-composer'))
                }}
              >
                Tell Remedy <span aria-hidden>→</span>
              </button>
            </div>
          </div>

          <RemedyHead
            part="house"
            overview={head}
            partnerName={partnerName}
            onChanged={refreshHead}
            onOpenChild={(c) => openChild(c)}
            onOpenHead={() => {
              setHomeTab('plots')
              void ensureHomeSession()
            }}
            onOpenSession={openAnySession}
          />
        </div>

        <div
          className={`grove-divider${homeSplit.dragging ? ' active' : ''}`}
          data-testid="grove-divider"
          {...homeSplit.dividerProps}
        >
          <span className="grip" />
        </div>

        <div className="grove-chatpane">
          {plantError && (
            <div className="grove-planterror" role="alert">
              {plantError}
            </div>
          )}
          {micErr ? (
            <div className="grove-planterror" role="alert">
              {micErr}
            </div>
          ) : null}
          <GroveChat
            messages={messages}
            partialText={partialText}
            textBreaks={textBreaks}
            streaming={streaming}
            loading={messagesLoading}
            buildTodos={buildTodos}
            processSteps={processSteps}
            toolProcessMode={toolProcessMode}
            userName={userName}
            partnerName={partnerName}
            serverReady={serverReady}
            placeholder="Tell me anything — a goal, an errand, a receipt, a bug…"
            onSend={sendFromGrove}
            stickNonce={stickNonce}
            onReact={onReact}
            onStop={stop}
            ensureSessionId={ensureHomeSession}
            sessionKey={activeId}
            waitingOnYou={waitingOnYou}
            onSpecialSend={async (t) => {
              if (/^i want to /i.test(t)) {
                return plantGoal(t.replace(/^i want to /i, ''))
              }
              return false
            }}
            micSupported={voice.micSupported}
            recording={voice.recording}
            onMic={() => void handleMic()}
          />
        </div>
        </div>
        )}
        {homeTab === 'alongside' && (
          <div
            className={`grove-stagewrap split${roomSplit.dragging ? ' dragging' : ''}`}
            ref={roomSplit.containerRef}
          >
            <div
              className="grove-stage"
              style={{ height: `${roomSplit.ratio * 100}%`, flex: 'none' }}
            >
              <BrowserSlide />
            </div>
            <div
              className={`grove-divider h${roomSplit.dragging ? ' active' : ''}`}
              {...roomSplit.dividerProps}
            >
              <span className="grip" />
            </div>
            <div className="grove-chatpane room">
              <GroveChat
                messages={messages}
                partialText={partialText}
                textBreaks={textBreaks}
                streaming={streaming}
                loading={messagesLoading}
                buildTodos={buildTodos}
            processSteps={processSteps}
            toolProcessMode={toolProcessMode}
                userName={userName}
                partnerName={partnerName}
                serverReady={serverReady}
                placeholder="Tell me what to do — I’ll drive, you watch."
                onSend={sendFromGrove}
                onStop={stop}
                ensureSessionId={ensureHomeSession}
                sessionKey={activeId}
                waitingOnYou={waitingOnYou}
                stickNonce={stickNonce}
            onReact={onReact}
                onSpecialSend={async (t) => {
                  if (/^i want to /i.test(t)) {
                    return plantGoal(t.replace(/^i want to /i, ''))
                  }
                  return false
                }}
                micSupported={voice.micSupported}
                recording={voice.recording}
                onMic={() => void handleMic()}
              />
            </div>
          </div>
        )}
        {homeTab === 'storyline' && (
          <div className="grove-story" data-testid="grove-home-storyline" ref={storyRef}>
            {moments.length === 0 && !messagesLoading && (
              <div className="grove-story-empty">
                Everything we say and everything I do lands here, in order, in
                plain words.
              </div>
            )}
            {moments.map((mo) => (
              <div key={mo.id} className={`grove-mo ${mo.kind}`}>
                <div className="who">
                  {mo.kind === 'you-said'
                    ? 'You said'
                    : mo.kind === 'remedy-said'
                      ? `${partnerName || 'Remedy'} said`
                      : `${partnerName || 'Remedy'} did`}
                </div>
                <div className="said">{mo.text}</div>
              </div>
            ))}
            {streaming && (
              <div className="grove-mo remedy-said now">
                <div className="who">{t('grove.happeningNow')}</div>
                <div className="said">{partialText || '…'}</div>
              </div>
            )}
          </div>
        )}
        {voice.recording && (
          <div className="grove-sr-live" role="status" aria-live="polite">
            {t('grove.listening')}
          </div>
        )}
        {decisionCard}
      </div>
    )
  }

  // ---------------- child room ----------------
  if (view.kind === 'child') {
    const child = head?.children.find((c) => c.child_id === view.childId)
    return (
      <div className="grove-surface" data-testid="grove-child">
        <div className="grove-topbar">
          <div className="grove-crumb">
            <button type="button" className="seg" onClick={() => setView({ kind: 'home' })}>
              Grove
            </button>
            <span className="sep">▸</span>
            <button type="button" className="seg" onClick={() => setView({ kind: 'home' })}>
              {partnerName || 'Remedy'}
            </button>
            <span className="sep">▸</span>
            <span className="seg here">🌱 {child?.label || 'Side job'}</span>
          </div>
          {modeChips(ensureHomeSession, true)}
          {workspaceLinks}
        </div>
        {child ? (
          <ChildRoom
            key={child.child_id}
            child={child}
            partnerName={partnerName}
            userName={userName}
            toolProcessMode={toolProcessMode === 'off' ? 'medium' : toolProcessMode}
            headMessages={messages}
            headPartial={partialText}
            headStreaming={streaming}
            sendToRemedy={(text) => sendFromGrove(text)}
            onChanged={refreshHead}
          />
        ) : (
          <div className="grove-story-empty">This side job is no longer listed.</div>
        )}
        {decisionCard}
      </div>
    )
  }

  // ---------------- goal room ----------------
  const goal = view.goal
  return (
    <div className="grove-surface" data-testid="grove-room">
      <div className="grove-topbar">
        <div className="grove-crumb">
          <button type="button" className="seg" onClick={() => setView({ kind: 'home' })}>
            Grove
          </button>
          <span className="sep">▸</span>
          <span className="seg here">{goal.title}</span>
          {streaming && <span className="grove-live-dot" title="Remedy is working" />}
        </div>
        <div className="grove-tabs">
          <button
            type="button"
            className={tab === 'alongside' ? 'on' : ''}
            onClick={() => setTab('alongside')}
          >
            {t('grove.alongside')}
          </button>
          <button
            type="button"
            className={tab === 'storyline' ? 'on' : ''}
            onClick={() => setTab('storyline')}
          >
            📖 {t('grove.storyline')}
          </button>
        </div>
        {modeChips(() => ensureGoalSession(goal), true)}
        {workspaceLinks}
      </div>

      <div className="grove-approvals">
        <LifeTaskBanner
          sessionId={activeId}
          onSpeak={(spoken) => {
            void voice.speak(spoken)
          }}
        />
      </div>

      {tab === 'alongside' ? (
        <div
          className={`grove-stagewrap split${roomSplit.dragging ? ' dragging' : ''}`}
          ref={roomSplit.containerRef}
        >
          <div className="grove-stage" style={{ height: `${roomSplit.ratio * 100}%`, flex: 'none' }}>
            <BrowserSlide />
          </div>
          <div
            className={`grove-divider h${roomSplit.dragging ? ' active' : ''}`}
            data-testid="grove-room-divider"
            {...roomSplit.dividerProps}
          >
            <span className="grip" />
          </div>
          <div className="grove-chatpane room">
            {micErr ? (
              <div className="grove-planterror" role="alert">
                {micErr}
              </div>
            ) : null}
            {exchange.you || exchange.remedy || partialText ? null : (
              <div className="grove-room-hint">
                {messagesLoading
                  ? 'Opening this goal’s room…'
                  : 'Say what you’d like to do — I’ll drive, you watch.'}
              </div>
            )}
            <GroveChat
              messages={messages}
              partialText={partialText}
              textBreaks={textBreaks}
              streaming={streaming}
              loading={messagesLoading}
              buildTodos={buildTodos}
            processSteps={processSteps}
            toolProcessMode={toolProcessMode}
              userName={userName}
              partnerName={partnerName}
              serverReady={serverReady}
              placeholder={`Talk inside “${goal.title}” — attach anything…`}
              starters={[
                {
                  label: 'Where are we?',
                  text: 'Catch me up on this goal — where are we, and what’s next?',
                },
                {
                  label: 'Do the next step',
                  text: 'Take the next step on this goal now — I’ll watch.',
                },
                {
                  label: 'Add a note',
                  text: 'A note for this goal: ',
                },
              ]}
              onSend={sendFromGrove}
              stickNonce={stickNonce}
            onReact={onReact}
              onStop={stop}
              ensureSessionId={() => ensureGoalSession(goal)}
              sessionKey={activeId}
              waitingOnYou={waitingOnYou}
              micSupported={voice.micSupported}
              recording={voice.recording}
              onMic={() => void handleMic()}
            />
          </div>
          {voice.recording && (
            <div className="grove-sr-live" role="status" aria-live="polite">
              {t('grove.listening')}
            </div>
          )}
        </div>
      ) : (
        <div className="grove-story" data-testid="grove-storyline" ref={storyRef}>
          {moments.length === 0 && !messagesLoading && (
            <div className="grove-story-empty">
              The story starts when you do — everything we say and everything I
              do in this goal lands here, in order, in plain words.
            </div>
          )}
          {moments.map((mo) => (
            <div key={mo.id} className={`grove-mo ${mo.kind}`}>
              <div className="who">
                {mo.kind === 'you-said'
                  ? 'You said'
                  : mo.kind === 'remedy-said'
                    ? `${partnerName || 'Remedy'} said`
                    : `${partnerName || 'Remedy'} did`}
              </div>
              <div className="said">{mo.text}</div>
            </div>
          ))}
          {streaming && (
            <div className="grove-mo remedy-said now">
              <div className="who">{t('grove.happeningNow')}</div>
              <div className="said">{partialText || '…'}</div>
            </div>
          )}
        </div>
      )}
      {decisionCard}
    </div>
  )
}
