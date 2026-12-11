import { createChatMarkdownRenderer, renderChatMarkdown } from './chatMarkdownRenderer.ts'
import { safeMarkdownToHTML, sanitizeMarkdownHTML } from './security.ts'

// A question is text the tutor wrote, with the formulas and the code it
// needs, and it goes through the same rendering as an answer. Nothing it
// names is fetched, though: an image in a prompt or an explanation would
// have the browser request whatever address the model put there.
const renderer = createChatMarkdownRenderer({ imageRenderer: () => '' })

/**
 * Card text — a prompt, an option, an explanation — as safe HTML.
 *
 * sanitizeHtml is the DOM sanitizer the chat's answers go through. It is a
 * parameter only so that a caller without a DOM, which is what a test is,
 * can supply its own: without one the real sanitizer falls back to escaped
 * plain text.
 */
export function renderMasteryText(
  text: unknown,
  sanitizeHtml: (html: string) => string = sanitizeMarkdownHTML,
): string {
  return renderChatMarkdown(text, {
    renderer,
    escapeMarkdown: safeMarkdownToHTML,
    sanitizeHtml,
  })
}
