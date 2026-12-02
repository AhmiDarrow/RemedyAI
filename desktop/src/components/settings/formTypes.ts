/** Shared props for Settings form sections. */
import type { Dispatch, SetStateAction } from 'react'
import type { Settings, MessengerInfo, AdvancedKnobSchema } from '../../api/settings'
import type { VisionStatus } from '../../api/vision'
import type { RmbStatus } from '../../api/rmb'
import type { XaiAuthStatus } from '../../api/auth'
import type { ProviderInfo, ConnectedProvider } from '../../api/providers'
import type { ThemeId } from '../../themes'
import type { UpdateInfo } from '../../api/updates'
import type { ModelInfo } from '../../App'
import type { Density, FontScale } from '../../utils/chatPrefs'
import type { SettingsMode } from '../../utils/settingsMode'
import type { ToolProcessMode } from '../../utils/toolLabels'
import type { SettingsSectionId } from '../../utils/settingsSearch'
import type { MessengerDraftMap } from '../../utils/messengerDrafts'
import type { AssistantDraft, AssistantStatus } from './AssistantSection'

export interface SettingsFormProps {
  sectionProps: (id: SettingsSectionId) => {
    id: string
    title: string
    summary: string
    keywords: string
    forceOpen?: boolean
    hidden?: boolean
    onOpenChange?: (open: boolean) => void
  }
  provider: string
  setProvider: Dispatch<SetStateAction<string>>
  model: string
  setModel: Dispatch<SetStateAction<string>>
  baseUrl: string
  setBaseUrl: Dispatch<SetStateAction<string>>
  apiKey: string
  setApiKey: Dispatch<SetStateAction<string>>
  apiKeySet: boolean
  providerKeysSet?: Record<string, boolean>
  onTestConnection?: () => void
  testBusy?: boolean
  testMsg?: string | null
  testOk?: boolean | null
  projectPath: string
  setProjectPath: Dispatch<SetStateAction<string>>
  browserHomeUrl: string
  setBrowserHomeUrl: Dispatch<SetStateAction<string>>
  /** Desktop Privacy Shield (Brave adblock) — optional; web UI omits. */
  privacyShield?: {
    enabled: boolean
    ready: boolean
    message: string
    attribution: string
    onToggle: (on: boolean) => void
    onRefresh: () => void
    busy?: boolean
  } | null
  persona: string
  setPersona: Dispatch<SetStateAction<string>>
  userName: string
  setUserName: Dispatch<SetStateAction<string>>
  agentName: string
  agentGender: string
  setAgentGender: (v: string) => void
  uiLanguage: string
  setUiLanguage: Dispatch<SetStateAction<string>>
  uiLanguages: Array<{
    id: string
    name_en: string
    name_native: string
    rtl: boolean
    chrome: boolean
  }>
  setAgentName: Dispatch<SetStateAction<string>>
  accessScope: string
  setAccessScope: Dispatch<SetStateAction<string>>
  defaultWorkspace: string
  setDefaultWorkspace: Dispatch<SetStateAction<string>>
  defaultWorkspacePath: string
  handleBrowseDefaultWorkspace: () => void
  handleUseDefaultWorkspace: () => void
  launchAtLogin: boolean
  setLaunchAtLogin: Dispatch<SetStateAction<boolean>>
  startInTray: boolean
  setStartInTray: Dispatch<SetStateAction<boolean>>
  skipQuitWarn: boolean
  setSkipQuitWarn: Dispatch<SetStateAction<boolean>>
  webToolsEnabled: boolean
  setWebToolsEnabled: Dispatch<SetStateAction<boolean>>
  httpBootstrap: boolean
  setHttpBootstrap: Dispatch<SetStateAction<boolean>>
  privacyMode: boolean
  setPrivacyMode: Dispatch<SetStateAction<boolean>>
  /** Route cloud LLM traffic through local Sleev gateway */
  sleevEnabled?: boolean
  setSleevEnabled?: Dispatch<SetStateAction<boolean>>
  sleevGatewayUrl?: string
  setSleevGatewayUrl?: Dispatch<SetStateAction<string>>
  sleevAllowRemoteGateway?: boolean
  setSleevAllowRemoteGateway?: Dispatch<SetStateAction<boolean>>
  sleevStatus?: {
    enabled?: boolean
    installed?: boolean
    gateway_url?: string
    gateway_is_loopback?: boolean
    allow_remote_gateway?: boolean
    harness?: string
    account_label?: string
    docs_url?: string
    home_url?: string
  } | null
  soulFieldEnabled: boolean
  setSoulFieldEnabled: Dispatch<SetStateAction<boolean>>
  approvalMode: 'ask' | 'auto' | 'full'
  setApprovalMode: Dispatch<SetStateAction<'ask' | 'auto' | 'full'>>
  trustProfile: 'conservative' | 'balanced' | 'autonomous'
  setTrustProfile: Dispatch<SetStateAction<'conservative' | 'balanced' | 'autonomous'>>
  harnessMode: string
  setHarnessMode: Dispatch<SetStateAction<string>>
  toolSurface: string
  setToolSurface: Dispatch<SetStateAction<string>>
  harnessMinPct: number
  setHarnessMinPct: Dispatch<SetStateAction<number>>
  harnessMaxPct: number
  setHarnessMaxPct: Dispatch<SetStateAction<number>>
  thinkingLevel: 'off' | 'low' | 'medium' | 'high'
  setThinkingLevel: Dispatch<SetStateAction<'off' | 'low' | 'medium' | 'high'>>
  allowSkillCreation: boolean
  /** The runtime's safeguards, as saved. */
  guards: SettingsGuards
  setGuards: Dispatch<SetStateAction<SettingsGuards>>
  setAllowSkillCreation: Dispatch<SetStateAction<boolean>>
  autoApproveThreshold: number
  setAutoApproveThreshold: Dispatch<SetStateAction<number>>
  logLevel: string
  setLogLevel: Dispatch<SetStateAction<string>>
  sarcasmMode: boolean
  setSarcasmMode: Dispatch<SetStateAction<boolean>>
  claimidxEnabled: boolean
  setClaimidxEnabled: Dispatch<SetStateAction<boolean>>
  claimidxPublicLedger: boolean
  setClaimidxPublicLedger: Dispatch<SetStateAction<boolean>>
  advanced: Record<string, number | boolean>
  setAdvanced: Dispatch<SetStateAction<Record<string, number | boolean>>>
  advancedSchema: AdvancedKnobSchema[]
  toolProcess: ToolProcessMode
  setToolProcess: Dispatch<SetStateAction<ToolProcessMode>>
  onToolProcessChange?: (mode: ToolProcessMode) => void
  catalog: ProviderInfo[]
  showAdvanced: boolean
  setShowAdvanced: Dispatch<SetStateAction<boolean>>
  xaiAuth: XaiAuthStatus | null
  xaiLoginBusy: boolean
  xaiUserCode: string
  xaiVerifyUrl: string
  xaiLoginMsg: string
  handleXaiSignIn: () => void
  handleXaiLogout: () => void
  vision: VisionStatus | null
  visionBusy: boolean
  setVisionBusy: Dispatch<SetStateAction<boolean>>
  visionMsg: string
  setVisionMsg: Dispatch<SetStateAction<string>>
  refreshVision: () => Promise<VisionStatus | null>
  startVisionInstallPoll: () => void
  rmb: RmbStatus | null
  rmbBusy: boolean
  setRmbBusy: Dispatch<SetStateAction<boolean>>
  rmbMsg: string
  setRmbMsg: Dispatch<SetStateAction<string>>
  refreshRmb: () => Promise<RmbStatus | null>
  onSettingsSaved?: () => void
  connectedList: ConnectedProvider[]
  providerSearch: string
  setProviderSearch: Dispatch<SetStateAction<string>>
  enabledProviders: string[] | null
  setEnabledProviders: Dispatch<SetStateAction<string[] | null>>
  enabledModels: Record<string, string[]>
  setEnabledModels: Dispatch<SetStateAction<Record<string, string[]>>>
  catalogExpand: string | null
  setCatalogExpand: Dispatch<SetStateAction<string | null>>
  skillsBudget: number
  setSkillsBudget: Dispatch<SetStateAction<number>>
  primaryProviders: ProviderInfo[]
  advancedProviders: ProviderInfo[]
  activeMeta: ProviderInfo
  showBaseUrl: boolean
  providerModels: Array<{
    id: string
    name: string
    provider?: string
    source?: 'endpoint' | 'catalog'
  }>
  /** One-line discovery result shown next to the model picker. */
  modelHint?: { kind: 'ok' | 'error' | 'none'; text: string }
  /** Offer a free-text model id (local/custom endpoints, or discovery failed). */
  modelFreeText?: boolean
  discoveryBusy?: boolean
  customName?: string
  setCustomName?: Dispatch<SetStateAction<string>>
  /** Endpoints saved from the Custom template (`user_defined` catalog rows). */
  savedEndpoints?: ProviderInfo[]
  endpointBusy?: boolean
  endpointMsg?: { kind: 'ok' | 'error'; text: string } | null
  /** Inline "really remove?" state for the selected saved endpoint. */
  endpointConfirmDelete?: boolean
  onSaveEndpoint?: () => void
  onUpdateEndpoint?: () => void
  onDeleteEndpoint?: () => void
  onCancelDeleteEndpoint?: () => void
  handleProviderChange: (p: string) => void
  handleBrowseProject: () => void
  themeId: ThemeId
  onThemeChange: (id: ThemeId) => void
  density: Density
  onDensityChange?: (d: Density) => void
  customAccent: string
  onCustomAccentChange?: (hex: string) => void
  fontScale?: FontScale
  onFontScaleChange?: (s: FontScale) => void
  reduceMotion?: boolean
  onReduceMotionChange?: (on: boolean) => void
  highContrast?: boolean
  onHighContrastChange?: (on: boolean) => void
  updateInfo: UpdateInfo | null
  checkingUpdates: boolean
  updateStatus?: string | null
  onCheckUpdates: () => void
  onInstallUpdate?: () => void
  models: ModelInfo[]
  onOpenHelp?: (articleId?: string) => void
  settings: Settings | null
  messengers?: MessengerInfo[]
  messengerDrafts?: MessengerDraftMap
  setMessengerDrafts?: Dispatch<SetStateAction<MessengerDraftMap>>
  /** Reload settings after tunnel / signal-cli install changes live health. */
  onMessengersRefresh?: () => void | Promise<void>
  assistant?: AssistantStatus | null
  assistantDraft?: AssistantDraft
  setAssistantDraft?: Dispatch<SetStateAction<AssistantDraft>>
  onAssistantAccountsChanged?: () => void
  settingsMode?: SettingsMode
}


/** Settings that add a question where the approval mode alone would allow (docs/SECURITY.md). */
export interface SettingsGuards {
  shell_in_auto: string
  web_requests: string
  messenger_tools: string
  peer_tools: string
  api_max_body_mb: number
}

export const DEFAULT_GUARDS: SettingsGuards = {
  shell_in_auto: 'guard',
  web_requests: 'ask',
  messenger_tools: 'safe',
  peer_tools: 'safe',
  api_max_body_mb: 128,
}
