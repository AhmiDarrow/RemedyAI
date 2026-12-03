/** Tool-call tags a model wrote as text, such as `<invoke name="bash">` or `<｜DSML｜tool_calls>`. */
const TOOL_TAG =
  /<\/?[|｜ ]*(?:DSML[|｜ ]*)?(?:invoke(?:_parameter|_step)?|parameter|tool_calls|function_calls)\b[^>]*>/gi

/**
 * Drop leaked tool-call tags. Talk about them stays: only the tags themselves go,
 * and nothing in a code block or a line with inline code.
 */
export function stripToolMarkup(text: string): string {
  const out: string[] = []
  let fenced = false
  for (const line of text.split('\n')) {
    const fence = line.trimStart().startsWith('```')
    if (fence) fenced = !fenced
    if (fence || fenced || line.includes('`')) {
      out.push(line)
      continue
    }
    const kept = line.replace(TOOL_TAG, '')
    if (kept === line || kept.trim()) out.push(kept)
  }
  return out.join('\n')
}

/** Sanitize assistant text for display; empty if only tool spam. */
export function sanitizeAssistantText(text: string): string {
  if (!text) return ''
  // Control tokens that once leaked into bubbles (vision status, etc.)
  const t = stripToolMarkup(text.replace(/(?:^|\n)@@status:[^\n]*/gi, '\n'))
  return t.replace(/\n{3,}/g, '\n\n').trim()
}
