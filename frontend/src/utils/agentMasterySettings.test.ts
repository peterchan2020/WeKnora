import assert from 'node:assert/strict'
import test from 'node:test'

import type { MasteryConfig } from '../api/agent'
import {
  MASTERY_CALL_DEFAULTS,
  emptyMasteryConfig,
  masteryConfigToSave,
  masterySectionsOf,
  normalizeMasteryConfig,
} from './agentMasterySettings.ts'

test('an empty section leaves every call on its built-in value', () => {
  assert.deepEqual(emptyMasteryConfig(), {
    outline_model_id: '',
    judge_model_id: '',
    outline_temperature: null,
    outline_max_tokens: 0,
    judge_temperature: null,
    judge_max_tokens: 0,
    image_temperature: null,
    image_max_tokens: 0,
  })
  // What the server ships when nothing is set: the defaults are what the UI shows.
  assert.deepEqual(MASTERY_CALL_DEFAULTS.outline, { temperature: 0.3, maxTokens: 8192 })
  assert.deepEqual(MASTERY_CALL_DEFAULTS.judge, { temperature: 0.1, maxTokens: 8192 })
  assert.deepEqual(MASTERY_CALL_DEFAULTS.image, { temperature: 0.2, maxTokens: 1500 })
})

test('a stored section is read back with its missing keys unset', () => {
  // An agent saved before the section existed.
  assert.deepEqual(normalizeMasteryConfig(undefined), emptyMasteryConfig())
  assert.deepEqual(normalizeMasteryConfig(null), emptyMasteryConfig())
  // One that set a single call: the others stay on their built-in values.
  assert.deepEqual(normalizeMasteryConfig({ judge_model_id: 'model-ruler', judge_max_tokens: 4096 }), {
    ...emptyMasteryConfig(),
    judge_model_id: 'model-ruler',
    judge_max_tokens: 4096,
  })
  // An explicit zero temperature is a setting, not a missing one.
  assert.equal(normalizeMasteryConfig({ outline_temperature: 0 }).outline_temperature, 0)
})

test('only the tools that ask a model switch their part of the section on', () => {
  const all = [
    'mastery_design_path', 'mastery_confirm_path', 'mastery_status', 'mastery_quiz',
    'mastery_grade', 'mastery_assess', 'mastery_skip_question', 'mastery_defer_objective',
    'mastery_repair_question',
  ]
  assert.deepEqual(masterySectionsOf(all), { outline: true, judge: true })
  // A route on the card is graded when the next turn begins, so posing questions judges.
  assert.deepEqual(masterySectionsOf(['mastery_quiz']), { outline: false, judge: true })
  assert.deepEqual(masterySectionsOf(['mastery_assess', 'mastery_grade']), { outline: false, judge: true })
  // A corrected answer key re-grades the stored reply, by the judge where the key does not settle it.
  assert.deepEqual(masterySectionsOf(['mastery_repair_question']), { outline: false, judge: true })
  assert.deepEqual(masterySectionsOf(['mastery_design_path']), { outline: true, judge: false })
  // Reading a status or confirming a route asks no model.
  assert.deepEqual(masterySectionsOf(['mastery_status', 'mastery_confirm_path']), { outline: false, judge: false })
  assert.deepEqual(masterySectionsOf([]), { outline: false, judge: false })
  // allowed_tools left unset: the default tool set poses no mastery question.
  assert.deepEqual(masterySectionsOf(null), { outline: false, judge: false })
  assert.deepEqual(masterySectionsOf(undefined), { outline: false, judge: false })
})

test('a section with nothing set is not sent', () => {
  assert.equal(masteryConfigToSave(undefined), undefined)
  assert.equal(masteryConfigToSave(null), undefined)
  assert.equal(masteryConfigToSave(emptyMasteryConfig()), undefined)
  assert.equal(masteryConfigToSave({ outline_model_id: '  ', outline_max_tokens: 0 }), undefined)
})

test('only what was set is sent, as it was set', () => {
  const config: MasteryConfig = {
    outline_model_id: ' model-outline ',
    judge_model_id: 'model-ruler',
    outline_temperature: 0,
    judge_max_tokens: 4096,
    image_max_tokens: 900,
  }
  assert.deepEqual(masteryConfigToSave(config), {
    outline_model_id: 'model-outline',
    judge_model_id: 'model-ruler',
    outline_temperature: 0,
    judge_max_tokens: 4096,
    image_max_tokens: 900,
  })
})

test('values no call could be made with are dropped rather than sent', () => {
  assert.deepEqual(masteryConfigToSave({
    outline_temperature: null,
    judge_temperature: Number.NaN,
    image_temperature: Number.POSITIVE_INFINITY,
    outline_max_tokens: -1,
    judge_max_tokens: 1.5,
    image_max_tokens: Number.NaN,
  }), undefined)
})

test('settings of a tool the agent does not mount are dropped, so no model stays bound by a hidden row', () => {
  const config: MasteryConfig = {
    outline_model_id: 'model-outline',
    judge_model_id: 'model-ruler',
    image_max_tokens: 900,
  }
  // Only judging is mounted: designing a route, and reading an image for it, is gone.
  assert.deepEqual(masteryConfigToSave(config, { outline: false, judge: true }), { judge_model_id: 'model-ruler' })
  // Only designing is mounted.
  assert.deepEqual(masteryConfigToSave(config, { outline: true, judge: false }),
    { outline_model_id: 'model-outline', image_max_tokens: 900 })
  // No mastery tool at all: nothing is sent.
  assert.equal(masteryConfigToSave(config, { outline: false, judge: false }), undefined)

  // The same, read off the agent's own tools.
  assert.deepEqual(masteryConfigToSave(config, masterySectionsOf(['mastery_grade'])),
    { judge_model_id: 'model-ruler' })
  assert.equal(masteryConfigToSave(config, masterySectionsOf(null)), undefined)
  // An agent that mounts everything keeps what it set.
  assert.deepEqual(
    masteryConfigToSave(config, masterySectionsOf(['mastery_design_path', 'mastery_quiz'])), config)
})
