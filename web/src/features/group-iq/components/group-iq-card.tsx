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
import { Globe2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { TooltipHint } from '@/components/ui/tooltip'
import { PriceDiscountHint } from '@/features/pricing/components/price-discount'
import {
  formatPriceRatio,
  getPriceDiscount,
} from '@/features/pricing/lib/usd-price'
import { getLobeIcon } from '@/lib/lobe-icon'

import { healthLabel, healthOf, type GroupIqHealth } from '../lib'
import type { GroupIqBoardRow, GroupIqCheck, GroupIqTarget } from '../types'
import { GroupIqChannelStrip } from './group-iq-channel-strip'
import { GroupIqCheckLine } from './group-iq-check-line'
import { GroupIqHistoryDialog } from './group-iq-history-dialog'

const healthVariant: Record<GroupIqHealth, StatusVariant> = {
  healthy: 'success',
  degraded: 'warning',
  down: 'danger',
  'no-data': 'neutral',
}

/**
 * The way into the IQ tests' history and results, which used to be spread
 * over the card itself. A group checked by one service opens that check's
 * report; one checked by several offers each.
 */
function GroupIqReportButton(props: { checks: GroupIqCheck[] }) {
  const { t } = useTranslation()
  const [openFor, setOpenFor] = useState<GroupIqTarget | null>(null)
  return (
    <>
      <Button
        size='sm'
        variant='outline'
        onClick={() => setOpenFor(props.checks[0]?.target ?? null)}
      >
        {t('Detection report')}
      </Button>
      {openFor && (
        <GroupIqHistoryDialog
          target={openFor}
          history={
            props.checks.find((check) => check.target.id === openFor.id)
              ?.history ?? []
          }
          onOpenChange={(open) => {
            if (!open) setOpenFor(null)
          }}
        />
      )}
    </>
  )
}

/**
 * The state badge of the card's top-right corner: how available the group was
 * over the last hour. Pausing the IQ test says nothing about the group itself,
 * so a paused card is graded like any other.
 */
function GroupIqCardStatus(props: { row: GroupIqBoardRow }) {
  const { t } = useTranslation()
  const health = healthOf(props.row.window.availability)
  return (
    <StatusBadge
      label={healthLabel(health, t)}
      variant={healthVariant[health]}
      copyable={false}
    />
  )
}

type GroupIqCardProps = {
  row: GroupIqBoardRow
  /** Now, in Unix seconds, the same for every card on the board; the strip labels the span it stands for when the channel has no data. */
  nowSeconds?: number
  /** The administrator's controls of the group's checking: the page says what they are and who may use them. */
  renderCardActions?: (row: GroupIqBoardRow) => React.ReactNode
}

/** One channel: how it stood over its status window, and every check made on it. */
export function GroupIqCard(props: GroupIqCardProps) {
  const { t } = useTranslation()
  const { row } = props
  const icon = row.icon || row.vendor_icon
  const usdOfficial = row.price_currency === 'USD'
  const discount =
    row.group_ratio == null
      ? undefined
      : getPriceDiscount(row.group_ratio, usdOfficial)

  return (
    <Card
      size='sm'
      data-slot='group-iq-card'
      className='ring-foreground/10 min-w-0 gap-3'
    >
      {/* What is checked, and how it stands. The header's end is kept clear
          when a drag handle sits in the card's top-right corner: the wrapper
          says so with its data attribute, and the badge then stops short. */}
      <div className='flex items-start gap-3 px-4 pt-1 in-data-[has-drag-handle]:pe-11'>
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
          <TooltipHint content={row.group}>
            <span className='block truncate text-base leading-snug font-semibold'>
              {row.group}
            </span>
          </TooltipHint>
          {/* The line under the title is on every card, so cards are as tall
              as each other with or without a discount. The card's row tag is
              not repeated here: the heading of its row already says it. */}
          <div className='mt-1 flex h-4 min-w-0 items-center text-xs'>
            {discount && (
              <PriceDiscountHint
                groupRatio={discount.groupRatio}
                usdOfficial={usdOfficial}
              >
                <span
                  tabIndex={0}
                  className='text-muted-foreground block w-fit shrink-0 cursor-help tabular-nums'
                >
                  {t('Channel discount')} x
                  {formatPriceRatio(discount.effectiveRatio)}
                </span>
              </PriceDiscountHint>
            )}
          </div>
        </div>
        <GroupIqCardStatus row={row} />
      </div>

      {/* Two description lines are reserved on every card, so cards without
          one are as tall as the rest; more is cut off and read on hover. */}
      <TooltipHint
        content={row.group_description ? t(row.group_description) : undefined}
      >
        <p className='text-muted-foreground line-clamp-2 min-h-10 ps-5.5 pe-4 text-sm leading-5 wrap-anywhere whitespace-pre-line'>
          {row.group_description ? t(row.group_description) : ''}
        </p>
      </TooltipHint>

      {/* The channel's own status window: its figures over the window and a block per
          slice. None of it depends on the IQ test, so it reads the same on a
          card whose test is off; the test's results are in the report. */}
      <div className='px-4'>
        <GroupIqChannelStrip
          slices={row.slices}
          whole={row.window}
          nowSeconds={props.nowSeconds}
          report={<GroupIqReportButton checks={row.checks} />}
        />
      </div>

      {/* What is checked, and what an administrator can do about it. A group
          has one line whatever number of services or models check it: mixed
          checking is one check that turns over between them, so it has one
          switch and not one a service. */}
      <div className='border-border mx-4 border-t' />
      <div className='px-4 pb-1'>
        <GroupIqCheckLine
          checks={row.checks}
          actions={props.renderCardActions?.(row)}
        />
      </div>
    </Card>
  )
}
