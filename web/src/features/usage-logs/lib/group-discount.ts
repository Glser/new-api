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
import {
  isValidGroupPriceCurrency,
  resolveGroupRatioBadgeValue,
} from '@/features/plaza/lib/group-ratio'

import type { LogOtherData } from '../types'

type UserGroupInfo = {
  desc: string
  ratio: number | string
  price_currency?: string
}
export type UserGroupMap = Record<string, UserGroupInfo>

function parseConfiguredRatio(
  value: number | string | undefined
): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) return value
  if (typeof value === 'string' && value.trim()) {
    const parsed = Number(value)
    if (Number.isFinite(parsed)) return parsed
  }
  return null
}

export function getGroupRatio(
  other: LogOtherData | null,
  group: string,
  groups: UserGroupMap
): number | null {
  const userGroupRatio = other?.user_group_ratio
  if (
    userGroupRatio != null &&
    userGroupRatio !== -1 &&
    Number.isFinite(userGroupRatio)
  ) {
    return userGroupRatio
  }
  const groupRatio = other?.group_ratio
  if (groupRatio != null && Number.isFinite(groupRatio)) {
    return groupRatio
  }
  return parseConfiguredRatio(groups[group]?.ratio)
}

export function getLogDiscountBadge(
  other: LogOtherData | null,
  group: string,
  groups: UserGroupMap | undefined
): string | null {
  const ratio = getGroupRatio(other, group, groups ?? {})
  if (ratio == null || ratio < 0) return null
  const currency = groups?.[group]?.price_currency
  const value = resolveGroupRatioBadgeValue(
    ratio,
    isValidGroupPriceCurrency(currency) ? currency : undefined
  )
  return value != null && value !== '1' ? `x${value}` : null
}
