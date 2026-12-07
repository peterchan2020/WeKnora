/**
 * What a learner is told when building a mastery path fails.
 *
 * The server answers a refusal with its own message, which is English and
 * written for a log; the two a learner can act on are said in their language.
 * Everything else — a timeout, a store that is down — is the message that
 * came with it.
 */
export function masteryPathErrorMessage(
  error: unknown,
  t: (key: string) => string,
): string {
  const { status, message } = (error ?? {}) as { status?: unknown; message?: unknown }
  if (status === 404) return t('chat.mastery.errors.notFound')
  if (status === 503) return t('chat.mastery.errors.noRoute')
  return typeof message === 'string' && message.trim() ? message : t('chat.mastery.errors.failed')
}
