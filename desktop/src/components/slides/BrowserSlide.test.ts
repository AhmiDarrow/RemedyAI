/** @vitest-environment happy-dom */
import { act, createElement } from 'react'
import { createRoot } from 'react-dom/client'
import { expect, it, vi } from 'vitest'
import type { Window as HappyWindow } from 'happy-dom'
import { BrowserSlide } from './BrowserSlide'

vi.mock('../../api/settings', () => ({ getSettings: async () => ({}) }))
vi.mock('../../api/tauri', () => ({
  isTauri: () => false,
  tauriInvoke: vi.fn(),
  tauriListen: vi.fn(),
}))

it('reloads a Web UI iframe and disables actions that need a native browser', async () => {
  const globals = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
  const wasActEnvironment = globals.IS_REACT_ACT_ENVIRONMENT
  globals.IS_REACT_ACT_ENVIRONMENT = true
  const settings = (window as unknown as HappyWindow).happyDOM.settings
  const pageLoadingWasEnabled = settings.enableIframePageLoading
  settings.enableIframePageLoading = true
  const container = document.createElement('div')
  document.body.appendChild(container)
  const root = createRoot(container)
  const button = (label: string) =>
    container.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!
  try {
    await act(async () => root.render(createElement(BrowserSlide)))
    await act(async () => {
      window.dispatchEvent(new CustomEvent('remedy:browser-set-url', {
        detail: { url: 'about:blank' },
      }))
    })
    const frame = container.querySelector('iframe')!
    expect(frame?.getAttribute('src')).toBe('about:blank')
    for (const label of ['Back', 'Forward', 'Privacy Shield', 'Mobile view on']) {
      expect(button(label).disabled).toBe(true)
    }
    expect(button('Reload').disabled).toBe(false)
    await act(async () => button('Reload').click())
    const reloaded = container.querySelector('iframe')
    expect(reloaded?.getAttribute('src')).toBe('about:blank')
    expect(reloaded).not.toBe(frame)
  } finally {
    await act(async () => root.unmount())
    container.remove()
    settings.enableIframePageLoading = pageLoadingWasEnabled
    globals.IS_REACT_ACT_ENVIRONMENT = wasActEnvironment
  }
})
