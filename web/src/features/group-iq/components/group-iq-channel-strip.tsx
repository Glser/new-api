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

You should obtain a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { cn } from '@/lib/utils'

import {
  CHANNEL_FIGURES,
  CHANNEL_SHADE_STEPS,
  CHANNEL_SLICE_SECONDS,
  CHANNEL_STRIP_BLOCKS,
  channelFigureLabel,
  emptyStripSpan,
  figureRange,
  formatChannelFigure,
  formatSpanFigure,
  latestFigures,
  sliceFigure,
  sliceShade,
  spanFigure,
  stripBlocks,
  type ChannelFigureKey,
  type ChannelSliceShade,
  type ChannelSliceTone,
} from '../lib'
import type { GroupChannelFigures, GroupChannelSlice } from '../types'

const toneColor: Record<ChannelSliceTone, string> = {
  good: 'bg-success',
  warn: 'bg-warning',
  bad: 'bg-destructive',
}

// The steps of one hue a relative figure is painted in, from its weakest to
// its strongest on the channel. They are written out in full, because the
// styles are generated only for class names that appear as they are.
const levelColor = [
  'bg-primary/20',
  'bg-primary/45',
  'bg-primary/70',
  'bg-primary',
]

function shadeColor(shade: ChannelSliceShade): string {
  switch (shade.kind) {
    case 'idle':
      return 'bg-border'
    case 'tone':
      return toneColor[shade.tone]
    default:
      return levelColor[shade.step] ?? levelColor[CHANNEL_SHADE_STEPS - 1]
  }
}

/** One figure of one slice as a short text, or that it was not measured. */
function sliceText(
  slice: GroupChannelSlice,
  key: ChannelFigureKey,
  t: (key: string, params?: Record<string, unknown>) => string
): string {
  const value = sliceFigure(slice, key)
  return value === undefined ? t('No data') : formatChannelFigure(key, value)
}

const timeOfDayOptions = { hour: '2-digit', minute: '2-digit' } as const

/** A moment as a clock time, as the strip's labels and the popover give one. */
function timeOfDay(seconds: number): string {
  return new Date(seconds * 1000).toLocaleTimeString([], timeOfDayOptions)
}

function isChannelFigureKey(
  value: string | undefined
): value is ChannelFigureKey {
  return CHANNEL_FIGURES.some((figure) => figure.key === value)
}

/** What one slice measured: its span, the four figures, and how many requests. */
function ChannelSliceDetails(props: {
  slice: GroupChannelSlice
  activeKey: ChannelFigureKey
}) {
  const { t } = useTranslation()
  const start = new Date(props.slice.start_ts * 1000)
  const end = new Date((props.slice.start_ts + CHANNEL_SLICE_SECONDS) * 1000)
  return (
    <div className='space-y-2'>
      <div className='text-muted-foreground text-xs tabular-nums'>
        {start.toLocaleTimeString([], timeOfDayOptions)}
        {' – '}
        {end.toLocaleTimeString([], timeOfDayOptions)}
        {props.slice.requests > 0 && (
          <span>
            {' · '}
            {t('{{count}} requests', { count: props.slice.requests })}
          </span>
        )}
      </div>
      <dl className='grid grid-cols-2 gap-x-4 gap-y-1.5'>
        {CHANNEL_FIGURES.map((figure) => (
          <div key={figure.key} className='min-w-0'>
            <dt
              className={cn(
                'text-muted-foreground truncate text-xs',
                figure.key === props.activeKey && 'text-foreground font-medium'
              )}
            >
              {channelFigureLabel(figure.key, t)}
            </dt>
            <dd className='text-sm font-medium tabular-nums'>
              {sliceText(props.slice, figure.key, t)}
            </dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

/** One block of the strip that no slice fills: grey, and it opens nothing. */
function GreyBlock() {
  return (
    <span
      aria-hidden
      className='bg-border block h-2 w-full min-w-0 rounded-[3px]'
    />
  )
}

/** One block of the strip that a slice fills, coloured by the figure shown and opening what its slice measured. */
function ChannelSliceBlock(props: {
  slice: GroupChannelSlice
  shade: ChannelSliceShade
  activeKey: ChannelFigureKey
}) {
  const { t } = useTranslation()
  const label = [
    channelFigureLabel(props.activeKey, t),
    sliceText(props.slice, props.activeKey, t),
  ].join(' · ')
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='ghost'
            aria-label={label}
            className='h-2 w-full min-w-0 rounded-[3px] border-0 p-0'
          />
        }
      >
        <span
          aria-hidden
          className={cn(
            'block h-2 w-full min-w-0 rounded-[3px]',
            shadeColor(props.shade)
          )}
        />
      </PopoverTrigger>
      <PopoverContent align='center' side='top' className='w-64'>
        <ChannelSliceDetails slice={props.slice} activeKey={props.activeKey} />
      </PopoverContent>
    </Popover>
  )
}

/**
 * The three figures the strip is not showing, as one line, so all four are
 * readable at once. A figure with no value is left out rather than shown as a
 * dash among real values.
 */
function OtherFigures(props: {
  latest: GroupChannelFigures | undefined
  activeKey: ChannelFigureKey
}) {
  const { t } = useTranslation()
  const parts = CHANNEL_FIGURES.filter(
    (figure) =>
      figure.key !== props.activeKey &&
      spanFigure(props.latest, figure.key) !== undefined
  ).map((figure) =>
    [
      channelFigureLabel(figure.key, t),
      formatSpanFigure(props.latest, figure.key, t),
    ].join(' ')
  )
  // With nothing to write the span stays, empty: it holds the left of the
  // line, so the report beside it keeps its place on every card alike.
  return <span className='truncate tabular-nums'>{parts.join(' · ')}</span>
}

/**
 * The channel's status strip: a switch over the four figures with the shown
 * figure's value beside it, a row of blocks coloured by that figure, and
 * under the blocks the other three figures and what the caller puts beside
 * them. A block that has a slice behind it opens what that slice measured.
 *
 * A figure's value is that of the newest slice that measured it, except the
 * cache hit rate, which is read over the whole of `whole`: it moves too much
 * from one five-minute slice to the next to be read off a single one.
 *
 * The row is always CHANNEL_STRIP_BLOCKS wide. The slices are the group's
 * newest ones that hold a request, and they fill the row from the right; the
 * places before them are grey. So a quiet group keeps the blocks it had, a
 * gap of hours simply does not appear, and a group with no request shows a
 * row of grey blocks. The label under each end is the time of the slice
 * there, which is what says how old the data is.
 */
export function GroupIqChannelStrip(props: {
  slices: GroupChannelSlice[]
  /** The four figures over every slice of the strip together. */
  whole?: GroupChannelFigures
  /**
   * Now, in Unix seconds, shared by every strip on the board so that strips
   * with no data all show the same span. Omitted, the strip reads the clock
   * itself.
   */
  nowSeconds?: number
  /** Shown at the end of the line under the blocks: the way into the IQ test's report. */
  report?: React.ReactNode
}) {
  const { t } = useTranslation()
  const [activeKey, setActiveKey] = useState<ChannelFigureKey>('availability')
  const range = figureRange(props.slices, activeKey)
  const latest = latestFigures(props.slices, props.whole)
  const blocks = stripBlocks(props.slices)
  const oldest = props.slices[0]
  const newest = props.slices.at(-1)
  // A strip with no slice labels the span it stands for instead, so its line
  // under the blocks is laid out like any other card's.
  const empty = emptyStripSpan(
    props.nowSeconds ?? Math.floor(Date.now() / 1000)
  )
  const from = oldest ? oldest.start_ts : empty.from
  const to = newest ? newest.start_ts + CHANNEL_SLICE_SECONDS : empty.to

  return (
    <div className='min-w-0 flex-1'>
      <div className='flex items-center justify-between gap-3'>
        <ToggleGroup
          value={[activeKey]}
          onValueChange={(values) => {
            // Pressing the figure already shown would clear the choice; it stays shown.
            const next = values.find(isChannelFigureKey)
            if (next) setActiveKey(next)
          }}
          aria-label={t('Channel figures')}
          size='sm'
          className='border-input overflow-hidden rounded border data-[size=sm]:rounded'
        >
          {CHANNEL_FIGURES.map((figure) => (
            <ToggleGroupItem
              key={figure.key}
              value={figure.key}
              className='text-muted-foreground aria-pressed:text-foreground rounded-none font-normal aria-pressed:font-medium group-data-horizontal/toggle-group:data-[spacing=0]:first:rounded-l group-data-horizontal/toggle-group:data-[spacing=0]:last:rounded-r'
            >
              {channelFigureLabel(figure.key, t)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
        <span className='text-sm font-semibold tabular-nums'>
          {formatSpanFigure(latest, activeKey, t)}
        </span>
      </div>
      <div
        role='group'
        aria-label={t(
          'The latest {{count}} slices of five minutes that hold a request',
          { count: props.slices.length }
        )}
        className='mt-1.5 grid gap-1'
        style={{
          gridTemplateColumns: `repeat(${CHANNEL_STRIP_BLOCKS}, minmax(0, 1fr))`,
        }}
      >
        {blocks.map((block, index) =>
          block.grey ? (
            // Grey blocks have no identity of their own.
            // oxlint-disable-next-line react/no-array-index-key
            <GreyBlock key={`grey-${index}`} />
          ) : (
            <ChannelSliceBlock
              key={block.slice.start_ts}
              slice={block.slice}
              shade={sliceShade(block.slice, activeKey, range)}
              activeKey={activeKey}
            />
          )
        )}
      </div>
      <div className='text-muted-foreground mt-1 flex justify-between gap-2 text-xs tabular-nums'>
        <span>{timeOfDay(from)}</span>
        <span>{timeOfDay(to)}</span>
      </div>
      <div className='text-muted-foreground mt-2 flex items-center justify-between gap-3 text-xs'>
        <OtherFigures latest={latest} activeKey={activeKey} />
        {props.report}
      </div>
    </div>
  )
}
