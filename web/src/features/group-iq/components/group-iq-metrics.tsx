/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useTranslation } from 'react-i18next'

import { TooltipHint } from '@/components/ui/tooltip'

import { hasServiceScore } from '../lib'
import type { GroupIqRun, GroupIqTarget } from '../types'

function MetricTile(props: { label: string; value: string; hint?: string }) {
  return (
    <div className='bg-muted/50 min-w-0 rounded-lg px-3 py-2.5'>
      <dt className='text-muted-foreground text-xs'>
        <TooltipHint content={props.hint}>
          <span tabIndex={props.hint ? 0 : undefined}>{props.label}</span>
        </TooltipHint>
      </dt>
      <dd className='mt-1 text-xl leading-tight font-semibold tabular-nums'>
        {props.value}
      </dd>
    </div>
  )
}

function percent(value?: number): string {
  return value == null ? '—' : `${Number(value.toFixed(1))}%`
}

export function GroupIqMetrics(props: {
  target: GroupIqTarget
  run?: GroupIqRun
}) {
  const { t } = useTranslation()
  // Pausing only stops the IQ test. The cache and availability figures come
  // from the group's own traffic, so they read the same on a paused card, and
  // the test keeps showing what the latest check found.
  return (
    <dl className='grid grid-cols-3 gap-2'>
      <MetricTile
        label={t('Cache hit rate')}
        hint={t(
          'Last 60 minutes. Only successful requests with cache reads contribute to this token ratio.'
        )}
        value={percent(props.target.cache_hit_rate)}
      />
      <MetricTile
        label={t('sec_models_availability')}
        hint={t(
          'Successful requests out of all measured requests in this group over the last 60 minutes.'
        )}
        value={percent(props.target.availability)}
      />
      <MetricTile
        label={t('IQ test')}
        value={hasServiceScore(props.run) ? String(props.run.score) : '—'}
      />
    </dl>
  )
}
