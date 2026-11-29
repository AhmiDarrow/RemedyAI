/** @vitest-environment happy-dom */
import { act, createElement } from 'react'
import { createRoot } from 'react-dom/client'
import { describe, expect, it, vi } from 'vitest'
import { AssistantConnectDialog } from './AssistantConnectDialog'

vi.mock('../../api/settings', () => ({ updateSettings: vi.fn().mockResolvedValue({}) }))
vi.mock('../../api/tauri', () => ({
  isTauri: () => true,
  tauriInvoke: vi.fn().mockResolvedValue(null),
}))

describe('Google authorization choices', () => {
  it('requires permissions, forwards only the selections, and resets them on reopening', async () => {
    const globals = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
    const previous = globals.IS_REACT_ACT_ENVIRONMENT
    globals.IS_REACT_ACT_ENVIRONMENT = true
    const container = document.body.appendChild(document.createElement('div'))
    const root = createRoot(container)
    const onContinue = vi.fn().mockRejectedValue(new Error('Secure credential storage is unavailable.'))
    const render = (open: boolean) => act(() => root.render(createElement(AssistantConnectDialog, {
      open,
      providerLabel: 'Google',
      signInReady: true,
      onClose: () => {},
      onContinue,
    })))

    try {
      render(true)
      const permissions = () => [...container.querySelectorAll<HTMLInputElement>('fieldset input')]
      expect(permissions()).toHaveLength(3)
      expect(permissions().every((check) => !check.checked)).toBe(true)
      const continueButton = [...container.querySelectorAll('button')]
        .find((button) => button.textContent === 'Continue')!
      for (const notice of container.querySelectorAll<HTMLInputElement>('input.settings-switch')) {
        act(() => notice.click())
      }
      expect(continueButton.disabled).toBe(true)
      act(() => permissions()[1].click())
      expect(continueButton.disabled).toBe(false)
      await act(async () => continueButton.click())
      expect(onContinue).toHaveBeenCalledWith(['mail_send'], null)
      expect(container.querySelector('[role="alert"]')?.textContent)
        .toBe('Secure credential storage is unavailable.')

      render(false)
      render(true)
      expect(permissions().every((check) => !check.checked)).toBe(true)
    } finally {
      act(() => root.unmount())
      container.remove()
      globals.IS_REACT_ACT_ENVIRONMENT = previous
    }
  })
})
