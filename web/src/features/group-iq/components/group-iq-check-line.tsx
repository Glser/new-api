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
import { Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { CHANNEL_SLICE_SECONDS } from '../lib'
import type { GroupIqCheck } from '../types'

/**
 * The bottom-left text of a card, about how its figures are kept up to date:
 * one line whatever number of services or models check it. It always carries
 * the same mark, before a sentence that depends on the checking: when the IQ
 * checking is on it says how often the group is checked, and when it is off
 * it says how often the channel's figures are sampled, for they are read
 * either way. It carries what an administrator can do about the checking,
 * which is one switch and not one a service.
 */
export function GroupIqCheckLine(props: {
  /** Every check of the group. */
  checks: readonly GroupIqCheck[]
  /** The administrator's controls of the group's checking, as the page renders them. */
  actions?: React.ReactNode
}) {
  const { t } = useTranslation()
  const on = props.checks.some((check) => check.target.enabled)
  // The group is checked once an interval, on the shortest its checks ask for.
  const intervals = props.checks.map((check) => check.target.interval_minutes)
  const minutes = intervals.length > 0 ? Math.min(...intervals) : 0

  return (
    <div
      data-slot='group-iq-check'
      className='flex min-h-7 items-center justify-between gap-3'
    >
      <div className='text-muted-foreground flex min-w-0 items-center gap-1.5 text-xs'>
        <Info className='size-3.5 shrink-0' aria-hidden='true' />
        <span className='truncate'>
          {on
            ? t('Provider check every {{minutes}} min', { minutes })
            : t('Sampled every {{minutes}} min', {
                minutes: CHANNEL_SLICE_SECONDS / 60,
              })}
        </span>
      </div>
      {props.actions && (
        <div className='flex shrink-0 items-center gap-1.5'>
          {props.actions}
        </div>
      )}
    </div>
  )
}
