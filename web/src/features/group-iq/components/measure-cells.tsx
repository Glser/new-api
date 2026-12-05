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
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import { failureReason, formatLatency, formatTokens, hasScore } from '../lib'
import type { GroupIqRun } from '../types'

function notMeasured() {
  return <span className='text-muted-foreground'>—</span>
}

/** Median reasoning tokens of the correct attempts, with the baseline range under it. */
export function ReasoningCell(props: { run?: GroupIqRun }) {
  const { t } = useTranslation()
  const run = props.run
  if (!hasScore(run)) return notMeasured()

  let baseline: string | null = null
  if (run.official_reasoning > 0) {
    const range =
      run.official_reasoning_min > 0 &&
      run.official_reasoning_max > run.official_reasoning_min
        ? t('{{min}}–{{max}}', {
            min: formatTokens(run.official_reasoning_min),
            max: formatTokens(run.official_reasoning_max),
          })
        : formatTokens(run.official_reasoning_max)
    baseline = t('Baseline: {{range}}', { range })
  }

  return (
    <div className='flex min-w-0 flex-col gap-0.5'>
      <span className='font-medium tabular-nums'>
        {formatTokens(run.reasoning_tokens)}
      </span>
      <span className='text-muted-foreground text-xs tabular-nums'>
        {baseline ?? t('No baseline to compare')}
      </span>
    </div>
  )
}

/** Median latency of the correct attempts, with the baseline range under it. */
export function LatencyCell(props: { run?: GroupIqRun }) {
  const { t } = useTranslation()
  const run = props.run
  if (!hasScore(run)) return notMeasured()

  let baseline: string | null = null
  if (run.official_latency_min > 0 && run.official_latency_max > 0) {
    baseline = t('Baseline: {{min}}–{{max}}', {
      min: formatLatency(run.official_latency_min),
      max: formatLatency(run.official_latency_max),
    })
  }

  return (
    <div className='flex min-w-0 flex-col gap-0.5'>
      <span className='font-medium tabular-nums'>
        {formatLatency(run.latency_ms)}
      </span>
      <span className='text-muted-foreground text-xs tabular-nums'>
        {baseline ?? t('No baseline to compare')}
      </span>
    </div>
  )
}

/** Why the latest check failed, shortened with the full text on hover. */
export function FailureNote(props: { run?: GroupIqRun }) {
  const { t } = useTranslation()
  const run = props.run
  if (!run) return null
  const reason = failureReason(run)
  if (!reason) return null

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            className='text-destructive block max-w-full cursor-help truncate text-xs'
            tabIndex={0}
          />
        }
      >
        {reason}
      </TooltipTrigger>
      <TooltipContent className='max-w-[24rem] text-start'>
        {reason}
        <br />
        {t(
          'Check the gateway address, the temporary key and whether the group can route this model. Failed requests do not count as wrong answers.'
        )}
      </TooltipContent>
    </Tooltip>
  )
}
