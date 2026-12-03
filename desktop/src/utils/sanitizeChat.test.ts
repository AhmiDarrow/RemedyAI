import { describe, expect, it } from 'vitest'
import { sanitizeAssistantText } from './sanitizeChat'

describe('sanitizeAssistantText', () => {
  it('strips empty or returns string', () => {
    expect(typeof sanitizeAssistantText('hello')).toBe('string')
    expect(sanitizeAssistantText('hello world')).toContain('hello')
  })

  it('cuts only leaked tool tags', () => {
    const said = 'I made three tool calls and the `tool_calls` array grew.\nThe function calls are  listed below.\n\nDSML is one format.'
    expect(sanitizeAssistantText(said)).toBe(said)
    const code = '```xml\n<invoke name="a">\n    <parameter name="b">1</parameter>\n```'
    expect(sanitizeAssistantText(code)).toBe(code)
    expect(sanitizeAssistantText('Looking.\n<｜DSML｜tool_calls>\n<｜DSML｜invoke name="bash">\n</｜DSML｜invoke>\n</｜DSML｜tool_calls>\nDone.')).toBe(
      'Looking.\nDone.',
    )
    expect(sanitizeAssistantText('2 < 3 and <b>bold</b>')).toBe('2 < 3 and <b>bold</b>')
  })

  it('handles empty', () => {
    expect(sanitizeAssistantText('')).toBe('')
  })
})
