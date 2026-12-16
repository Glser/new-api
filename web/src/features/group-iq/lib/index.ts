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
  GroupChannelFigures,
  GroupChannelSlice,
  GroupIqBoardRow,
  GroupIqCheck,
  GroupIqGroupChecksInput,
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
  animation: (targetId: number, runId: number) =>
    [...groupIqQueryKeys.runs(targetId), runId, 'animation'] as const,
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

/** Whether a finished check carries the detection service's own 0-100 score. A retired service gave none; chanshui does. */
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

/** How many of a target's latest checks its detection report lists. */
export const HISTORY_SLOTS = 18

/** One board row: the cards that share a row tag. A row of one card is normal. */
export type BoardRowChunk = {
  /** The tag every card in this row shares, or '' for the untagged cards. */
  tag: string
  rows: GroupIqBoardRow[]
}

/**
 * Split the board's cards into rows. Every tag is one row, headed by its tag,
 * where the first card with that tag comes in the order; the untagged cards
 * are one row of their own without a heading, where the first of them comes.
 * So a card is on the row of its tag wherever in the order it has been put.
 */
export function boardRowChunks(rows: GroupIqBoardRow[]): BoardRowChunk[] {
  const chunks: BoardRowChunk[] = []
  const byTag = new Map<string, BoardRowChunk>()
  for (const row of rows) {
    const tag = row.row_tag ?? ''
    let chunk = byTag.get(tag)
    if (!chunk) {
      chunk = { tag, rows: [] }
      byTag.set(tag, chunk)
      chunks.push(chunk)
    }
    chunk.rows.push(row)
  }
  return chunks
}

/** Where a card is on the page, in the page's own coordinates. */
export type CardRect = {
  id: number
  left: number
  top: number
  right: number
  bottom: number
}

/** What a dragged card was let go over: the card, and which half of it. */
export type CardDrop = { ontoId: number; half: 'before' | 'after' }

/** How far a value is from a range; 0 when it is inside it. */
function outsideBy(value: number, low: number, high: number): number {
  if (value < low) return low - value
  if (value > high) return value - high
  return 0
}

/**
 * Which card a dragged card was let go over, read from where the cards are on
 * the page and not from a sorting library. The board is one list laid out as
 * several grids, one a row, so the order cannot be told from positions alone;
 * where the dragged card itself stopped can.
 *
 * It is the dragged card that is judged and not the pointer: the pointer
 * holds the handle in a corner of it. What is read is the dragged card's
 * middle. The row it has been carried to is the one whose cards' top edge is
 * nearest that middle's height; in that row the card it is let go over is
 * the one whose left-to-right extent holds the middle's position, or with a
 * gap between two cards, the nearer of them. It goes before that card or
 * after it by whether the middle has passed the middle of it.
 *
 * A row with no other card in it, which is to say the dragged card let go
 * over none, leaves its place in the order what it was. So does a card let
 * go back where it was picked up from: its own place in `cards` is the
 * rectangle it had before the drag, and a card whose middle is still on it
 * was not carried anywhere.
 */
export function cardDroppedOn(
  /** Every card as it stood before the drag, the dragged one included. */
  cards: readonly CardRect[],
  draggedId: number,
  /** The dragged card as it lies at the drop, following the pointer. */
  draggedNow: CardRect
): CardDrop {
  const middleX = (draggedNow.left + draggedNow.right) / 2
  const middleY = (draggedNow.top + draggedNow.bottom) / 2
  // A drag that did not get further than half a card from where it started
  // puts the card back, whatever other card its corner may have reached.
  const own = cards.find((card) => card.id === draggedId)
  if (
    own &&
    outsideBy(middleX, own.left, own.right) === 0 &&
    outsideBy(middleY, own.top, own.bottom) === 0
  ) {
    return { ontoId: draggedId, half: 'before' }
  }
  // The cards a row has, by the top edge they share, to the pixel.
  const rowsTops = [...new Set(cards.map((card) => Math.round(card.top)))].sort(
    (a, b) => a - b
  )
  if (rowsTops.length === 0) return { ontoId: draggedId, half: 'before' }
  let rowTop = rowsTops[0]
  for (const top of rowsTops) {
    if (Math.abs(top - middleY) < Math.abs(rowTop - middleY)) rowTop = top
  }
  const others = cards.filter(
    (card) => card.id !== draggedId && Math.round(card.top) === rowTop
  )
  if (others.length === 0) return { ontoId: draggedId, half: 'before' }
  // Cards of one row are told apart left to right: the one that holds the
  // middle's position, or with a gap between cards, the nearest to it.
  let onto = others[0]
  let nearest = Number.POSITIVE_INFINITY
  for (const card of others) {
    const distance = outsideBy(middleX, card.left, card.right)
    if (distance < nearest) {
      nearest = distance
      onto = card
    }
  }
  // Past the last card of the row: the dragged card is the last of that row.
  // Said as after that last card, which holds for the dragged card's own row
  // as for any other.
  const last = others.reduce((right, card) =>
    card.right > right.right ? card : right
  )
  if (middleX > last.right) return { ontoId: last.id, half: 'after' }
  const passed = middleX > (onto.left + onto.right) / 2
  return { ontoId: onto.id, half: passed ? 'after' : 'before' }
}

/**
 * What dropping a dragged card onto another does, for a board laid out in
 * rows by tag. The dragged card takes its place just before the one it was
 * dropped on, or last when it was dropped after the last card. Dropping it in
 * the row of another tag moves it to that row, which it can only be in by
 * taking that row's tag: so its tag changes with the save, and the card stays
 * where it was let go. An untagged row has no tag to take, so a card dropped
 * there keeps its own.
 *
 * Returns the new order of every card and the tags that changed, by card.
 */
export function dropOnCard(
  rows: readonly GroupIqBoardRow[],
  draggedId: number,
  ontoId: number,
  /** Let go over the front half of the card or the back half: the dragged card goes before it or after it. */
  half: 'before' | 'after' = 'before'
): { order: GroupIqBoardRow[]; tags: Map<number, string> } {
  const draggedIndex = rows.findIndex((row) => cardDragId(row) === draggedId)
  // Onto itself is a card let go where it was: nothing moves.
  if (draggedIndex < 0 || draggedId === ontoId) {
    return { order: [...rows], tags: new Map() }
  }
  const order = [...rows]
  const [dragged] = order.splice(draggedIndex, 1)
  let ontoNow = order.findIndex((row) => cardDragId(row) === ontoId)
  if (ontoNow < 0) {
    order.push(dragged)
  } else {
    if (half === 'after') ontoNow += 1
    order.splice(ontoNow, 0, dragged)
  }

  const tags = new Map<number, string>()
  const tagOf = (row: GroupIqBoardRow) => row.row_tag ?? ''
  // The row the card was dropped in is the row of the card it was dropped on.
  const at = order.indexOf(dragged)
  const onto =
    half === 'after' ? order[at - 1] : (order[at + 1] ?? order[at - 1])
  if (onto && tagOf(onto) !== '' && tagOf(onto) !== tagOf(dragged)) {
    tags.set(draggedId, tagOf(onto))
  }
  return { order, tags }
}

/**
 * The check of a group whose turn it is: the one that has gone longest
 * without a run of its own, and the one made first where two have never run
 * or last ran together. It is the rule the scheduler turns checks by, so the
 * one offered first for a manual check is the one that would run next.
 * A group without a check has none, hence undefined.
 */
export function nextCheckOf(
  checks: readonly GroupIqCheck[]
): GroupIqCheck | undefined {
  let next: GroupIqCheck | undefined
  for (const check of checks) {
    if (!check.target.enabled) continue
    if (
      next === undefined ||
      check.target.last_run_at < next.target.last_run_at ||
      (check.target.last_run_at === next.target.last_run_at &&
        check.target.id < next.target.id)
    ) {
      next = check
    }
  }
  // A group whose checks are all paused still has a check to offer.
  return next ?? checks[0]
}

/**
 * The number the board drags a card by. A card is a group and a group has no
 * id of its own, so it is dragged by the id of its first check: that is a
 * number the sortable list can hold, and it is the same from one read of the
 * board to the next. It is only for dragging; it does not stand for the group
 * anywhere else.
 */
export function cardDragId(row: GroupIqBoardRow): number {
  return row.checks[0]?.target.id ?? 0
}

/**
 * The order the gateway keeps targets in, for a new order of cards: each card
 * contributes the ids of all its checks, in the order the cards are given.
 * The gateway writes the board position onto every target, so the checks of a
 * group have to be named together, or they would drift apart into separate
 * places on the board.
 */
export function targetIdsByCards(
  rows: readonly GroupIqBoardRow[],
  cardIds: readonly number[]
): number[] {
  const cardById = new Map(rows.map((row) => [cardDragId(row), row]))
  const ids: number[] = []
  for (const cardId of cardIds) {
    const row = cardById.get(cardId)
    if (!row) continue
    for (const check of row.checks) ids.push(check.target.id)
  }
  return ids
}

/** One check of a target's history, or the absence of one. */
export type HistorySlot = {
  run?: GroupIqRun
}

/** How a check is coloured in the report, by what it found and not by how it was triggered. */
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
    case 'manxue':
      return t('Manxue pelican ride (manxue.ai)')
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

/** The four figures the channel strip can show. */
export type ChannelFigureKey =
  | 'availability'
  | 'cache_hit_rate'
  | 'tokens_per_second'
  | 'first_token_ms'

/**
 * How a figure is painted on the strip. A graded figure has bands that mean
 * the same on every channel, so its slices take the status colours. A
 * relative figure has no good or bad value (a big model is slower than a
 * small one and may be the better channel), so its slices only show how each
 * slice stands against the others of the same channel.
 */
export type ChannelFigureKind = 'graded' | 'relative'

export type ChannelFigure = {
  key: ChannelFigureKey
  kind: ChannelFigureKind
  /** For a relative figure: whether a higher value reads as better. */
  higherIsBetter: boolean
}

export const CHANNEL_FIGURES: readonly ChannelFigure[] = [
  { key: 'availability', kind: 'graded', higherIsBetter: true },
  { key: 'cache_hit_rate', kind: 'graded', higherIsBetter: true },
  { key: 'tokens_per_second', kind: 'relative', higherIsBetter: true },
  { key: 'first_token_ms', kind: 'relative', higherIsBetter: false },
]

export function channelFigureLabel(
  key: ChannelFigureKey,
  t: Translate
): string {
  switch (key) {
    case 'availability':
      return t('sec_models_availability')
    case 'cache_hit_rate':
      return t('Cache hit rate')
    case 'tokens_per_second':
      return t('TPS')
    default:
      return t('First token time')
  }
}

/** A figure's value in one slice, or `undefined` when the slice did not measure it. */
export function sliceFigure(
  slice: GroupChannelSlice | undefined,
  key: ChannelFigureKey
): number | undefined {
  const value = slice?.[key]
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined
}

/** A figure as a reader writes it: a rate in percent, a speed to one decimal, a time in ms or s. */
export function formatChannelFigure(
  key: ChannelFigureKey,
  value: number
): string {
  switch (key) {
    case 'availability':
    case 'cache_hit_rate':
      return `${Number(value.toFixed(1))}%`
    case 'tokens_per_second':
      return value.toFixed(1)
    default:
      // A mean, so not a whole number; a reader wants the time, not its decimals.
      return formatLatency(Math.round(value))
  }
}

/** A figure's value over a span, or `undefined` when the span did not measure it. */
export function spanFigure(
  span: { [K in ChannelFigureKey]?: number } | undefined,
  key: ChannelFigureKey
): number | undefined {
  const value = span?.[key]
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined
}

/**
 * The figures of the newest slice, which is the five minutes that are under
 * way. When a figure has not been measured in it yet, the newest slice that
 * did measure it stands in, as the strip's blocks carry their colour back; a
 * channel that has measured nothing has no latest figures.
 *
 * The cache hit rate is the one figure read over the whole strip instead.
 * It moves a great deal from one five-minute slice to the next, because a
 * slice holds few requests and whether they hit a cache is all or nothing per
 * request; over every slice the strip keeps it settles. The strip's blocks
 * and their popovers still show each slice on its own.
 */
export function latestFigures(
  slices: readonly GroupChannelSlice[],
  whole?: GroupChannelFigures
): GroupChannelFigures | undefined {
  const latest: GroupChannelFigures = { requests: slices.at(-1)?.requests ?? 0 }
  // Each figure is read from the newest slice that measured it, stepping back
  // through the slices until one does.
  for (const figure of CHANNEL_FIGURES) {
    if (figure.key === 'cache_hit_rate' && whole !== undefined) {
      const value = spanFigure(whole, figure.key)
      if (value !== undefined) latest[figure.key] = value
      continue
    }
    for (let step = 1; step <= slices.length; step++) {
      const value = sliceFigure(slices.at(-step), figure.key)
      if (value !== undefined) {
        latest[figure.key] = value
        break
      }
    }
  }
  return CHANNEL_FIGURES.some((figure) => latest[figure.key] !== undefined)
    ? latest
    : undefined
}

/** A figure over a span as a reader writes it, or a dash when the span did not measure it. */
export function formatSpanFigure(
  span: { [K in ChannelFigureKey]?: number } | undefined,
  key: ChannelFigureKey,
  t: Translate
): string {
  const value = spanFigure(span, key)
  return value === undefined ? t('No data') : formatChannelFigure(key, value)
}

/** The band of a graded figure, by the same thresholds as the card's state badge. */
export type ChannelSliceTone = 'good' | 'warn' | 'bad'

export function gradedTone(value: number): ChannelSliceTone {
  if (value >= availabilityHealthyMin) return 'good'
  if (value >= availabilityDegradedMin) return 'warn'
  return 'bad'
}

// How far apart the lowest and the highest of a relative figure have to be,
// as a share of the highest, before the slices are painted as differing. A
// narrower spread is the same value reaching the page with different
// rounding, and painting it as highs and lows would show changes that are
// not there.
const meaningfulSpread = 0.01

/**
 * Where a relative figure's value sits between the lowest and the highest
 * of its channel's slices, from 0 to 1. Slices whose values differ by less
 * than a meaningful share all get the middle, so a steady channel is not
 * painted as its own highs and lows.
 */
export function relativeLevel(
  value: number,
  lowest: number,
  highest: number
): number {
  if (!(highest > lowest)) return 0.5
  if (highest - lowest <= Math.abs(highest) * meaningfulSpread) return 0.5
  return (value - lowest) / (highest - lowest)
}

/** The lowest and highest value a relative figure takes over a channel's slices. */
export function figureRange(
  slices: readonly GroupChannelSlice[],
  key: ChannelFigureKey
): { lowest: number; highest: number } | undefined {
  let lowest: number | undefined
  let highest: number | undefined
  for (const slice of slices) {
    const value = sliceFigure(slice, key)
    if (value === undefined) continue
    lowest = lowest === undefined ? value : Math.min(lowest, value)
    highest = highest === undefined ? value : Math.max(highest, value)
  }
  if (lowest === undefined || highest === undefined) return undefined
  return { lowest, highest }
}

/**
 * How long a slice of the strip is, in seconds. The gateway cuts time into
 * slices of this length, and keeps a group's newest ones that hold a request:
 * neighbours on the strip can be hours apart, so a slice's length cannot be
 * read from where the next one starts.
 */
export const CHANNEL_SLICE_SECONDS = 300

/**
 * How many blocks the strip is wide. It is always this wide: a block that has
 * no slice behind it is grey, so a group with little or no data shows a strip
 * that is as long as any other and filled in from the right.
 */
export const CHANNEL_STRIP_BLOCKS = 18

/** One block of the strip: the slice it shows, or nothing when the block is grey. */
export type ChannelStripBlock =
  | { slice: GroupChannelSlice; grey: false }
  | { slice?: undefined; grey: true }

/**
 * Where the strip's ends are when a channel has no slice at all, in Unix
 * seconds. The strip is as long as any other and grey from end to end, and
 * its labels then say what span it stands for: the strip is as wide as
 * CHANNEL_STRIP_BLOCKS slices, laid back from the slice that is under way,
 * so the left end is that many slices ago and the right end is where the
 * slice under way ends. They are the same two ends a channel with data would
 * have if its slices filled the strip up to now, so a grey strip and a full
 * one line up with each other on the board.
 */
export function emptyStripSpan(nowSeconds: number): {
  from: number
  to: number
} {
  const slice = nowSeconds - (nowSeconds % CHANNEL_SLICE_SECONDS)
  return {
    from: slice - (CHANNEL_STRIP_BLOCKS - 1) * CHANNEL_SLICE_SECONDS,
    to: slice + CHANNEL_SLICE_SECONDS,
  }
}

/**
 * The strip's blocks, oldest first. The slices are the group's newest ones
 * that hold a request, and they fill the strip from the right: a group with
 * fewer slices than the strip is wide has grey blocks at its start, one for
 * each place no slice fills. So a quiet group keeps the blocks it had and the
 * grey ones do not creep forward, and a group with no request has a strip of
 * grey blocks only.
 */
export function stripBlocks(
  slices: readonly GroupChannelSlice[]
): ChannelStripBlock[] {
  const shown = slices.slice(-CHANNEL_STRIP_BLOCKS)
  const grey = CHANNEL_STRIP_BLOCKS - shown.length
  const empty: ChannelStripBlock = { grey: true }
  return [
    ...Array.from({ length: grey }, () => empty),
    ...shown.map((slice): ChannelStripBlock => ({ slice, grey: false })),
  ]
}

/** How a slice is painted under one figure: idle, one of the status bands, or a step of one hue. */
export type ChannelSliceShade =
  | { kind: 'idle' }
  | { kind: 'tone'; tone: ChannelSliceTone }
  | { kind: 'level'; step: number }

// How many steps of one hue a relative figure is painted in.
export const CHANNEL_SHADE_STEPS = 4

/** The shade of one slice under one figure. `range` is the figure's reach over the channel's own slices. */
export function sliceShade(
  slice: GroupChannelSlice,
  key: ChannelFigureKey,
  range: { lowest: number; highest: number } | undefined
): ChannelSliceShade {
  const value = sliceFigure(slice, key)
  if (value === undefined) return { kind: 'idle' }
  const figure = CHANNEL_FIGURES.find((item) => item.key === key)
  if (figure?.kind === 'graded') {
    return { kind: 'tone', tone: gradedTone(value) }
  }
  const level = relativeLevel(
    value,
    range?.lowest ?? value,
    range?.highest ?? value
  )
  // A slower first token reads as weaker, so its level is turned round.
  const strength = figure?.higherIsBetter ? level : 1 - level
  const step = Math.min(
    CHANNEL_SHADE_STEPS - 1,
    Math.floor(strength * CHANNEL_SHADE_STEPS)
  )
  return { kind: 'level', step }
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

/** The detection service a target is checked by. ztest is retired; a legacy row naming it (or naming nothing) reads as chanshui. */
export function providerOf(target: GroupIqTarget): GroupIqProviderName {
  return target.provider === 'manxue' ? 'manxue' : 'chanshui'
}

/** What a target's detection service measures. An older target reads as the reasoning test. */
export function scopeOf(target: GroupIqTarget): GroupIqScope {
  return target.scope === 'audit' ? 'audit' : 'reasoning'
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
): Pick<GroupIqTargetInput, 'model_name' | 'provider_endpoint'> {
  const provider = findProvider(options, providerName)
  return {
    model_name: '',
    provider_endpoint: provider?.address ?? '',
  }
}

export function defaultTargetInput(
  options?: GroupIqOptions
): GroupIqTargetInput {
  const provider = defaultProviderName(options)
  const scope = options?.default_scope ?? 'reasoning'
  return {
    group: '',
    icon: '',
    provider,
    scope,
    quiet_start: '02:00',
    quiet_end: '08:00',
    interval_minutes: 60,
    row_tag: '',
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
    model_name: target.model_name,
    quiet_start: target.quiet_start ?? '02:00',
    quiet_end: target.quiet_end ?? '08:00',
    interval_minutes: target.interval_minutes,
    provider_endpoint: target.provider_endpoint,
    row_tag: target.row_tag ?? '',
  }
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
      provider: z.enum(['chanshui', 'manxue']),
      scope: z.enum(['reasoning', 'audit']),
      // chanshui sends the model name to this gateway as given.
      model_name: z.string().trim(),
      quiet_start: clock,
      quiet_end: clock,
      // A free label; trimmed by the form and checked again on the server.
      row_tag: z.string().trim().max(32, t('Row tag is too long')),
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

/** The fields that belong to one check of a group, apart from those the card keeps once. */
export type GroupIqCheckFormValues = Pick<
  GroupIqTargetFormValues,
  'provider' | 'scope' | 'model_name' | 'provider_endpoint' | 'interval_minutes'
>

export type GroupIqCheckFormInput = Pick<
  GroupIqTargetFormInput,
  'provider' | 'scope' | 'model_name' | 'provider_endpoint' | 'interval_minutes'
>

/** What the card keeps once, and every check of it shares. */
const cardFields = [
  'group',
  'icon',
  'quiet_start',
  'quiet_end',
  'row_tag',
] as const

/** The form's values before anything is filled in. */
type RawGroupChecks = {
  mixed: boolean
  group: string
  icon: string
  quiet_start: string
  quiet_end: string
  row_tag: string
  checks: (GroupIqTargetFormInput & { key: string })[]
}

/** A key for a check of the form. It is only for the form: it keeps each check's fields its own while checks are added and removed. */
export function newCheckKey(): string {
  return Math.random().toString(36).slice(2, 10)
}

/**
 * The form of a group's checks. What belongs to the card, the group, the
 * icon, the row tag and the quiet hours, is written once; what belongs to a
 * check, the service, the scope, the model and the interval, is written for
 * each check in the list. `mixed` says whether the group is checked by more
 * than one: while it is off, only the first check is kept and saved.
 *
 * Each check is checked by the single-target schema. That schema also asks
 * for the card's fields, so before it runs, the card's values are written
 * into every check: the rules written for a single target then hold for each
 * check of a group without being written a second time.
 */
export function createGroupChecksSchema(
  t: (key: string, params?: Record<string, unknown>) => string,
  options: GroupIqOptions | undefined
) {
  const ofOne = createTargetSchema(t, options)
  return z
    .object({
      mixed: z.boolean(),
      checks: z.array(ofOne.extend({ key: z.string() })).min(1),
      group: z.string().trim().min(1, t('Group is required')),
      icon: z.string().trim().max(128),
      quiet_start: z.string(),
      quiet_end: z.string(),
      row_tag: z.string().trim().max(32, t('Row tag is too long')),
    })
    .superRefine((values, ctx) => {
      if (values.mixed && values.checks.length < 2) {
        ctx.addIssue({
          code: 'custom',
          path: ['checks'],
          message: t('Mixed checking needs a second check'),
        })
      }
      // The checks are those the resolver sends, which are the ones to be saved.
      const seen = new Set<string>()
      values.checks.forEach((item, index) => {
        const name = item.model_name.trim()
        if (name !== '' && seen.has(name)) {
          ctx.addIssue({
            code: 'custom',
            path: ['checks', index, 'model_name'],
            message: t('Another check of this group sends that model'),
          })
        }
        seen.add(name)
      })
    })
}

export type GroupIqGroupChecksFormValues = z.infer<
  ReturnType<typeof createGroupChecksSchema>
>

export type GroupIqGroupChecksFormInput = z.input<
  ReturnType<typeof createGroupChecksSchema>
>

/**
 * The schema as the form's resolver uses it. It fills the card's fields into
 * every check first, so that an error on a check lands on a field of the
 * check and not on a copy of the card's group the form has no input for.
 */
export function groupChecksResolver(
  t: (key: string, params?: Record<string, unknown>) => string,
  options: GroupIqOptions | undefined
) {
  const schema = createGroupChecksSchema(t, options)
  return async (raw: RawGroupChecks) => {
    // Only the checks that will be saved are looked at: with mixed checking
    // off, a second check left in the form is not sent, so a blank one must
    // not stop the first from being saved. The form's own `mixed` is passed
    // on, as it is what the schema's rule on the count rests on.
    const saved = raw.mixed
      ? (raw.checks ?? [])
      : (raw.checks ?? []).slice(0, 1)
    const filled: RawGroupChecks = {
      ...raw,
      checks: saved.map((check) => {
        const withCard = { ...check }
        for (const field of cardFields) {
          withCard[field] = raw[field] as never
        }
        return withCard
      }),
    }
    const result = await schema.safeParseAsync(filled)
    if (result.success) return { values: result.data, errors: {} }
    return {
      values: {},
      errors: result.error.issues.reduce<
        Record<string, { type: string; message: string }>
      >((errors, issue) => {
        const path = issue.path.map(String).join('.')
        // An error on a card's field is reported on the card, where its
        // input is, and not a second time on each check it was copied into.
        // The path of a check's field is checks, its place, the field.
        const field = issue.path[2]
        if (
          issue.path[0] === 'checks' &&
          cardFields.includes(field as (typeof cardFields)[number])
        ) {
          return errors
        }
        // The first error on a field is the one the form shows.
        if (errors[path] === undefined) {
          errors[path] = { type: issue.code, message: issue.message }
        }
        return errors
      }, {}),
    }
  }
}

/** The parts of a target that are one check's own. */
function checkPartOf(input: GroupIqTargetInput): GroupIqCheckFormValues {
  return {
    provider: input.provider,
    scope: input.scope,
    model_name: input.model_name,
    provider_endpoint: input.provider_endpoint,
    interval_minutes: input.interval_minutes,
  }
}

/** The form's starting values: no group, one check, mixed checking off. */
export function defaultGroupChecksInput(
  options?: GroupIqOptions
): GroupIqGroupChecksFormInput {
  const first = defaultTargetInput(options)
  return {
    mixed: false,
    checks: [{ ...first, key: newCheckKey() }],
    group: first.group,
    icon: first.icon,
    quiet_start: first.quiet_start,
    quiet_end: first.quiet_end,
    row_tag: first.row_tag,
  }
}

/**
 * The form's values for the checks a group has on the board, first check
 * first, with mixed checking on when there is more than one.
 */
export function groupChecksToInput(
  row: GroupIqBoardRow
): GroupIqGroupChecksFormInput {
  const first = row.checks[0]?.target
  const blank = defaultTargetInput()
  const group = row.group
  const checks = row.checks.map((check) => ({
    ...blank,
    ...checkPartOf(targetToInput(check.target)),
    group,
    key: newCheckKey(),
  }))
  return {
    mixed: row.checks.length > 1,
    checks:
      checks.length > 0 ? checks : [{ ...blank, group, key: newCheckKey() }],
    group,
    icon: first ? first.icon || first.vendor_icon || '' : '',
    quiet_start: first?.quiet_start ?? '02:00',
    quiet_end: first?.quiet_end ?? '08:00',
    row_tag: first?.row_tag ?? '',
  }
}

/**
 * What is sent to the gateway for the form's values. A check carries the id
 * of the board's check at its place, so the gateway knows which is which:
 * the first is the first, and one after it is new.
 */
export function groupChecksInputToRequest(
  values: GroupIqGroupChecksFormValues,
  ids: readonly number[]
): GroupIqGroupChecksInput {
  const kept = values.mixed ? values.checks : values.checks.slice(0, 1)
  return {
    group: values.group,
    icon: values.icon,
    quiet_start: values.quiet_start,
    quiet_end: values.quiet_end,
    row_tag: values.row_tag,
    checks: kept.map((check, index) => {
      const id = ids[index]
      return {
        ...(id ? { id } : {}),
        ...checkPartOf(check),
      }
    }),
  }
}

/** A blank check to add under the first, with the first check's interval and a key of its own. */
export function newCheckInput(
  intervalMinutes: number
): GroupIqTargetFormInput & { key: string } {
  const blank = defaultTargetInput()
  return { ...blank, interval_minutes: intervalMinutes, key: newCheckKey() }
}

export type GroupIqTargetFormValues = z.infer<
  ReturnType<typeof createTargetSchema>
>
export type GroupIqTargetFormInput = z.input<
  ReturnType<typeof createTargetSchema>
>
