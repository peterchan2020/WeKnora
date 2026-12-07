import assert from 'node:assert/strict'
import test from 'node:test'
import { renderMasteryText } from './masteryText.ts'

// DOM sanitization has its own tests; the identity sanitizer here exercises
// what this caller hands over that boundary.
const rendered = (text: unknown) => renderMasteryText(text, (html) => html)

test('card text renders its formulas and emphasis, as an answer does', () => {
  const html = rendered('Is \\(\\{v_1, v_2\\}\\) a **basis** of $\\mathbb{R}^2$?')
  assert.match(html, /<strong>basis<\/strong>/)
  assert.equal(html.match(/class="katex"/g)?.length, 2)
})

test('nothing a card names is fetched, before the sanitizer is even asked', () => {
  const html = rendered('![tracking pixel](https://evil.example/pixel.png)\n\n![x]（https://evil.example/other.png）')
  assert.doesNotMatch(html, /<img/)
  assert.doesNotMatch(html, /evil\.example/)
})

test('script and iframe blocks are dropped on the way in; the rest is the sanitizer\'s', () => {
  const html = rendered('<script>alert(1)</script><iframe src="https://evil.example"></iframe><b onclick="alert(1)">x</b>')
  assert.doesNotMatch(html, /script|iframe|evil\.example/)
  assert.match(html, /<b onclick="alert\(1\)">x<\/b>/, 'the caller does not pretend to sanitize')
})

test('without a sanitizer the markup still cannot run', () => {
  // No DOM here, so the real sanitizer falls back to escaped plain text.
  const html = renderMasteryText('<img src="x" onerror="alert(1)"><script>alert(1)</script>**bold**')
  assert.doesNotMatch(html, /<(?:img|script)\b|onerror=/)
})

test('empty text is empty markup, not a paragraph', () => {
  assert.equal(rendered(''), '')
  assert.equal(rendered('   '), '')
  assert.equal(rendered(undefined), '')
})
