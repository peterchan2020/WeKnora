import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import * as vue from 'vue'
import * as masteryCards from '../../../utils/masteryCards.ts'
import { fixture } from '../../../test-utils/vueFixture.ts'

const failed = (reason: string, args: Record<string, unknown>, toolName = 'mastery_design_path') => ({
  type: 'tool_call', tool_call_id: 'call-1', tool_name: toolName, pending: false, success: false,
  error: 'The tutor is told why, in its own terms.', arguments: args,
  tool_data: { mastery_route_failure: { reason }, display_type: 'mastery_route' },
})

// The fixtures are failures as the engine publishes them; one the card
// cannot read is a broken test.
function failureOf(event: Record<string, unknown>): masteryCards.MasteryRouteFailure {
  const parsed = masteryCards.readMasteryRouteFailure(event)
  assert.ok(parsed, 'the fixture is a failed route')
  return parsed
}

interface Host {
  calls: Array<[string, string]>
  busy: vue.Ref<boolean>
}

// The chat view as far as the notice is concerned: the composer's ways to
// bind material, and what becomes of what the learner clicks.
function host(): Host {
  const view: Host = { calls: [], busy: vue.ref(false) }
  return view
}

const fixtures = new WeakMap<TestContext, ReturnType<typeof fixture>>()

function mount(
  t: TestContext, failure: masteryCards.MasteryRouteFailure,
  options: { host?: Host | null; request?: string; bind?: boolean } = {},
) {
  const f = fixtures.get(t) ?? fixture(t)
  fixtures.set(t, f)
  const view = options.host === undefined ? host() : options.host
  const record = (how: string, ...args: string[]) => { view?.calls.push([how, ...args] as [string, string]) }
  const injected = options.host === null ? undefined : {
    busy: view?.busy,
    redesign: (id: string) => { record('redesign', id); return true },
    say: (text: string) => { record('say', text); return true },
    refill: (text: string) => { record('refill', text) },
    ...(options.bind === false ? {} : {
      bind: (how: string) => { record('bind', how) },
    }),
  }
  return f.component(new URL('./MasteryRouteNotice.vue', import.meta.url), {
    vue: {
      ...vue,
      inject: (key: unknown, fallback?: unknown) => key === masteryCards.masteryCardHostKey ? injected : fallback,
    },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/masteryCards': masteryCards,
  }, { failure, request: options.request }).vm
}

test('with no material bound, the composer\'s own ways to bind it are offered, the goal put back first', (t) => {
  const view = host()
  const notice = mount(t, failureOf(failed('sources_missing', { goal: 'Diagonalise a matrix' })),
    { host: view, request: 'Diagonalise a matrix' })
  assert.equal(notice.tone, 'info')
  assert.equal(notice.key, 'agentStream.mastery.route.notice.missing')
  // A list the notice built lives in its own realm: copy it before comparing.
  assert.deepEqual(Array.from(notice.offers, (offer: { label: string }) => offer.label), [
    'agentStream.mastery.route.bindMention',
    'agentStream.mastery.route.bindAttachment',
    'agentStream.mastery.route.bindImage',
  ])
  notice.offers[0].run()
  notice.offers[2].run()
  assert.deepEqual(view.calls, [
    ['refill', 'Diagonalise a matrix'], ['bind', 'mention'],
    ['refill', 'Diagonalise a matrix'], ['bind', 'image'],
  ])
  // With no goal written in the turn, there is nothing to put back.
  const bare = mount(t, failureOf(failed('sources_missing', { goal: 'g' })), { host: view })
  bare.offers[1].run()
  assert.deepEqual(view.calls.at(-1), ['bind', 'attachment'])
})

test('material that cannot be read or is gone asks for one way to bind, not three', (t) => {
  const unreadable = mount(t, failureOf(failed('sources_unreadable', { goal: 'g' })))
  assert.equal(unreadable.key, 'agentStream.mastery.route.notice.unreadable')
  assert.deepEqual(Array.from(unreadable.offers, (offer: { label: string }) => offer.label), [
    'agentStream.mastery.route.bindMention', 'agentStream.mastery.route.bindAttachment',
  ])
  const gone = mount(t, failureOf(failed('source_not_found', { goal: 'g' })))
  assert.equal(gone.key, 'agentStream.mastery.route.notice.notFound')
  assert.deepEqual(Array.from(gone.offers, (offer: { label: string }) => offer.label), ['agentStream.mastery.route.bindMention'])
})

test('a design that failed is asked for again by hand: the goal back in the composer, or another wording', (t) => {
  const view = host()
  const notice = mount(t, failureOf(failed('outline_unavailable', { goal: 'Diagonalise a matrix' })),
    { host: view, request: 'Diagonalise a matrix' })
  assert.equal(notice.tone, 'error')
  assert.equal(notice.key, 'agentStream.mastery.route.notice.unavailable')
  assert.deepEqual(Array.from(notice.offers, (offer: { label: string; primary?: boolean }) => [offer.label, !!offer.primary]), [
    ['agentStream.mastery.route.restoreGoal', true],
    ['agentStream.mastery.route.rephrase', false],
  ])
  notice.offers[0].run()
  notice.offers[1].run()
  assert.deepEqual(view.calls, [
    ['refill', 'Diagonalise a matrix'], ['refill', 'agentStream.mastery.route.rephrasePrefix'],
  ])
  // A route the learner asked to have designed again is simply asked again.
  const again = mount(t, failureOf(failed('outline_unavailable', { action: 'redesign', restart: true, path_id: 'path-1' })),
    { host: view, request: '重新设计学习路线' })
  assert.deepEqual(Array.from(again.offers, (offer: { label: string; primary?: boolean }) => [offer.label, !!offer.primary]), [
    ['agentStream.mastery.route.retry', true],
  ])
  again.offers[0].run()
  assert.deepEqual(view.calls.at(-1), ['redesign', 'path-1'])
})

test('where nothing can be done from the card, the notice explains and offers nothing', (t) => {
  const cases: Array<[string, string, 'info' | 'error', Record<string, unknown>, string]> = [
    ['no_outline_model', 'agentStream.mastery.route.notice.noModel', 'error', { goal: 'g' }, 'mastery_design_path'],
    ['stale_route', 'agentStream.mastery.route.notice.stale', 'info', { action: 'start', path_id: 'path-1' }, 'mastery_confirm_path'],
    ['not_found', 'agentStream.mastery.route.notice.gone', 'error', { action: 'start', path_id: 'path-1' }, 'mastery_confirm_path'],
    ['no_outline', 'agentStream.mastery.route.notice.gone', 'error', { action: 'start', path_id: 'path-1' }, 'mastery_confirm_path'],
    ['action_failed', 'agentStream.mastery.route.notice.failed', 'error', { action: 'start', path_id: 'path-1' }, 'mastery_confirm_path'],
  ]
  for (const [reason, key, tone, args, tool] of cases) {
    const notice = mount(t, failureOf(failed(reason, args, tool)), { request: 'A goal' })
    assert.equal(notice.key, key, reason)
    assert.equal(notice.tone, tone, reason)
    assert.equal(notice.offers.length, 0, reason)
  }
})

test('a route with nothing after it to go on to is no failure: said as information, with a way to adjust the route', (t) => {
  const view = host()
  const notice = mount(t,
    failureOf(failed('nothing_to_continue', { action: 'continue', continue_route: true, path_id: 'path-1' })),
    { host: view, request: '跳过这条路线已经讲到的内容，从它结束的地方继续向后设计' })
  assert.equal(notice.tone, 'info')
  assert.equal(notice.key, 'agentStream.mastery.route.notice.nothingToContinue')
  assert.deepEqual(Array.from(notice.offers, (offer: { label: string }) => offer.label), ['agentStream.mastery.route.adjust'])
  notice.offers[0].run()
  assert.deepEqual(view.calls, [['refill', 'agentStream.mastery.route.adjustPrefix']])
  // A view with no composer to put words in explains and stops there.
  const bare = mount(t, failureOf(failed('nothing_to_continue', { action: 'continue', path_id: 'path-1' })), { host: null })
  assert.equal(bare.offers.length, 0)
})

test('a view that offers nothing explains and stops there', (t) => {
  const notice = mount(t, failureOf(failed('sources_missing', { goal: 'g' })), { host: null })
  assert.equal(notice.host, undefined)
  assert.equal(notice.locked, true)
  assert.equal(notice.offers.length, 0)
})

test('a view that cannot open the composer\'s pickers offers no way to bind', (t) => {
  const notice = mount(t, failureOf(failed('sources_missing', { goal: 'g' })), { bind: false })
  assert.equal(notice.locked, false)
  assert.equal(notice.offers.length, 0)
})

test('while a turn runs the notice waits', (t) => {
  const view = host()
  const notice = mount(t, failureOf(failed('sources_missing', { goal: 'g' })), { host: view })
  view.busy.value = true
  assert.equal(notice.locked, true)
})
