/** Modal: privacy + optional app OAuth setup + Connect — keeps Settings lean. */

import { useEffect, useId, useState, type ReactNode } from 'react'
import { browserStackHold } from '../../utils/browserStack'
import { useDialogFocus } from '../../hooks/useDialogFocus'
import { getServerUrl } from '../../api/client'
import { saveGoogleApp, type GooglePermission } from '../../api/assistant'
import { updateSettings } from '../../api/settings'
import { isTauri } from '../../api/tauri'
import { RemedyLogo } from '../RemedyLogo'
import { FormActionButton, FormLinkButton, FormToggle } from './formUi'

const REDIRECT = () => getServerUrl() + '/api/assistant/google/callback'
const GOOGLE_PERMISSIONS: { id: GooglePermission; label: string }[] = [
  { id: 'mail_read', label: 'Read Gmail messages' },
  { id: 'mail_send', label: 'Send Gmail messages' },
  { id: 'calendar_events', label: 'Read and manage Google Calendar events' },
]

export type ConnectNotices = {
  privacy_ai_short?: string
  privacy_ai_full?: string
  privacy_ai_checkbox?: string
  account_connect_checkbox?: string
  google_scopes_plain?: string
}

export interface AssistantConnectDialogProps {
  open: boolean
  providerLabel: string
  notices?: ConnectNotices | null
  signInReady: boolean
  busy?: boolean
  onClose: () => void
  onContinue: (permissions: GooglePermission[], tab: Window | null) => Promise<void>
}

export function AssistantConnectDialog({
  open,
  providerLabel,
  notices,
  signInReady,
  busy = false,
  onClose,
  onContinue,
}: AssistantConnectDialogProps): ReactNode {
  const [privacyAi, setPrivacyAi] = useState(false)
  const [accountAccess, setAccountAccess] = useState(false)
  const [permissions, setPermissions] = useState<GooglePermission[]>([])
  const [showFull, setShowFull] = useState(false)
  const [clientId, setClientId] = useState('')
  const [clientSecret, setClientSecret] = useState('')
  const [err, setErr] = useState('')
  const [working, setWorking] = useState(false)
  const titleId = useId()
  useEffect(() => {
    if (!open) return
    return browserStackHold(`assistant-connect-${titleId}`)
  }, [open, titleId])
  useEffect(() => {
    if (open) return
    setPrivacyAi(false)
    setAccountAccess(false)
    setPermissions([])
    setShowFull(false)
    setClientId('')
    setClientSecret('')
    setErr('')
  }, [open])

  const dialogRef = useDialogFocus<HTMLDivElement>(open, () => {
    if (!working && !busy) onClose()
  })

  if (!open) return null

  const canContinue = privacyAi && accountAccess && permissions.length > 0 &&
    (signInReady || Boolean(clientId.trim()))

  const submit = async () => {
    if (working || busy) return
    setErr('')
    if (!canContinue) return
    // Reserve a tab during the click so browser popup blocking does not depend on API latency.
    const tab = isTauri() ? null : window.open('about:blank', '_blank')
    if (tab) tab.opener = null
    setWorking(true)
    try {
      await updateSettings({
        assistant: {
          privacy_ai_accepted: true,
          account_access_accepted: true,
        },
      })
      if (!signInReady) {
        const id = clientId.trim()
        await saveGoogleApp({
          client_id: id,
          ...(clientSecret.trim() ? { client_secret: clientSecret.trim() } : {}),
          redirect_uri: REDIRECT(),
        })
      }
      await onContinue(permissions, tab)
    } catch (e: unknown) {
      tab?.close()
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setWorking(false)
    }
  }

  return (
    <div
      className="fixed inset-0 z-[200] flex items-center justify-center p-4 ui-overlay"
      ref={dialogRef}
      tabIndex={-1}
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      onClick={(e) => {
        if (e.target === e.currentTarget && !working && !busy) onClose()
      }}
    >
      <div
        className="ui-surface w-full max-w-md p-5 max-h-[90vh] overflow-y-auto"
        style={{ color: 'var(--text-primary)' }}
      >
        <div className="flex items-center gap-3 mb-3">
          <RemedyLogo size={32} framed />
          <div>
            <div id={titleId} className="font-semibold text-sm">
              Connect {providerLabel}
            </div>
            <div className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
              Secure · local-first · official sign-in
            </div>
          </div>
        </div>

        <p className="text-[11px] leading-snug m-0 mb-3" style={{ color: 'var(--text-secondary)' }}>
          {notices?.privacy_ai_short ||
            'Tokens stay on this PC. Chat may send tool results (not tokens) to your chosen AI provider.'}
        </p>

        <FormLinkButton accent onClick={() => setShowFull((v) => !v)}>
          {showFull ? 'Less' : 'Privacy details'}
        </FormLinkButton>
        {showFull ? (
          <pre
            className="m-0 mb-3 whitespace-pre-wrap font-sans text-[10px] max-h-36 overflow-y-auto rounded-lg p-2"
            style={{ background: 'var(--bg-primary)', color: 'var(--text-muted)' }}
          >
            {notices?.privacy_ai_full || ''}
            {notices?.google_scopes_plain
              ? `\n\nAccess: ${notices.google_scopes_plain}`
              : ''}
          </pre>
        ) : null}

        <FormToggle
          checked={privacyAi}
          onChange={setPrivacyAi}
          label={
            notices?.privacy_ai_checkbox ||
            'I understand Remedy is an AI assistant; tokens stay local; tool results may go to my AI provider.'
          }
        />

        <fieldset className="border-0 p-0 m-0 mb-3">
          <legend className="text-xs font-semibold mb-1">Google access</legend>
          {GOOGLE_PERMISSIONS.map(({ id, label }) => (
            <label key={id} className="flex items-center gap-2 mb-2 text-xs">
              <input
                type="checkbox"
                checked={permissions.includes(id)}
                disabled={working || busy}
                onChange={(e) => {
                  const checked = e.target.checked
                  setPermissions((current) => checked ? [...current, id] : current.filter((p) => p !== id))
                }}
              />
              {label}
            </label>
          ))}
          <p className="text-[11px] m-0" style={{ color: 'var(--text-muted)' }}>
            Choose at least one permission to continue.
          </p>
        </fieldset>
        <FormToggle
          checked={accountAccess}
          onChange={setAccountAccess}
          label={
            notices?.account_connect_checkbox ||
            'Allow official OAuth for mail/calendar tools (Disconnect anytime).'
          }
        />

        {!signInReady && (
          <div className="mb-3 space-y-1.5">
            <div className="text-[10px]" style={{ color: 'var(--text-muted)' }}>
              This install needs an OAuth Client ID (one-time). Redirect:{' '}
              <code className="text-[9px]">{REDIRECT()}</code>
            </div>
            <input
              type="text"
              aria-label="Google OAuth Client ID"
              placeholder="Client ID"
              value={clientId}
              onChange={(e) => setClientId(e.target.value)}
              className="ui-input"
              autoComplete="off"
            />
            <input
              type="password"
              aria-label="Google OAuth Client secret"
              placeholder="Client secret (if any)"
              value={clientSecret}
              onChange={(e) => setClientSecret(e.target.value)}
              className="ui-input"
              autoComplete="off"
            />
          </div>
        )}

        {err ? (
          <div role="alert" className="text-[11px] mb-2" style={{ color: 'var(--error)' }}>
            {err}
          </div>
        ) : null}

        <div className="flex gap-2 justify-end">
          <FormActionButton disabled={working || busy} onClick={onClose}>
            Cancel
          </FormActionButton>
          <FormActionButton
            variant="primary"
            disabled={!canContinue || working || busy}
            onClick={() => {
              void submit()
            }}
          >
            {working || busy ? 'Working…' : 'Continue'}
          </FormActionButton>
        </div>
      </div>
    </div>
  )
}
