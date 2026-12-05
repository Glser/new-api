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
import { Globe2, Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Card } from '@/components/ui/card'
import { Separator } from '@/components/ui/separator'
import { TooltipHint } from '@/components/ui/tooltip'
import { PriceDiscountHint } from '@/features/pricing/components/price-discount'
import { formatPriceRatio, getPriceDiscount } from '@/features/pricing/lib/usd-price'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import {
  scopeOf,
  verdict,
  verdictLabel,
  type GroupIqVerdict,
} from '../lib'
import type { GroupIqBoardRow } from '../types'
import { GroupIqHistoryStrip } from './group-iq-history-strip'
import { GroupIqMetrics } from './group-iq-metrics'

const verdictVariant: Record<GroupIqVerdict, StatusVariant> = {
  'clearly-below': 'danger',
  'slightly-below': 'warning',
  close: 'success',
  unknown: 'neutral',
}

function effortLabel(effort: string, t: (key: string) => string): string {
  switch (effort) {
    case 'low':
      return t('Low')
    case 'medium':
      return t('Medium')
    case 'high':
      return t('High')
    case 'xhigh':
      return t('Extra high')
    default:
      return effort
  }
}

/** The state badge of the card's top-right corner. */
function GroupIqCardStatus(props: { row: GroupIqBoardRow }) {
  const { t } = useTranslation()
  const { target, run } = props.row
  if (!target.enabled) {
    return <StatusBadge label={t('Paused')} copyable={false} />
  }
  if (target.last_run_status === 'running') {
    return (
      <StatusBadge
        label={t('Checking')}
        variant='warning'
        pulse
        copyable={false}
      />
    )
  }
  if (run?.status === 'failed') {
    return <StatusBadge label={t('Failed')} variant='danger' copyable={false} />
  }
  const result = verdict(run)
  return (
    <StatusBadge
      label={verdictLabel(run, t)}
      variant={verdictVariant[result]}
      copyable={false}
    />
  )
}

type GroupIqCardProps = {
  row: GroupIqBoardRow
  actions?: React.ReactNode
  /** The administrator's controls, in the card's footer. */
  footer?: React.ReactNode
}

/** One checked group: what it is checked with, what the last checks found, and what to do about it. */
export function GroupIqCard(props: GroupIqCardProps) {
  const { t } = useTranslation()
  const { row } = props
  const { target, run } = props.row
  const icon = target.icon || target.vendor_icon
  const isAudit = scopeOf(target) === 'audit'
  const usdOfficial = target.price_currency === 'USD'
  const discount = target.group_ratio == null
    ? undefined
    : getPriceDiscount(target.group_ratio, usdOfficial)

  return (
    <Card
      size='sm'
      data-slot='group-iq-card'
      className={cn(
        'min-w-0 gap-3 ring-foreground/10',
        !target.enabled && 'opacity-80'
      )}
    >
      {/* What is checked, and how it stands */}
      <div className='flex items-start gap-3 px-4 pt-1'>
        <div className='bg-muted/60 flex size-12 shrink-0 items-center justify-center rounded-lg'>
          {icon ? (
            getLobeIcon(icon, 28)
          ) : (
            <Globe2
              className='text-muted-foreground size-7'
              aria-hidden='true'
            />
          )}
        </div>
        <div className='min-w-0 flex-1'>
          <TooltipHint content={target.group}>
            <span className='block truncate text-base leading-snug font-semibold'>
              {target.group}
            </span>
          </TooltipHint>
          {discount && (
            <PriceDiscountHint groupRatio={discount.groupRatio} usdOfficial={usdOfficial}>
              <span tabIndex={0} className='text-muted-foreground mt-1 block w-fit cursor-help text-xs tabular-nums'>
                {t('Channel discount')} x{formatPriceRatio(discount.effectiveRatio)}
              </span>
            </PriceDiscountHint>
          )}
          {(target.effort || isAudit) && (
            <div className='text-muted-foreground mt-0.5 flex flex-wrap items-center gap-1.5 text-xs'>
              {target.effort && <span>{effortLabel(target.effort, t)}</span>}
              {target.effort && isAudit && (
                <Separator orientation='vertical' className='h-3' />
              )}
              {isAudit && <span>{t('Full audit')}</span>}
            </div>
          )}
        </div>
        <GroupIqCardStatus row={row} />
      </div>

      {target.group_description && (
        <p className='text-muted-foreground ps-5.5 pe-4 text-sm leading-5 whitespace-pre-line wrap-anywhere'>
          {t(target.group_description)}
        </p>
      )}

      <div className='px-4'>
        <GroupIqMetrics target={target} run={run} />
      </div>

      <div className='px-4'>
        <GroupIqHistoryStrip history={row.history} target={target} />
      </div>

      <div className='border-border mx-4 border-t' />

      {/* What an administrator can do */}
      <div className='flex min-h-7 items-center justify-between gap-2 px-4 pb-1'>
        <div className='text-muted-foreground flex min-w-0 items-center gap-1.5 text-xs'>
          <Info className='size-3.5 shrink-0' aria-hidden='true' />
          <span className='truncate'>
            {t('Provider check every {{minutes}} min', { minutes: target.interval_minutes })}
          </span>
        </div>
        <div className='flex shrink-0 items-center gap-1.5'>
          {props.actions}
        </div>
      </div>
      {props.footer}
    </Card>
  )
}
