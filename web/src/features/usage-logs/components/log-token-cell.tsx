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
import { TooltipHint } from '@/components/ui/tooltip'

import { getLogDiscountBadge, type UserGroupMap } from '../lib/group-discount'
import type { LogOtherData } from '../types'

interface LogTokenCellProps {
  tokenName?: string | null
  group?: string | null
  other: LogOtherData | null
  groups?: UserGroupMap
  sensitiveVisible?: boolean
}

export function LogTokenCell(props: LogTokenCellProps) {
  const tokenName = props.tokenName?.trim() || ''
  const group = (props.group || props.other?.group || '').trim()
  const discountBadge = getLogDiscountBadge(props.other, group, props.groups)
  const sensitiveVisible = props.sensitiveVisible ?? true
  let displayName = '-'
  if (tokenName) {
    displayName = sensitiveVisible ? tokenName : '••••'
  }
  let displayGroup = ''
  if (group) {
    displayGroup = sensitiveVisible ? group : '••••'
  }

  return (
    <div className='flex min-w-0 flex-col items-center gap-0.5'>
      <TooltipHint
        content={sensitiveVisible ? tokenName || undefined : undefined}
      >
        <span className='block w-full max-w-48 truncate text-[12px]! @min-[48rem]/activity:text-[14px]! @min-[80rem]/activity:text-[15px]!'>
          {displayName}
        </span>
      </TooltipHint>
      {displayGroup || discountBadge != null ? (
        <span className='flex max-w-full items-center justify-center gap-1 text-[10px]! leading-none @min-[48rem]/activity:text-[12px]!'>
          {displayGroup ? (
            <TooltipHint content={sensitiveVisible ? displayGroup : undefined}>
              <span className='text-muted-foreground max-w-36 truncate text-[10px]! @min-[48rem]/activity:text-[12px]!'>
                {displayGroup}
              </span>
            </TooltipHint>
          ) : null}
          {discountBadge != null ? (
            <span className='shrink-0 rounded bg-lime-400 px-1 py-px text-[10px]! font-semibold text-black tabular-nums @min-[48rem]/activity:text-[12px]!'>
              {discountBadge}
            </span>
          ) : null}
        </span>
      ) : null}
    </div>
  )
}
