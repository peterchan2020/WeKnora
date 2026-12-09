import assert from 'node:assert/strict'
import test from 'node:test'
import { masteryDockState } from './masteryDock'

const pending = { route: { pathId: 'path-1' } }
const viewport = { top: 100, bottom: 500 }

test('the composer repeats a waiting route\'s actions only while its foot is out of view', () => {
  const shown = { visible: false, pathId: 'path-1' }
  assert.deepEqual(masteryDockState({ pending, busy: false, foot: { top: 300, bottom: 340 }, viewport }), shown,
    'the card\'s own buttons are on screen')
  assert.deepEqual(masteryDockState({ pending, busy: false, foot: { top: 480, bottom: 520 }, viewport }),
    { visible: true, pathId: 'path-1' }, 'the foot is cut by the bottom edge')
  assert.deepEqual(masteryDockState({ pending, busy: false, foot: { top: 80, bottom: 120 }, viewport }),
    { visible: true, pathId: 'path-1' }, 'scrolled past above')
})

test('nothing is repeated while a turn runs, without a route to confirm, or without a card to measure', () => {
  const foot = { top: 600, bottom: 640 }
  assert.deepEqual(masteryDockState({ pending, busy: true, foot, viewport }), { visible: false, pathId: 'path-1' })
  assert.deepEqual(masteryDockState({ pending: null, busy: false, foot, viewport }), { visible: false, pathId: '' })
  assert.deepEqual(masteryDockState({ pending, busy: false, viewport }), { visible: false, pathId: 'path-1' })
  assert.deepEqual(masteryDockState({ pending, busy: false, foot }), { visible: false, pathId: 'path-1' })
})
