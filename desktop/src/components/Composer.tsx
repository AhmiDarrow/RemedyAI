import {
  useState,
  useRef,
  useId,
  useCallback,
  useEffect,
  useImperativeHandle,
  forwardRef,
} from 'react'
import { searchFiles, listCommands } from '../api/messages'
import type { CommandDefinition } from '../types'
import { revokePreviews, useComposerAttachments } from '../hooks/useComposerAttachments'
import {
  listenNativeFileDrop,
  takePendingFileDrops,
  pickAttachFiles,
  formatBytes,
} from '../api/attachments'
import { isTauri } from '../api/tauri'
import {
  getVisionStatus,
  chatModelSupportsVision,
  type VisionStatus,
} from '../api/vision'
import { IconPaperclip, IconSend, IconStop } from './icons'
import { ImageLightbox } from './ImageLightbox'
import { sessionStashKey, swapSessionStash } from '../utils/sessionStash'
import { useI18n } from '../i18n'

export interface AgentDef {
  name: string
  description: string
}

export type SendAttachment = {
  path: string
  name?: string
  mime?: string
  size?: number
  is_image?: boolean
  is_text?: boolean
}

export type ComposerQueuedItem = {
  id: string
  text: string
  mode: 'after' | 'interrupt' | 'steer'
}

interface ComposerProps {
  onSend: (
    text: string,
    attachments?: SendAttachment[],
    opts?: { mode?: 'after' | 'interrupt' | 'steer' },
  ) => void | boolean | Promise<void | boolean>
  onStop: () => void
  onCommand: (command: string) => void
  streaming: boolean
  disabled: boolean
  sendBlockedReason?: string
  /** Pending prompts while a turn is in flight. */
  queue?: ComposerQueuedItem[]
  onCancelQueued?: (id: string) => void
  onClearQueue?: () => void
  onPromoteQueued?: (id: string) => void
  onUpdateQueued?: (id: string, patch: { text?: string; mode?: 'after' | 'interrupt' | 'steer' }) => void
  planMode?: boolean
  chatMode?: boolean
  /** Shift+Tab cycles Chat → Plan → Build (composer-focused). */
  onTogglePlanMode?: () => void
  agents?: AgentDef[]
  /**
   * Prefill for edit-and-resend. Use a new `key` every time so the same text
   * re-applies, and keep the value until the parent clears it (survives remounts).
   */
  editDraft?: { text: string; key: number } | null
  sessionId?: string | null
  /** When false (Grove up), do not drain OS file drops into this hidden composer. */
  acceptNativeDrops?: boolean
  /** Create a session if needed before upload. */
  ensureSession?: () => Promise<string | null>
  /** Optional preloaded slash commands (falls back to API). */
  slashCommands?: CommandDefinition[]
  /** Current chat provider/model — used for visual-decoder banner. */
  llmProvider?: string
  llmModel?: string
  /** Open Settings (optionally scrolled to vision later). */
  onOpenSettings?: () => void
  /** Browser/WebUI + Grove share this: speak instead of typing. */
  onMic?: () => void | Promise<void>
  micSupported?: boolean
  recording?: boolean
  transcribing?: boolean
  micError?: string
}

/** Imperative API so the image viewer can attach markup to the prompt rail. */
export type ComposerHandle = {
  addFiles: (files: FileList | File[]) => Promise<void>
  focus: () => void
}

type SuggestionItem = {
  label: string
  value: string
  icon: string
  type: 'file' | 'agent' | 'command'
  description?: string
}

const FALLBACK_COMMANDS: CommandDefinition[] = [
  { name: '/help', description: 'List commands', aliases: [], arguments: null },
  { name: '/new', description: 'New session', aliases: [], arguments: null },
  {
    name: '/reset',
    description: 'Full reset this session (stay here — like new chat)',
    aliases: ['/clear'],
    arguments: null,
  },
  { name: '/compact', description: 'Compact conversation', aliases: [], arguments: null },
  { name: '/remember', description: 'Save a memory', aliases: [], arguments: null },
  { name: '/thinking', description: 'Toggle thinking visibility', aliases: [], arguments: null },
  { name: '/export', description: 'Export session as .txt', aliases: [], arguments: null },
  {
    name: '/import-session',
    description: 'Import session from .txt / .md',
    aliases: ['/session-import'],
    arguments: 'path',
  },
]

const PROMPT_HISTORY_KEY = 'remedy.composer.promptHistory'
const PROMPT_HISTORY_MAX = 80
/** Grow with content until this height, then scroll (px). */
const COMPOSER_MAX_HEIGHT = 280
const COMPOSER_MIN_HEIGHT = 44

function resizeComposerTextarea(el: HTMLTextAreaElement | null) {
  if (!el) return
  // Reset so scrollHeight reflects content (not the previous fixed height).
  el.style.height = 'auto'
  el.style.overflowY = 'hidden'
  const next = Math.min(
    Math.max(el.scrollHeight, COMPOSER_MIN_HEIGHT),
    COMPOSER_MAX_HEIGHT,
  )
  el.style.height = `${next}px`
  el.style.overflowY = el.scrollHeight > COMPOSER_MAX_HEIGHT ? 'auto' : 'hidden'
}

function loadPromptHistory(): string[] {
  try {
    const raw = localStorage.getItem(PROMPT_HISTORY_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw) as unknown
    if (!Array.isArray(parsed)) return []
    return parsed.filter((x): x is string => typeof x === 'string' && x.trim().length > 0).slice(0, PROMPT_HISTORY_MAX)
  } catch {
    return []
  }
}

function savePromptHistory(entries: string[]) {
  try {
    localStorage.setItem(PROMPT_HISTORY_KEY, JSON.stringify(entries.slice(0, PROMPT_HISTORY_MAX)))
  } catch {
    /* quota / private mode */
  }
}

export const Composer = forwardRef<ComposerHandle, ComposerProps>(function Composer(
  {
    onSend,
    onStop,
    onCommand,
    streaming,
    disabled,
    sendBlockedReason,
    queue = [],
    onCancelQueued,
    onClearQueue,
    onPromoteQueued,
    onUpdateQueued,
    planMode,
    chatMode,
    onTogglePlanMode,
    agents = [],
    editDraft,
    sessionId,
    acceptNativeDrops = true,
    ensureSession,
    slashCommands: slashCommandsProp,
    llmProvider = '',
    llmModel = '',
    onOpenSettings,
    onMic,
    micSupported = false,
    recording = false,
    transcribing = false,
    micError = '',
  },
  ref,
) {
  const { t } = useI18n()
  const [input, setInput] = useState('')
  const inputRef = useRef('')
  inputRef.current = input
  const inputStashRef = useRef(new Map<string, string>())
  const prevInputKeyRef = useRef(sessionStashKey(sessionId))
  const [previewImage, setPreviewImage] = useState<{ src: string; alt?: string } | null>(
    null,
  )
  const [suggestions, setSuggestions] = useState<SuggestionItem[]>([])
  const [showSuggestions, setShowSuggestions] = useState(false)
  const [visionStatus, setVisionStatus] = useState<VisionStatus | null>(null)
  const [suggestionIdx, setSuggestionIdx] = useState(0)
  const [slashCommands, setSlashCommands] = useState<CommandDefinition[]>(
    slashCommandsProp?.length ? slashCommandsProp : FALLBACK_COMMANDS,
  )

  useEffect(() => {
    if (slashCommandsProp?.length) {
      setSlashCommands(slashCommandsProp)
      return
    }
    let cancelled = false
    // Per chat: its project may bring its own commands.
    listCommands(sessionId)
      .then((r) => {
        if (cancelled) return
        const cmds = r?.commands
        if (Array.isArray(cmds) && cmds.length) setSlashCommands(cmds)
      })
      .catch(() => {
        /* keep fallback */
      })
    return () => {
      cancelled = true
    }
  }, [slashCommandsProp, sessionId])
  /** When set, Enter/send updates this queue item instead of enqueueing a new one. */
  const [editingQueueId, setEditingQueueId] = useState<string | null>(null)

  const carryNoneToRef = useRef<string | null>(null)
  const resolveSession = useCallback(async (): Promise<string | null> => {
    if (sessionId) return sessionId
    if (!ensureSession) return null
    const id = await ensureSession()
    if (id) carryNoneToRef.current = id
    return id
  }, [sessionId, ensureSession])

  // Attachment rail must init before any use of `attachments` / attachmentsRef.
  const {
    attachments,
    dragOver,
    uploading,
    uploadError,
    setUploadError,
    attachNotice,
    setAttachNotice,
    addFiles,
    addNativePayloads,
    removeAttachment,
    clearAttachments,
    detachAttachments,
    restoreAttachments,
    clearDragOver,
    armDragOver,
    dragDepth,
  } = useComposerAttachments({
    ensureSessionId: resolveSession,
    sessionKey: sessionId,
    disabled,
    carryNoneToRef,
  })

  const hasImageAttachments = attachments.some((a) => a.is_image)
  const usingRmb = llmProvider === 'rmb'
  const modelHasVision = usingRmb ? visionStatus?.ready === true : chatModelSupportsVision(llmProvider, llmModel)
  const closePreview = useCallback(() => setPreviewImage(null), [])

  useEffect(() => {
    if (!hasImageAttachments || !usingRmb) return
    let cancelled = false
    void getVisionStatus()
      .then((s) => {
        if (!cancelled) setVisionStatus(s)
      })
      .catch(() => {
        if (!cancelled) setVisionStatus(null)
      })
    return () => {
      cancelled = true
    }
  }, [hasImageAttachments, usingRmb, llmModel])

  const textareaRef = useRef<HTMLTextAreaElement>(null)
  useEffect(() => {
    const field = textareaRef.current
    if (!field) return
    let width = -1
    const observer = new ResizeObserver(([entry]) => {
      if (entry.contentRect.width === width) return
      width = entry.contentRect.width
      resizeComposerTextarea(field)
    })
    observer.observe(field)
    return () => observer.disconnect()
  }, [])

  const attachFromPreview = useCallback(
    async (file: File) => {
      await addFiles([file])
      setPreviewImage(null)
      textareaRef.current?.focus()
    },
    [addFiles],
  )
  const fileInputRef = useRef<HTMLInputElement>(null)
  const attachRailRef = useRef<HTMLDivElement>(null)
  const composerRootRef = useRef<HTMLDivElement>(null)
  const suggestionListId = useId()
  const suggestionGeneration = useRef(0)
  useEffect(() => () => {
    suggestionGeneration.current += 1
    if (suggestTimer.current) clearTimeout(suggestTimer.current)
  }, [sessionId])
  const suggestTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const submittingRef = useRef(false)
  /** Last applied edit key — re-apply when parent issues a new edit, including remount. */
  // The chat a send left from: a send given back after a switch stays out of the new chat.
  const sessionIdRef = useRef(sessionId)
  sessionIdRef.current = sessionId
  const lastEditKeyRef = useRef<number | null>(null)
  /** Shell-style prompt history: newest first in storage; index navigates with ↑/↓. */
  const promptHistoryRef = useRef<string[]>(loadPromptHistory())
  const historyIndexRef = useRef<number>(-1) // -1 = drafting current (not browsing history)
  const draftBeforeHistoryRef = useRef<string>('')

  useEffect(() => {
    const next = sessionStashKey(sessionId)
    const prev = prevInputKeyRef.current
    if (next === prev) return
    const swapped = swapSessionStash(
      inputStashRef.current,
      prev,
      next,
      inputRef.current,
      '',
      carryNoneToRef.current,
    )
    carryNoneToRef.current = null
    prevInputKeyRef.current = swapped.key
    if (swapped.carried) return
    setInput(swapped.value)
    setEditingQueueId(null)
    setShowSuggestions(false)
    setSuggestions([])
    setPreviewImage(null)
    historyIndexRef.current = -1
    draftBeforeHistoryRef.current = ''
  }, [sessionId])

  // Load full original prompt into the bar when the user clicks Edit.
  // Parent keeps editDraft until send/session change so remounts don't blank it.
  useEffect(() => {
    if (!editDraft) return
    if (lastEditKeyRef.current === editDraft.key) return
    lastEditKeyRef.current = editDraft.key
    const text = editDraft.text ?? ''
    setInput(text)
    requestAnimationFrame(() => {
      const el = textareaRef.current
      if (!el) return
      el.focus()
      const len = el.value.length
      el.selectionStart = el.selectionEnd = len
      // Grow textarea to fit the restored prompt.
      el.style.height = 'auto'
      el.style.height = `${Math.min(el.scrollHeight, 200)}px`
    })
  }, [editDraft])

  const detectAtQuery = useCallback((text: string, cursorPos: number) => {
    const before = text.slice(0, cursorPos)
    const match = before.match(/@(\S*)$/)
    return match ? match[1] : null
  }, [])

  /** Slash menu only at start of input (or sole line beginning with /). */
  const detectSlashQuery = useCallback((text: string, cursorPos: number) => {
    const before = text.slice(0, cursorPos)
    if (!before.startsWith('/')) return null
    if (before.includes('\n')) return null
    // Full line is the command draft
    if (before.includes(' ') && !before.endsWith(' ')) {
      // typing arguments — hide menu
      return null
    }
    return before.slice(1) // without leading /
  }, [])

  const handleSuggestionSelect = useCallback(
    (item: SuggestionItem) => {
      suggestionGeneration.current += 1
      if (suggestTimer.current) clearTimeout(suggestTimer.current)
      const cursorPos = textareaRef.current?.selectionStart ?? input.length
      const before = input.slice(0, cursorPos)
      const after = input.slice(cursorPos)
      if (item.type === 'command') {
        setInput(item.value + (item.value.endsWith(' ') ? '' : ' '))
        setShowSuggestions(false)
        textareaRef.current?.focus()
        return
      }
      const atIdx = before.lastIndexOf('@')
      const newInput = before.slice(0, atIdx) + item.value + ' ' + after
      setInput(newInput)
      setShowSuggestions(false)
      textareaRef.current?.focus()
    },
    [input],
  )

  useImperativeHandle(
    ref,
    () => ({
      addFiles,
      focus: () => textareaRef.current?.focus(),
    }),
    [addFiles],
  )

  // Primary: poll Rust pending queue. Secondary: events only for drag highlight.
  // (Previously poll + event + path fallback all added the same file → 3 chips.)
  useEffect(() => {
    if (!acceptNativeDrops) return
    let cancelled = false
    let unlisten: (() => void) | undefined
    let inFlight = false

    const drainPending = async () => {
      // Drain even while streaming so drops are not stuck until the turn ends.
      if (cancelled || disabled || inFlight) return
      inFlight = true
      try {
        const pending = await takePendingFileDrops()
        if (!cancelled && pending.length > 0) {
          clearDragOver()
          await addNativePayloads(pending)
        }
      } catch (e: unknown) {
        if (!cancelled && isTauri()) {
          console.warn('[remedy] take_pending_file_drops failed', e)
        }
      } finally {
        inFlight = false
      }
    }

    const pollId = window.setInterval(() => {
      void drainPending()
    }, 200)

    // Ready event carries payloads (deduped in addNativePayloads). Also drain poll queue.
    void listenNativeFileDrop(
      (payloads) => {
        clearDragOver()
        if (payloads?.length) {
          void addNativePayloads(payloads)
        } else {
          void drainPending()
        }
      },
      (phase) => {
        if (phase === 'enter' || phase === 'over') armDragOver()
        if (phase === 'leave') clearDragOver()
      },
      (msg) => {
        setUploadError(msg)
        clearDragOver()
      },
      // Path fallback: read via Rust if only paths were emitted (older path).
      (paths) => {
        if (!paths.length) return
        void (async () => {
          try {
            const { readDroppedFilePaths } = await import('../api/attachments')
            const payloads = await readDroppedFilePaths(paths)
            if (payloads.length) await addNativePayloads(payloads)
          } catch (e: unknown) {
            setUploadError(e instanceof Error ? e.message : 'Failed to read dropped files')
          }
        })()
      },
    ).then((fn) => {
      if (!cancelled) unlisten = fn
      else fn()
    })

    void drainPending()

    return () => {
      cancelled = true
      window.clearInterval(pollId)
      unlisten?.()
      clearDragOver()
    }
  }, [acceptNativeDrops, addNativePayloads, disabled, clearDragOver, armDragOver])

  // Global drag/drop end — WebView often never fires dragleave on the composer.
  useEffect(() => {
    const end = () => clearDragOver()
    window.addEventListener('dragend', end, true)
    window.addEventListener('drop', end, true)
    window.addEventListener('blur', end)
    document.addEventListener('visibilitychange', end)
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') clearDragOver()
    }
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('dragend', end, true)
      window.removeEventListener('drop', end, true)
      window.removeEventListener('blur', end)
      document.removeEventListener('visibilitychange', end)
      window.removeEventListener('keydown', onKey)
    }
  }, [clearDragOver])

  // Turn finished: never leave the drop chrome stuck over the idle composer.
  useEffect(() => {
    if (!streaming) clearDragOver()
  }, [streaming, clearDragOver])

  // If the queued item being edited was cancelled externally, drop edit mode.
  useEffect(() => {
    if (!editingQueueId) return
    if (!queue.some((q) => q.id === editingQueueId)) {
      setEditingQueueId(null)
    }
  }, [queue, editingQueueId])


  const applyHistoryEntry = useCallback((text: string) => {
    setInput(text)
    requestAnimationFrame(() => {
      const el = textareaRef.current
      if (!el) return
      resizeComposerTextarea(el)
      // Cursor at end so user can edit / send immediately
      const len = el.value.length
      el.selectionStart = el.selectionEnd = len
    })
  }, [])

  // Auto-grow (wrap) then scroll once max height is hit.
  useEffect(() => {
    resizeComposerTextarea(textareaRef.current)
  }, [input])

  const pushPromptHistory = useCallback((text: string) => {
    const t = text.trim()
    if (!t) return
    const prev = promptHistoryRef.current
    // Dedupe consecutive duplicates; move match to front
    const next = [t, ...prev.filter((x) => x !== t)].slice(0, PROMPT_HISTORY_MAX)
    promptHistoryRef.current = next
    savePromptHistory(next)
    historyIndexRef.current = -1
    draftBeforeHistoryRef.current = ''
  }, [])

  const handleSubmit = useCallback(
    (mode: 'after' | 'interrupt' | 'steer' = 'steer') => {
      suggestionGeneration.current += 1
      if (suggestTimer.current) clearTimeout(suggestTimer.current)
      setShowSuggestions(false)
      const text = input.trim()
      if ((!text && attachments.length === 0) || disabled || uploading || sendBlockedReason) return
      // Commands still require a quiet moment (no concurrent turn side-effects).
      if (text.startsWith('/') && attachments.length === 0 && streaming) return
      if (submittingRef.current) return
      submittingRef.current = true
      try {
        // Mid-turn queue edit: save text back onto the existing queued item.
        if (editingQueueId && onUpdateQueued) {
          if (!text) return
          pushPromptHistory(text)
          onUpdateQueued(editingQueueId, { text })
          setEditingQueueId(null)
          setInput('')
          historyIndexRef.current = -1
          draftBeforeHistoryRef.current = ''
          setUploadError('')
          setAttachNotice('')
          return
        }
        if (text) pushPromptHistory(text)
        if (text.startsWith('/') && attachments.length === 0) {
          onCommand(text)
        } else {
          const payload = attachments.map((a) => ({
            path: a.path,
            name: a.name,
            mime: a.mime,
            size: a.size,
            is_image: a.is_image,
            is_text: a.is_text,
          }))
          // Streaming: steer the live turn by default; after / interrupt stay explicit.
          const sentFrom = sessionId
          const sentFiles = detachAttachments()
          const result = onSend(text, payload.length ? payload : undefined, streaming ? { mode } : undefined)
          // A send that did not go (Cancel on "run another turn?", no chat to
          // send to) gives the box its text and files back.
          void Promise.resolve(result).then((sent) => {
            if (sent !== false) {
              revokePreviews(sentFiles)
              return
            }
            if (sessionIdRef.current !== sentFrom) return
            setInput((cur) => (cur.trim() ? cur : text))
            restoreAttachments(sentFiles)
          })
        }
        setInput('')
        inputStashRef.current.delete(sessionStashKey(sessionId))
        setEditingQueueId(null)
        historyIndexRef.current = -1
        draftBeforeHistoryRef.current = ''
        clearAttachments()
      } finally {
        requestAnimationFrame(() => {
          submittingRef.current = false
        })
      }
    },
    [
      input,
      attachments,
      onSend,
      onCommand,
      streaming,
      disabled,
      sendBlockedReason,
      uploading,
      pushPromptHistory,
      editingQueueId,
      onUpdateQueued,
      sessionId,
      clearAttachments,
    ],
  )

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.nativeEvent.isComposing || e.keyCode === 229) return
      if (showSuggestions) {
        if (e.key === 'ArrowDown') {
          e.preventDefault()
          setSuggestionIdx((i) => (i + 1) % suggestions.length)
          return
        }
        if (e.key === 'ArrowUp') {
          e.preventDefault()
          setSuggestionIdx((i) => (i - 1 + suggestions.length) % suggestions.length)
          return
        }
        if (e.key === 'Enter' && !e.shiftKey) {
          e.preventDefault()
          if (suggestions[suggestionIdx]) {
            handleSuggestionSelect(suggestions[suggestionIdx])
          }
          return
        }
        if (e.key === 'Escape') {
          e.preventDefault()
          setShowSuggestions(false)
          return
        }
      }

      // Prompt history (shell-style): ↑ previous, ↓ next — when not in multi-line mid-edit
      const el = textareaRef.current
      const hist = promptHistoryRef.current
      if (el && hist.length > 0 && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
        const atStart = el.selectionStart === 0 && el.selectionEnd === 0
        const atEnd = el.selectionStart === el.value.length && el.selectionEnd === el.value.length
        const empty = el.value.length === 0
        const singleLine = !el.value.includes('\n')

        if (e.key === 'ArrowUp' && (empty || (atStart && singleLine) || (atStart && historyIndexRef.current >= 0))) {
          e.preventDefault()
          if (historyIndexRef.current === -1) {
            draftBeforeHistoryRef.current = input
          }
          const nextIdx = Math.min(historyIndexRef.current + 1, hist.length - 1)
          historyIndexRef.current = nextIdx
          applyHistoryEntry(hist[nextIdx] ?? '')
          return
        }
        if (e.key === 'ArrowDown' && historyIndexRef.current >= 0 && (atEnd || singleLine || empty)) {
          e.preventDefault()
          const nextIdx = historyIndexRef.current - 1
          if (nextIdx < 0) {
            historyIndexRef.current = -1
            applyHistoryEntry(draftBeforeHistoryRef.current)
            draftBeforeHistoryRef.current = ''
          } else {
            historyIndexRef.current = nextIdx
            applyHistoryEntry(hist[nextIdx] ?? '')
          }
          return
        }
      }

      // Shift+Tab Plan/Build is handled globally (hotkeys.ts) with allowInInput so
      // we don't double-toggle. Still preventDefault so focus doesn't leave composer.
      if (e.key === 'Tab' && e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
        e.preventDefault()
        // Prefer parent toggle if global listener didn't run (edge focus cases).
        if (onTogglePlanMode && e.nativeEvent.isTrusted) {
          // stopPropagation so window handler doesn't flip twice
          e.stopPropagation()
          onTogglePlanMode()
        }
        return
      }

      if (e.key === 'Enter' && !e.shiftKey) {
        e.preventDefault()
        // Ctrl/Cmd+Enter while streaming → interrupt; Alt+Enter → queue after;
        // plain Enter → steer the live turn.
        if (streaming && (e.ctrlKey || e.metaKey)) {
          handleSubmit('interrupt')
        } else if (streaming && e.altKey) {
          handleSubmit('after')
        } else {
          handleSubmit('steer')
        }
      }
    },
    [
      showSuggestions,
      suggestions,
      suggestionIdx,
      handleSuggestionSelect,
      handleSubmit,
      input,
      applyHistoryEntry,
      onTogglePlanMode,
      streaming,
    ],
  )

  const handleChange = useCallback(
    (text: string) => {
      const generation = ++suggestionGeneration.current
      if (suggestTimer.current) clearTimeout(suggestTimer.current)
      setInput(text)
      // User typed while browsing history → leave history mode; draft becomes current
      if (historyIndexRef.current >= 0) {
        historyIndexRef.current = -1
        draftBeforeHistoryRef.current = ''
      }
      const cursorPos = textareaRef.current?.selectionStart ?? text.length
      const slashQ = detectSlashQuery(text, cursorPos)
      if (slashQ !== null) {
        clearTimeout(suggestTimer.current ?? undefined)
        const ql = slashQ.toLowerCase()
        const items: SuggestionItem[] = slashCommands
          .filter((c) => {
            const name = (c.name || '').replace(/^\//, '').toLowerCase()
            const full = (c.name || '').toLowerCase()
            return !ql || name.startsWith(ql) || full.includes(ql) || (c.description || '').toLowerCase().includes(ql)
          })
          .slice(0, 10)
          .map((c) => {
            const name = c.name.startsWith('/') ? c.name : `/${c.name}`
            return {
              label: name,
              value: name,
              icon: '/',
              type: 'command' as const,
              description: c.description || '',
            }
          })
        if (items.length) {
          setSuggestions(items)
          setSuggestionIdx(0)
          setShowSuggestions(true)
        } else {
          setShowSuggestions(false)
        }
        return
      }

      const q = detectAtQuery(text, cursorPos)

      if (q !== null && q.length >= 1) {
        clearTimeout(suggestTimer.current ?? undefined)
        suggestTimer.current = setTimeout(async () => {
          const items: SuggestionItem[] = []

          const matchedAgents = agents
            .filter((a) => a.name.toLowerCase().includes(q.toLowerCase()))
            .slice(0, 4)
            .map((a) => ({
              label: a.name,
              value: `@${a.name}`,
              icon: '@',
              type: 'agent' as const,
            }))
          items.push(...matchedAgents)

          if (q.length >= 2) {
            try {
              const r = await searchFiles(q)
              for (const f of r.results.slice(0, 6)) {
                items.push({
                  label: f.name,
                  value: f.path,
                  icon: f.is_dir ? '\u25B6' : '\u25CF',
                  type: 'file' as const,
                })
              }
            } catch {
              // ignore
            }
          }

          if (generation !== suggestionGeneration.current) return
          if (items.length > 0) {
            setSuggestions(items)
            setSuggestionIdx(0)
            setShowSuggestions(true)
          } else {
            setShowSuggestions(false)
          }
        }, 120)
      } else {
        setShowSuggestions(false)
      }
    },
    [agents, detectAtQuery, detectSlashQuery, slashCommands],
  )

  const onDragEnter = useCallback(
    (e: React.DragEvent) => {
      e.preventDefault()
      e.stopPropagation()
      dragDepth.current += 1
      if (e.dataTransfer.types.includes('Files')) armDragOver()
    },
    [armDragOver],
  )

  const onDragLeave = useCallback(
    (e: React.DragEvent) => {
      e.preventDefault()
      e.stopPropagation()
      // relatedTarget null or outside root → full clear (depth counter often desyncs).
      const root = composerRootRef.current
      const related = e.relatedTarget as Node | null
      if (!root || !related || !root.contains(related)) {
        clearDragOver()
        return
      }
      dragDepth.current = Math.max(0, dragDepth.current - 1)
      if (dragDepth.current === 0) clearDragOver()
    },
    [clearDragOver],
  )

  const onDragOver = useCallback(
    (e: React.DragEvent) => {
      e.preventDefault()
      e.stopPropagation()
      if (e.dataTransfer.types.includes('Files')) {
        e.dataTransfer.dropEffect = 'copy'
        armDragOver()
      }
    },
    [armDragOver],
  )

  const onDrop = useCallback(
    (e: React.DragEvent) => {
      e.preventDefault()
      e.stopPropagation()
      clearDragOver()
      // HTML5 FileList — works in browser; often empty in Tauri/WebView2 for OS drops.
      if (e.dataTransfer.files?.length) {
        void addFiles(e.dataTransfer.files)
        return
      }
      // Some WebViews put path-like items in items / types only — native handler covers OS.
    },
    [addFiles, clearDragOver],
  )

  const onPaste = useCallback(
    (e: React.ClipboardEvent) => {
      const items = e.clipboardData?.items
      if (!items) return
      const files: File[] = []
      for (const item of Array.from(items)) {
        if (item.kind === 'file') {
          const f = item.getAsFile()
          if (f) files.push(f)
        }
      }
      if (files.length) {
        e.preventDefault()
        void addFiles(files)
      }
    },
    [addFiles],
  )

  // When a turn starts/ends, return focus to the composer — but never steal it
  // from Skills library search, settings fields, or other panel inputs.
  useEffect(() => {
    const el = textareaRef.current
    if (!el) return
    const active = document.activeElement as HTMLElement | null
    if (active && active !== el) {
      const tag = (active.tagName || '').toUpperCase()
      if (
        tag === 'INPUT'
        || tag === 'TEXTAREA'
        || tag === 'SELECT'
        || active.isContentEditable
      ) {
        return
      }
      if (
        active.closest(
          '[role="complementary"], [role="dialog"], [data-keep-focus], .cm-editor',
        )
      ) {
        return
      }
    }
    el.focus({ preventScroll: true })
  }, [streaming])

  const canSend =
    !disabled &&
    !sendBlockedReason &&
    !uploading &&
    (Boolean(input.trim()) || attachments.length > 0) &&
    // Slash commands still wait until the current turn ends.
    !(streaming && input.trim().startsWith('/'))

  return (
    <div
      ref={composerRootRef}
      className="composer-root flex flex-col relative"
      onDragEnter={onDragEnter}
      onDragLeave={onDragLeave}
      onDragOver={onDragOver}
      onDrop={onDrop}
    >
      {queue.length > 0 && (
        <div
          className="mb-2 rounded-lg border px-2 py-1.5 space-y-1"
          style={{
            borderColor: 'var(--border)',
            background: 'var(--bg-primary)',
          }}
        >
          <div className="flex items-center justify-between gap-2">
            <span
              className="text-[10px] font-semibold uppercase tracking-wide"
              style={{ color: 'var(--text-muted)' }}
            >
              Queue · {queue.length}
              {sessionId ? ' · this chat' : ''}
            </span>
            {onClearQueue && (
              <button
                type="button"
                className="text-[10px] px-1.5 py-0.5 rounded"
                style={{ color: 'var(--error)' }}
                onClick={() => onClearQueue()}
              >
                Clear all
              </button>
            )}
          </div>
          {queue.map((q, idx) => (
            <div
              key={q.id}
              className="flex items-start gap-1.5 text-xs rounded px-1.5 py-1"
              style={{ background: 'var(--bg-secondary)' }}
            >
              <span style={{ color: 'var(--text-muted)' }} className="shrink-0 pt-0.5">
                {idx + 1}.
              </span>
              <div className="flex-1 min-w-0">
                <div className="truncate" style={{ color: 'var(--text-primary)' }} title={q.text}>
                  {q.text || '(attachments)'}
                </div>
                <div className="flex flex-wrap gap-1 mt-0.5">
                  <button
                    type="button"
                    className="px-1.5 py-0.5 rounded text-[10px]"
                    style={{
                      background:
                        editingQueueId === q.id ? 'var(--accent)' : 'var(--bg-tertiary)',
                      color: editingQueueId === q.id ? 'var(--accent-foreground)' : 'var(--text-secondary)',
                    }}
                    title="Edit this queued message in the composer"
                    onClick={() => {
                      setInput(q.text || '')
                      setEditingQueueId(q.id)
                      requestAnimationFrame(() => {
                        const el = textareaRef.current
                        if (!el) return
                        el.focus()
                        resizeComposerTextarea(el)
                        const len = el.value.length
                        el.selectionStart = el.selectionEnd = len
                      })
                    }}
                  >
                    Edit
                  </button>
                  <button
                    type="button"
                    className="px-1.5 py-0.5 rounded text-[10px]"
                    style={{
                      background:
                        q.mode === 'after' ? 'var(--accent)' : 'var(--bg-tertiary)',
                      color: q.mode === 'after' ? 'var(--accent-foreground)' : 'var(--text-secondary)',
                    }}
                    title="Send after current turn finishes"
                    onClick={() => onUpdateQueued?.(q.id, { mode: 'after' })}
                  >
                    After
                  </button>
                  <button
                    type="button"
                    className="px-1.5 py-0.5 rounded text-[10px]"
                    style={{
                      background:
                        q.mode === 'interrupt' ? 'var(--warning)' : 'var(--bg-tertiary)',
                      color: q.mode === 'interrupt' ? '#111' : 'var(--text-secondary)',
                    }}
                    title="Interrupt current turn and send now"
                    onClick={() => onPromoteQueued?.(q.id)}
                  >
                    Interrupt
                  </button>
                  <button
                    type="button"
                    className="px-1.5 py-0.5 rounded text-[10px]"
                    style={{ color: 'var(--error)' }}
                    onClick={() => {
                      if (editingQueueId === q.id) setEditingQueueId(null)
                      onCancelQueued?.(q.id)
                    }}
                  >
                    Cancel
                  </button>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}

      {dragOver && (
        <div
          className="absolute inset-2 z-20 rounded-lg flex flex-col items-center justify-center gap-2"
          style={{
            border: '2px dashed var(--accent)',
            background: 'color-mix(in srgb, var(--accent) 12%, transparent)',
            color: 'var(--accent)',
            pointerEvents: 'auto',
          }}
          onDragEnter={(e) => {
            e.preventDefault()
            e.stopPropagation()
            armDragOver()
          }}
          onDragOver={(e) => {
            e.preventDefault()
            e.stopPropagation()
            armDragOver()
          }}
          onDragLeave={(e) => {
            e.preventDefault()
            e.stopPropagation()
            clearDragOver()
          }}
          onDrop={(e) => {
            e.preventDefault()
            e.stopPropagation()
            clearDragOver()
            if (e.dataTransfer.files?.length) void addFiles(e.dataTransfer.files)
          }}
          onClick={() => clearDragOver()}
          title="Click or press Esc to dismiss"
        >
          <div className="text-sm font-medium pointer-events-none">
            Drop files or images to attach
          </div>
          <div className="text-[10px] pointer-events-none" style={{ color: 'var(--text-muted)' }}>
            Esc or click to cancel
          </div>
        </div>
      )}

      {hasImageAttachments && !modelHasVision && (
        <div
          className="mb-2 px-2.5 py-1.5 rounded-md text-[11px] leading-snug flex items-start justify-between gap-2"
          style={{
            background: 'color-mix(in srgb, var(--accent) 10%, var(--bg-primary))',
            border: '1px solid var(--border)',
            color: 'var(--text-secondary)',
          }}
        >
          <div>This model may not see images. For exact text, attach the source file or paste the text.</div>
          {onOpenSettings ? (
            <button
              type="button"
              className="shrink-0 px-2 py-0.5 rounded text-[10px] font-medium"
              style={{ background: 'var(--accent)', color: 'var(--accent-foreground)' }}
              onClick={() => onOpenSettings()}
            >
              Settings
            </button>
          ) : null}
        </div>
      )}

      {sendBlockedReason && <p role="status" className="px-3 py-1 text-xs" style={{ color: 'var(--text-secondary)' }}>{sendBlockedReason}</p>}
      {suggestions.length > 0 && showSuggestions && (
        <div
          id={suggestionListId}
          role="listbox"
          aria-label="Message suggestions"
          className="mb-1 rounded-md border text-xs max-h-40 overflow-y-auto"
          style={{
            background: 'var(--bg-primary)',
            borderColor: 'var(--border)',
          }}
        >
          {suggestions.map((s, i) => (
            <button
              key={`${s.type}-${s.value}`}
              id={`${suggestionListId}-${i}`}
              type="button"
              role="option"
              aria-selected={i === suggestionIdx}
              className="flex items-center gap-2 w-full text-left px-3 py-1.5"
              style={{
                background: i === suggestionIdx ? 'var(--bg-tertiary)' : 'transparent',
                color: 'var(--text-primary)',
              }}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => handleSuggestionSelect(s)}
            >
              <span
                style={{
                  color:
                    s.type === 'agent' || s.type === 'command'
                      ? 'var(--accent)'
                      : 'var(--text-muted)',
                  width: 16,
                  textAlign: 'center',
                }}
              >
                {s.icon}
              </span>
              <span className="truncate min-w-0">
                {s.label}
                {s.description ? (
                  <span className="ml-1.5" style={{ color: 'var(--text-muted)' }}>
                    {s.description}
                  </span>
                ) : null}
              </span>
              <span className="ml-auto text-[0.65rem] flex-shrink-0" style={{ color: 'var(--text-muted)' }}>
                {s.type}
              </span>
            </button>
          ))}
        </div>
      )}

      {/* Same attachment rail for 📎 pick, paste, and drag-drop */}
      {(attachments.length > 0 || uploading || attachNotice) && (
        <div
          ref={attachRailRef}
          className="mb-2 rounded-lg px-3 py-2"
          style={{
            background: 'var(--bg-primary)',
            border: `1px solid ${attachments.length ? 'var(--accent)' : 'var(--border)'}`,
          }}
        >
          <div className="flex items-center justify-between gap-2 mb-2">
            <div className="text-xs font-semibold" style={{ color: 'var(--text-primary)' }}>
              {uploading && !attachments.length
                ? 'Attaching…'
                : `Attached to this message (${attachments.length})`}
            </div>
            {attachments.length > 0 && (
              <button
                type="button"
                className="text-[0.65rem] px-1.5 py-0.5 rounded"
                style={{ color: 'var(--text-muted)' }}
                onClick={() => {
                  clearAttachments()
                }}
              >
                Clear all
              </button>
            )}
          </div>
          {attachNotice && (
            <div className="text-xs mb-2 font-medium" style={{ color: 'var(--accent)' }}>
              {attachNotice}
            </div>
          )}
          {uploading && (
            <div className="text-xs mb-2" style={{ color: 'var(--text-muted)' }}>
              Uploading file(s)…
            </div>
          )}
          <div className="flex flex-wrap gap-2">
            {attachments.map((a, i) => (
              <div
                key={`${a.path}-${i}`}
                className="flex items-center gap-2 rounded-md px-2 py-1.5 text-xs max-w-[240px]"
                style={{
                  background: 'var(--bg-secondary)',
                  border: '1px solid var(--border)',
                  color: 'var(--text-secondary)',
                }}
                title={a.path}
              >
                {a.previewUrl ? (
                  <button
                    type="button"
                    className="p-0 border-0 bg-transparent cursor-zoom-in flex-shrink-0"
                    title="Open image viewer / markup"
                    onClick={() =>
                      setPreviewImage({ src: a.previewUrl!, alt: a.name })
                    }
                  >
                    <img
                      src={a.previewUrl}
                      alt={a.name}
                      className="w-10 h-10 rounded object-cover"
                    />
                  </button>
                ) : (
                  <span
                    className="w-10 h-10 rounded flex items-center justify-center flex-shrink-0 text-base"
                    style={{ background: 'var(--bg-tertiary)' }}
                  >
                    {a.is_text ? '📄' : '📎'}
                  </span>
                )}
                <div className="min-w-0 flex-1">
                  <div className="truncate font-medium" style={{ color: 'var(--text-primary)' }}>
                    {a.name}
                  </div>
                  <div className="truncate" style={{ color: 'var(--text-muted)' }}>
                    {formatBytes(a.size)}
                    {a.mime ? ` · ${a.mime.split('/').pop()}` : ''}
                  </div>
                </div>
                <button
                  type="button"
                  className="ml-0.5 px-1.5 py-0.5 rounded text-sm font-bold"
                  style={{ color: 'var(--error)' }}
                  title="Remove attachment"
                  aria-label={`Remove ${a.name}`}
                  onClick={() => removeAttachment(i)}
                >
                  ×
                </button>
              </div>
            ))}
          </div>
        </div>
      )}

      {micError && (
        <div
          className="mb-2 px-2 py-1.5 rounded text-xs"
          role="alert"
          style={{
            color: 'var(--error)',
            background: 'var(--error-bg, rgba(239,68,68,0.08))',
            border: '1px solid var(--error)',
          }}
        >
          {micError}
        </div>
      )}

      {uploadError && (
        <div
          className="mb-2 px-2 py-1.5 rounded text-xs"
          style={{
            color: 'var(--error)',
            background: 'var(--error-bg, rgba(239,68,68,0.08))',
            border: '1px solid var(--error)',
          }}
        >
          {uploadError}
        </div>
      )}

      {editingQueueId && (
        <div
          className="mb-2 flex items-center justify-between gap-2 px-2 py-1 rounded-md text-[11px]"
          style={{
            background: 'color-mix(in srgb, var(--accent) 12%, var(--bg-primary))',
            border: '1px solid var(--border)',
            color: 'var(--text-secondary)',
          }}
        >
          <span>
            <strong style={{ color: 'var(--accent)' }}>Editing queue</strong>
            {' · '}Enter saves changes to the queued message
          </span>
          <button
            type="button"
            className="px-1.5 py-0.5 rounded text-[10px]"
            style={{ color: 'var(--error)' }}
            onClick={() => {
              setEditingQueueId(null)
              setInput('')
            }}
          >
            Discard edit
          </button>
        </div>
      )}

      <div
        className="composer-shell"
        data-drag={dragOver ? '1' : undefined}
        data-attach={attachments.length ? '1' : undefined}
        style={
          dragOver || attachments.length
            ? { borderColor: 'color-mix(in srgb, var(--accent) 55%, var(--border))' }
            : undefined
        }
      >
      <div className="composer-controls flex items-end gap-2">
        <input
          ref={fileInputRef}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => {
            if (e.target.files?.length) void addFiles(e.target.files)
            e.target.value = ''
          }}
        />
        <button
          type="button"
          title={
            streaming
              ? 'Attach files (will send with your next / queued message)'
              : 'Attach files'
          }
          aria-label="Attach files"
          disabled={disabled || uploading}
          onClick={() => {
            if (disabled || uploading) return
            void (async () => {
              // Desktop: try native rfd first (same idea as session import).
              // Sync command — earlier async+main-thread version deadlocked ("nothing happens").
              if (isTauri()) {
                try {
                  setUploadError('')
                  const payloads = await pickAttachFiles()
                  if (payloads.length) {
                    await addNativePayloads(payloads)
                    return
                  }
                  // Empty = cancelled — stop (do not open a second dialog).
                  return
                } catch (e: unknown) {
                  console.warn('[remedy] native attach picker failed, HTML fallback', e)
                  setUploadError(
                    e instanceof Error
                      ? `${e.message} — using browser file picker`
                      : 'Native picker failed — using browser file picker',
                  )
                }
              }
              // Proven path since 0.10: HTML file input (works when WebView allows it).
              fileInputRef.current?.click()
            })()
          }}
          className="relative flex items-center justify-center rounded-xl flex-shrink-0"
          style={{
            width: 38,
            height: 38,
            background: attachments.length
              ? 'var(--accent)'
              : 'color-mix(in srgb, var(--bg-tertiary) 80%, transparent)',
            border: '1px solid color-mix(in srgb, var(--border) 80%, transparent)',
            color: attachments.length ? 'var(--accent-foreground)' : 'var(--text-secondary)',
            opacity: disabled || uploading ? 0.5 : 1,
          }}
        >
          <IconPaperclip size={16} />
          {attachments.length > 0 && (
            <span
              className="absolute -top-1.5 -right-1.5 min-w-[16px] h-4 px-1 rounded-full text-[0.6rem] font-bold flex items-center justify-center"
              style={{ background: 'var(--bg-primary)', color: 'var(--accent)', border: '1px solid var(--accent)' }}
            >
              {attachments.length}
            </span>
          )}
        </button>

        <textarea
          ref={textareaRef}
          value={input}
          onChange={(e) => handleChange(e.target.value)}
          aria-label="Message Remedy"
          aria-controls={showSuggestions ? suggestionListId : undefined}
          aria-activedescendant={showSuggestions ? `${suggestionListId}-${suggestionIdx}` : undefined}
          onKeyDown={handleKeyDown}
          onPaste={onPaste}
          placeholder={
            editingQueueId
              ? t('composer.placeholderEditQueue')
              : chatMode
                ? t('composer.placeholderChat')
                : planMode
                ? t('composer.placeholderPlan')
                : streaming
                  ? t('composer.placeholderQueue')
                  : recording
                    ? t('composer.placeholderListening')
                    : transcribing
                      ? t('composer.placeholderHearing')
                      : attachments.length
                    ? t('composer.placeholderFiles')
                    : t('composer.placeholder')
          }
          disabled={disabled}
          title={
            streaming
              ? 'Enter steers the live turn. Ctrl+Enter interrupts. Alt+Enter queues after.'
              : chatMode
                ? 'Chat: conversation. Shift+Tab for Plan.'
                : planMode
                ? 'Plan: outline first. Shift+Tab for Build.'
                : 'Build: work when you ask. Shift+Tab for Chat.'
          }
          rows={1}
          className="composer-input flex-1 resize-none text-sm outline-none"
          style={{
            minHeight: COMPOSER_MIN_HEIGHT,
            maxHeight: COMPOSER_MAX_HEIGHT,
            overflowY: 'hidden',
            wordBreak: 'break-word',
            whiteSpace: 'pre-wrap',
          }}
        />

        {micSupported && onMic ? (
          <button
            type="button"
            onClick={() => void onMic()}
            disabled={disabled || transcribing}
            title={recording ? 'Stop and send what you said' : 'Speak instead of typing'}
            aria-pressed={recording}
            aria-label={recording ? 'Stop and send what you said' : 'Speak instead of typing'}
            className="flex items-center justify-center rounded-xl flex-shrink-0"
            style={{
              width: 38,
              height: 38,
              background: recording
                ? '#a33c2f'
                : 'color-mix(in srgb, var(--bg-tertiary) 80%, transparent)',
              border: '1px solid var(--border)',
              color: recording ? 'var(--error-foreground)' : 'var(--text-secondary)',
              opacity: disabled || transcribing ? 0.5 : 1,
            }}
          >
            🎙
          </button>
        ) : null}

        <button
          type="button"
          onClick={() => handleSubmit('steer')}
          onContextMenu={(e) => {
            if (!streaming || !canSend) return
            e.preventDefault()
            handleSubmit('interrupt')
          }}
          disabled={!canSend}
          title={
            uploading
              ? 'Uploading…'
              : editingQueueId
                ? 'Save edited text to the queue'
                : streaming
                  ? 'Steer the live turn (right-click or Ctrl+Enter interrupts, Alt+Enter queues)'
                  : 'Send'
          }
          aria-label={
            streaming ? 'Steer the live turn' : 'Send'
          }
          className="flex items-center justify-center rounded-xl flex-shrink-0 transition-colors"
          style={{
            width: 40,
            height: 40,
            background: !canSend ? 'var(--bg-tertiary)' : 'var(--accent)',
            color: !canSend ? 'var(--text-muted)' : 'var(--accent-foreground)',
            cursor: !canSend ? 'not-allowed' : 'pointer',
            border: '1px solid var(--border)',
          }}
        >
          <IconSend size={16} />
        </button>
        {streaming ? (
        <button
          type="button"
          onClick={onStop}
          title="Stop generation"
          aria-label="Stop"
          className="flex items-center justify-center rounded-xl flex-shrink-0 transition-colors"
          style={{
            width: 40,
            height: 40,
            background: 'var(--error)',
            color: 'var(--error-foreground)',
            border: 'none',
            cursor: 'pointer',
          }}
        >
          <IconStop size={14} />
        </button>
        ) : null}
      </div>
      <div className="composer-hint-row">
        <span className="truncate min-w-0">
          {chatMode
            ? t('composer.hintChat')
            : planMode
            ? t('composer.hintPlan')
            : streaming
              ? t('composer.hintQueue')
              : t('composer.hintSend')}
        </span>
        {chatMode ? (
          <span style={{ color: 'var(--accent)', fontWeight: 600 }}>{t('bar.chat')}</span>
        ) : planMode ? (
          <span style={{ color: 'var(--accent)', fontWeight: 600 }}>{t('bar.plan')}</span>
        ) : streaming ? (
          <span style={{ color: 'var(--accent)', fontWeight: 600 }}>{t('composer.streaming')}</span>
        ) : null}
      </div>
      </div>

      <ImageLightbox
        src={previewImage?.src ?? null}
        alt={previewImage?.alt}
        onClose={closePreview}
        onAttachMarkup={attachFromPreview}
      />
    </div>
  )
})
