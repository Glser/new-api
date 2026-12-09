/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import * as z from 'zod'

import type {
  GroupIqModel,
  GroupIqOptions,
  GroupIqProviderName,
  GroupIqProviderOption,
  GroupIqRun,
  GroupIqScope,
  GroupIqTarget,
  GroupIqTargetInput,
} from '../types'

export const groupIqQueryKeys = {
  all: ['group-iq'] as const,
  board: () => [...groupIqQueryKeys.all, 'board'] as const,
  options: () => [...groupIqQueryKeys.all, 'options'] as const,
  runLists: () => [...groupIqQueryKeys.all, 'runs'] as const,
  runs: (targetId: number) =>
    [...groupIqQueryKeys.runLists(), targetId] as const,
}

export const GROUP_IQ_RESOURCE = 'group_iq'

/** A failed check's reason: the code the detection service recorded, or why the submission was refused. */
export function failureReason(run: GroupIqRun): string {
  if (run.status !== 'failed') return ''
  return (run.error_detail || run.error_code || '').trim()
}

/** A scored run is one that finished and graded at least one attempt. */
export function hasScore(run?: GroupIqRun): run is GroupIqRun {
  return !!run && run.status === 'succeeded' && run.ok + run.wrong > 0
}

/** Whether a finished check carries the detection service's own 0-100 score. ztest gives none; chanshui does. */
export function hasServiceScore(run?: GroupIqRun): run is GroupIqRun {
  return (
    !!run &&
    run.status === 'succeeded' &&
    (run.has_score === true || run.score > 0)
  )
}

/** Whether a check was a whole audit rather than the reasoning test alone. */
export function isAudit(run?: { scope: GroupIqScope | '' }): boolean {
  return run?.scope === 'audit'
}

/** A latency in milliseconds, as "412 ms" or "4.1 s". */
export function formatLatency(ms: number): string {
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`
}

/** A token count with thousands separators. */
export function formatTokens(value: number): string {
  return value.toLocaleString()
}

/** How the group's result compares with the detection service's baseline. */
export type GroupIqVerdict =
  | 'clearly-below'
  | 'slightly-below'
  | 'close'
  | 'unknown'

// The same thresholds the detection service uses on its own result page: a
// correctness rate at least 30 points under the baseline is clearly below it,
// at least 10 points is slightly below it, and anything else is close.
const clearlyBelowPoints = 30
const slightlyBelowPoints = 10

// For a check the service scores out of 100 itself, there is no baseline to
// compare with. These are the bands its own site uses to colour a score: 85
// and up is fine, 60 and up is worth a look, and below that is poor.
const scoreGood = 85
const scoreFair = 60

function correctnessPercent(run: GroupIqRun): number {
  return Math.round((run.ok * 100) / (run.ok + run.wrong))
}

function baselinePercent(run: GroupIqRun): number | null {
  if (!run.official_graded) return null
  return Math.round((run.official_ok * 100) / run.official_graded)
}

export function verdict(run?: GroupIqRun): GroupIqVerdict {
  if (!run || run.status !== 'succeeded') {
    return 'unknown'
  }
  // A service that scores the check itself has no baseline: the score is
  // what the verdict rests on.
  if (run.has_score || run.score > 0) {
    if (run.score >= scoreGood) return 'close'
    if (run.score >= scoreFair) return 'slightly-below'
    return 'clearly-below'
  }
  const baseline = baselinePercent(run)
  if (baseline === null || run.ok + run.wrong === 0) return 'unknown'
  const gap = baseline - correctnessPercent(run)
  if (gap >= clearlyBelowPoints) return 'clearly-below'
  if (gap >= slightlyBelowPoints) return 'slightly-below'
  return 'close'
}

export function formatTimestamp(seconds: number): string {
  if (!seconds) return '—'
  return new Date(seconds * 1000).toLocaleString()
}

/** How many earlier checks a board card draws in its strip. */
export const HISTORY_SLOTS = 18

/** One block of a card's strip of recent checks. */
export type HistorySlot = {
  run?: GroupIqRun
}

/**
 * The strip of recent checks, oldest first. A target with fewer checks than
 * the strip is wide leaves empty blocks at its start, so the newest check is
 * always the rightmost block and strips of different targets line up.
 */
export function historySlots(history: GroupIqRun[]): HistorySlot[] {
  const newest = history.slice(-HISTORY_SLOTS)
  const padding = Array.from({ length: HISTORY_SLOTS - newest.length }, () => ({
    run: undefined,
  }))
  return [...padding, ...newest.map((run) => ({ run }))]
}

/** How a strip block is coloured: by what the check found, not by how it was triggered. */
export type HistoryTone =
  | 'pass'
  | 'warn'
  | 'fail'
  | 'error'
  | 'unrated'
  | 'running'
  | 'empty'

export function historyTone(slot: HistorySlot): HistoryTone {
  const run = slot.run
  if (!run) return 'empty'
  if (run.status === 'running') return 'running'
  if (run.status === 'failed') return 'error'
  // The same thresholds as the verdict, so the strip agrees with the headline.
  switch (verdict(run)) {
    case 'close':
      return 'pass'
    case 'slightly-below':
      return 'warn'
    case 'clearly-below':
      return 'fail'
    default:
      return 'unrated'
  }
}

/** How a detection service is named in the console. Both are Chinese services; the English names their own sites use come first outside Chinese. */
export function providerLabel(
  provider: GroupIqProviderName,
  t: Translate
): string {
  switch (provider) {
    case 'chanshui':
      return t('Chanshui (chanshui.dev)')
    case 'ztest':
      return t('Ztest (ztest.ai)')
  }
}

// The same bands as the performance page's success rate, so "healthy" means
// the same availability everywhere in the console.
const availabilityHealthyMin = 90
const availabilityDegradedMin = 70

/** How the group's availability over the last hour stands. */
export type GroupIqHealth = 'healthy' | 'degraded' | 'down' | 'no-data'

/** Grade a group's availability. `undefined` means the group had no measured request. */
export function healthOf(availability?: number): GroupIqHealth {
  if (availability == null || !Number.isFinite(availability)) {
    return 'no-data'
  }
  if (availability >= availabilityHealthyMin) return 'healthy'
  if (availability >= availabilityDegradedMin) return 'degraded'
  return 'down'
}

/** The state badge of a card: how available the group was over the last hour. */
export function healthLabel(health: GroupIqHealth, t: Translate): string {
  switch (health) {
    case 'healthy':
      return t('Healthy')
    case 'degraded':
      return t('Degraded')
    case 'down':
      return t('Down')
    default:
      return t('No data')
  }
}

/** The state badge of a check: what the latest check says about the group's reasoning. */
export function verdictLabel(
  run: GroupIqRun | undefined,
  t: Translate
): string {
  switch (verdict(run)) {
    case 'unknown':
      return t('Not checked yet')
    // A check the service scores itself has no baseline to be close to or
    // below, so the badge names the band the score is in.
    case 'close':
      if (hasServiceScore(run)) return t('Score is good')
      return t('Close to baseline')
    case 'slightly-below':
      if (hasServiceScore(run)) return t('Score is fair')
      return t('Slightly below baseline')
    case 'clearly-below':
      if (hasServiceScore(run)) return t('Score is poor')
      return t('Clearly below baseline')
  }
}

/** The headline in words, for a card of a group that has a result. */
export function headline(
  run: GroupIqRun | undefined,
  t: (key: string, params?: Record<string, unknown>) => string
): string {
  // A service that scores the check itself: the score is the headline, with
  // what it rests on. A whole audit is scored across everything it looked
  // at, so its reasoning paper is not quoted.
  if (hasServiceScore(run)) {
    if (isAudit(run)) {
      return t('Audit score {{score}} out of 100.', { score: run.score })
    }
    const answered = run.ok + run.wrong
    if (answered === 0) {
      return t('Score {{score}} out of 100.', { score: run.score })
    }
    return t(
      'Score {{score}} out of 100, {{ok}} of {{answered}} questions right.',
      {
        score: run.score,
        ok: run.ok,
        answered,
      }
    )
  }
  switch (verdict(run)) {
    case 'close':
      return t('Reasoning is close to the official baseline.')
    case 'slightly-below':
      return t('Reasoning is a little below the official baseline.')
    case 'clearly-below':
      return t('Reasoning is clearly below the official baseline.')
    default:
      return t('No result to compare with the baseline yet.')
  }
}

type Translate = (key: string, params?: Record<string, unknown>) => string

/** One detection service by name, as the options list it. */
export function findProvider(
  options: GroupIqOptions | undefined,
  provider: GroupIqProviderName
): GroupIqProviderOption | undefined {
  return options?.providers.find((item) => item.name === provider)
}

/** The detection service a target is checked by. A target from before there was more than one reads as ztest. */
export function providerOf(target: GroupIqTarget): GroupIqProviderName {
  return target.provider === '' ? 'ztest' : target.provider
}

/** What a target's detection service measures. An older target reads as the reasoning test. */
export function scopeOf(target: GroupIqTarget): GroupIqScope {
  return target.scope === 'audit' ? 'audit' : 'reasoning'
}

/** The attempt counts a detection service accepts. ztest accepts a short list, not a range; a service that decides its own attempts has none, which is an empty list and not a missing one. The fallback is only for before the options have loaded. */
export function runChoices(
  provider: GroupIqProviderOption | undefined
): number[] {
  if (provider) return provider.run_choices
  return [1, 3, 5]
}

/** The service a new target starts on, and the first one listed when the options have not loaded. */
function defaultProviderName(
  options: GroupIqOptions | undefined
): GroupIqProviderName {
  if (options?.default_provider) return options.default_provider
  return options?.providers[0]?.name ?? 'chanshui'
}

/** The form values for a detection service: what it can check, and a first valid choice of each. */
export function providerFormDefaults(
  options: GroupIqOptions | undefined,
  providerName: GroupIqProviderName
): Pick<
  GroupIqTargetInput,
  'provider_model_id' | 'model_name' | 'effort' | 'runs' | 'provider_endpoint'
> {
  const provider = findProvider(options, providerName)
  const choices = runChoices(provider)
  return {
    provider_model_id: '',
    model_name: '',
    effort: '',
    runs: choices.includes(3) ? 3 : (choices[0] ?? 0),
    provider_endpoint: provider?.address ?? '',
  }
}

export function defaultTargetInput(
  options: GroupIqOptions
): GroupIqTargetInput {
  const provider = defaultProviderName(options)
  const scope = options.default_scope ?? 'reasoning'
  return {
    group: '',
    icon: '',
    provider,
    scope,
    quiet_start: '02:00',
    quiet_end: '08:00',
    interval_minutes: 60,
    ...providerFormDefaults(options, provider),
  }
}

/** Copy an existing target into the shape the edit form edits. */
export function targetToInput(target: GroupIqTarget): GroupIqTargetInput {
  return {
    group: target.group,
    icon: target.icon || target.vendor_icon || '',
    provider: providerOf(target),
    scope: scopeOf(target),
    provider_model_id: target.provider_model_id,
    model_name: target.model_name,
    effort: target.effort,
    runs: target.runs,
    quiet_start: target.quiet_start ?? '02:00',
    quiet_end: target.quiet_end ?? '08:00',
    interval_minutes: target.interval_minutes,
    provider_endpoint: target.provider_endpoint,
  }
}

/** Find the model entry behind a target, for its display name and efforts. */
export function findModel(
  options: GroupIqOptions | undefined,
  providerName: GroupIqProviderName,
  providerModelId: string
): GroupIqModel | undefined {
  return findProvider(options, providerName)?.models.find(
    (item) => item.provider_model_id === providerModelId
  )
}

export function createTargetSchema(
  t: (key: string, params?: Record<string, unknown>) => string,
  options: GroupIqOptions | undefined
) {
  const clock = z
    .string()
    .regex(/^([01]\d|2[0-3]):[0-5]\d$/, t('Enter a time in HH:MM format'))
  const minInterval = options?.min_interval ?? 10
  const maxInterval = options?.max_interval ?? 43200
  const intervalMessage = t(
    'Check interval must be between {{min}} and {{max}} minutes',
    { min: minInterval, max: maxInterval }
  )
  return z
    .object({
      icon: z.string().trim().max(128),
      group: z.string().trim().min(1, t('Group is required')),
      provider: z.enum(['chanshui', 'ztest']),
      scope: z.enum(['reasoning', 'audit']),
      provider_model_id: z.string(),
      // chanshui sends the model name to this gateway as given; ztest names
      // the model by its own id and leaves this empty in the form.
      model_name: z.string().trim(),
      effort: z.string(),
      runs: z.coerce.number().int(),
      quiet_start: clock,
      quiet_end: clock,
      interval_minutes: z.coerce
        .number()
        .int(t('Enter a whole number'))
        .min(minInterval, intervalMessage)
        .max(maxInterval, intervalMessage),
      provider_endpoint: z.string(),
    })
    .superRefine((values, ctx) => {
      const provider = findProvider(options, values.provider)
      // What one service may be asked to measure is checked here as well as
      // on the server, so the form says so before a request is made.
      if (provider && !provider.scopes.includes(values.scope)) {
        ctx.addIssue({
          code: 'custom',
          path: ['scope'],
          message: t('This detection service cannot measure that'),
        })
      }
      if (values.provider === 'ztest') {
        if (!values.provider_model_id) {
          ctx.addIssue({
            code: 'custom',
            path: ['provider_model_id'],
            message: t('Model is required'),
          })
        }
        if (!values.effort) {
          ctx.addIssue({
            code: 'custom',
            path: ['effort'],
            message: t('Reasoning effort is required'),
          })
        }
        const choices = runChoices(provider)
        const runsMessage = t('Attempts per check must be one of {{choices}}', {
          choices: choices.join(', '),
        })
        if (!choices.includes(values.runs)) {
          ctx.addIssue({
            code: 'custom',
            path: ['runs'],
            message: runsMessage,
          })
        }
        return
      }
      if (values.model_name === '') {
        ctx.addIssue({
          code: 'custom',
          path: ['model_name'],
          message: t('Model is required'),
        })
      }
      if (values.model_name.length > 255) {
        ctx.addIssue({
          code: 'custom',
          path: ['model_name'],
          message: t('Model name is too long'),
        })
      }
    })
}

export type GroupIqTargetFormValues = z.infer<
  ReturnType<typeof createTargetSchema>
>
export type GroupIqTargetFormInput = z.input<
  ReturnType<typeof createTargetSchema>
>
