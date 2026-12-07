<template>
  <t-dialog v-model:visible="visible" width="560px" placement="center" dialog-class-name="mastery-path-dialog"
    :close-on-overlay-click="false" :close-btn="false">
    <template #header>
      <div class="mastery-path__heading">
        <span>{{ phase === 'review' ? t('chat.mastery.reviewTitle') : t('chat.mastery.title') }}</span>
        <button type="button" class="mastery-path__close" :disabled="starting" :aria-label="t('common.close')"
          @click="requestClose">
          <svg width="20" height="20" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">
            <path d="M15 5L5 15M5 5L15 15" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
          </svg>
        </button>
      </div>
    </template>

    <div class="mastery-path">
      <template v-if="phase === 'form'">
        <label class="mastery-path__field">
          <span class="mastery-path__label">{{ t('chat.mastery.goal') }}</span>
          <t-textarea v-model="goal" :placeholder="t('chat.mastery.goalPlaceholder')"
            :autosize="{ minRows: 3, maxRows: 8 }" :maxlength="2000" autofocus />
          <span class="mastery-path__hint">{{ t('chat.mastery.goalHint') }}</span>
        </label>

        <label class="mastery-path__field">
          <span class="mastery-path__label">{{ t('chat.mastery.knowledgeBase') }}</span>
          <t-select v-model="knowledgeBaseId" :loading="loadingBases" filterable clearable
            :placeholder="t('chat.mastery.kbPlaceholder')" :popup-props="{ overlayClassName: 'wk-popover' }">
            <t-option v-for="base in knowledgeBases" :key="base.id" :value="base.id" :label="base.name" />
          </t-select>
          <span v-if="!loadingBases && !knowledgeBases.length" class="mastery-path__hint is-alert">
            {{ t('chat.mastery.noKnowledgeBases') }}
          </span>
          <span v-else class="mastery-path__hint">{{ t('chat.mastery.kbHint') }}</span>
        </label>

        <label class="mastery-path__field">
          <span class="mastery-path__label">{{ t('chat.mastery.name') }}</span>
          <t-input v-model="name" :placeholder="t('chat.mastery.namePlaceholder')" :maxlength="120" />
        </label>
      </template>

      <div v-else-if="phase === 'generating'" class="mastery-path__generating" role="status">
        <t-loading size="small" />
        <span>{{ t('chat.mastery.generating') }}</span>
        <span class="mastery-path__hint">{{ t('chat.mastery.generatingHint') }}</span>
      </div>

      <template v-else-if="design">
        <div class="mastery-path__route">
          <div class="mastery-path__name">{{ design.name }}</div>
          <p v-if="design.description" class="mastery-path__description">{{ design.description }}</p>
        </div>

        <ol class="mastery-path__modules">
          <li v-for="(module, index) in design.modules" :key="module.id" class="mastery-path__module">
            <div class="mastery-path__module-name">
              <span class="mastery-path__index">{{ index + 1 }}</span>
              <span>{{ module.name }}</span>
            </div>
            <p v-if="module.objective" class="mastery-path__module-objective">{{ module.objective }}</p>
            <ul v-if="module.knowledge_points.length" class="mastery-path__objectives">
              <li v-for="point in module.knowledge_points" :key="point.id">
                <span class="mastery-path__type" :data-type="point.type">{{ typeLabel(point.type) }}</span>
                <span>{{ point.name }}</span>
              </li>
            </ul>
          </li>
        </ol>

        <p v-if="design.unplaced_themes.length" class="mastery-path__hint">
          {{ t('chat.mastery.unplacedThemes', { themes: design.unplaced_themes.join('; ') }) }}
        </p>
      </template>

      <p v-if="error" class="mastery-path__error" role="alert">{{ error }}</p>
    </div>

    <template #footer>
      <div class="mastery-path__actions">
        <t-button v-if="phase !== 'review'" variant="outline" theme="default" :disabled="starting" @click="requestClose">
          {{ t('chat.mastery.cancel') }}
        </t-button>
        <template v-if="phase === 'review'">
          <t-button variant="outline" theme="default" :disabled="starting" @click="regenerate">
            {{ t('chat.mastery.regenerate') }}
          </t-button>
          <t-button theme="primary" :loading="starting" @click="confirm">{{ t('chat.mastery.start') }}</t-button>
        </template>
        <t-button v-if="phase === 'form'" theme="primary" :disabled="!canGenerate" @click="generate">
          {{ t('chat.mastery.generate') }}
        </t-button>
      </div>
    </template>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useChatResourcesStore } from '@/stores/chatResources'
import { activateMasteryPath, draftMasteryPath, startMasterySession, type MasteryPathDesign } from '@/api/mastery-paths'
import { masteryPathErrorMessage } from '@/utils/masteryPathError'

const visible = defineModel<boolean>('visible', { default: false })
// started carries the chat the path is studied in: the tutor and the path's
// knowledge base are already selected on it.
const emit = defineEmits<{ (event: 'started', session: { id: string; title?: string }): void }>()

const { t } = useI18n()
const chatResources = useChatResourcesStore()

// What a learner does with an objective decides how it is gated, so the route
// says which is which: the two that need their own explanation are named for it.
const TYPE_KEYS: Record<string, string> = {
  memory: 'chat.mastery.types.memory',
  concept: 'chat.mastery.types.concept',
  procedure: 'chat.mastery.types.procedure',
  design: 'chat.mastery.types.design',
}

type Phase = 'form' | 'generating' | 'review'

const phase = ref<Phase>('form')
const goal = ref('')
const knowledgeBaseId = ref('')
const name = ref('')
const design = ref<MasteryPathDesign | null>(null)
const error = ref('')
const loadingBases = ref(false)
const starting = ref(false)
let generation: AbortController | null = null

const knowledgeBases = computed(() => chatResources.rawKnowledgeBases as Array<{ id: string; name: string }>)
const canGenerate = computed(() => Boolean(goal.value.trim() && knowledgeBaseId.value) && phase.value === 'form')

const typeLabel = (type: string) => (TYPE_KEYS[type] ? t(TYPE_KEYS[type]) : type)

// A route that was designed is not kept: the next dialog starts from what the
// learner typed, since that is what they may want to change.
function reset() {
  phase.value = 'form'
  design.value = null
}

// Closing while a route is being designed gives up on it, so the model is
// not asked for a path nobody will see.
function requestClose() {
  if (starting.value) return
  generation?.abort()
  visible.value = false
}

async function generate() {
  if (!canGenerate.value) return
  phase.value = 'generating'
  error.value = ''
  const request = new AbortController()
  generation = request
  try {
    const res = await draftMasteryPath({
      knowledge_base_id: knowledgeBaseId.value,
      goal: goal.value.trim(),
      name: name.value.trim() || undefined,
    }, request.signal)
    // The answer may have been on its way when the learner left: a route
    // nobody is waiting for is not kept.
    if (request.signal.aborted) return
    design.value = res.data
    phase.value = 'review'
  } catch (e) {
    phase.value = 'form'
    // A request the learner gave up on needs no explaining.
    if (!request.signal.aborted) error.value = masteryPathErrorMessage(e, t)
  } finally {
    // Only this request's own turn to end: a later one may already be running.
    if (generation === request) {
      generation = null
      if (request.signal.aborted) phase.value = 'form'
    }
  }
}

function regenerate() {
  error.value = ''
  reset()
}

async function confirm() {
  const built = design.value
  if (!built || starting.value) return
  starting.value = true
  error.value = ''
  try {
    await activateMasteryPath(built.id)
    const session = (await startMasterySession(built.id)).data
    visible.value = false
    reset()
    goal.value = ''
    knowledgeBaseId.value = ''
    name.value = ''
    emit('started', session)
  } catch (e) {
    error.value = masteryPathErrorMessage(e, t)
  } finally {
    starting.value = false
  }
}

watch(visible, async (open) => {
  if (!open) {
    // Left open on a route: it is not what the learner comes back for.
    if (phase.value === 'review') reset()
    return
  }
  error.value = ''
  if (knowledgeBases.value.length) return
  loadingBases.value = true
  try {
    await chatResources.ensureKnowledgeBases()
  } catch {
    // The form says there is nothing to choose from.
  } finally {
    loadingBases.value = false
  }
})
</script>

<style lang="less">
.t-dialog.mastery-path-dialog {
  display: flex;
  flex-direction: column;
  max-width: calc(100vw - 32px);
  max-height: calc(100dvh - 48px);
  box-sizing: border-box;
  padding: 0;
  overflow: hidden;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-xl);

  .t-dialog__header {
    flex-shrink: 0;
    padding: 20px 52px 0 24px;
  }

  .t-dialog__body {
    min-height: 0;
    padding: 12px 24px 20px;
    overflow-y: auto;
  }

  .t-dialog__footer {
    box-sizing: border-box;
    flex-shrink: 0;
    padding: 16px 24px;
    border-top: 1px solid var(--td-component-stroke);
  }

  .mastery-path__actions .t-button + .t-button {
    margin-left: 0;
  }
}
</style>

<style scoped lang="less">
.mastery-path {
  display: flex;
  flex-direction: column;
  gap: 16px;
  font-size: var(--app-text-base, 14px);
  line-height: 1.6;
  color: var(--td-text-color-primary);

  p {
    margin: 0;
  }
}

.mastery-path__heading {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 16px;
  font-weight: 600;
}

.mastery-path__close {
  position: absolute;
  top: 16px;
  right: 16px;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-secondary);
  cursor: pointer;
  transition: background var(--app-motion-base) ease, color var(--app-motion-base) ease;

  &:hover:not(:disabled) {
    background: var(--td-bg-color-container-hover);
    color: var(--td-text-color-primary);
  }

  &:focus-visible {
    outline: 2px solid var(--td-brand-color);
    outline-offset: 2px;
  }

  &:disabled {
    cursor: default;
    opacity: 0.4;
  }
}

.mastery-path__field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.mastery-path__label {
  font-weight: 500;
}

.mastery-path__hint {
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-xs, 12px);

  &.is-alert {
    color: var(--td-warning-color);
  }
}

.mastery-path__generating {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 28px 0 20px;
  text-align: center;
}

.mastery-path__route {
  padding: 12px 14px;
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
}

.mastery-path__name {
  font-weight: 600;
}

.mastery-path__description {
  margin-top: 4px;
  color: var(--td-text-color-secondary);
  white-space: pre-wrap;
}

.mastery-path__modules {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.mastery-path__module-name {
  display: flex;
  align-items: baseline;
  gap: 8px;
  font-weight: 500;
}

.mastery-path__index {
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: 50%;
  background: var(--td-brand-color);
  color: var(--td-text-color-anti);
  font-size: var(--app-text-xs, 12px);
  font-weight: 600;
}

.mastery-path__module-objective {
  margin: 2px 0 0 28px;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}

.mastery-path__objectives {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin: 6px 0 0;
  padding: 0 0 0 28px;
  list-style: none;

  li {
    display: flex;
    align-items: baseline;
    gap: 6px;
  }
}

// The two types the learner has to explain in their own words are marked.
.mastery-path__type {
  flex-shrink: 0;
  padding: 0 6px;
  border-radius: var(--app-radius-sm, 4px);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-xs, 12px);
  line-height: 18px;

  &[data-type='concept'],
  &[data-type='design'] {
    color: var(--td-brand-color);
  }
}

.mastery-path__error {
  color: var(--td-error-color);
  font-size: var(--app-text-sm);
}

.mastery-path__actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
