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

import { FIXED_USD_EXCHANGE_RATE } from '@/features/pricing/lib/usd-price'
import type { GroupPriceCurrency } from '@/features/pricing/types'

const VALID_GROUP_PRICE_CURRENCIES = new Set<string>(['CNY', 'USD', 'MIXED'])

/** Backend strings are untyped at the API boundary; narrow them for display. */
export function isValidGroupPriceCurrency(
  value: string | undefined
): value is GroupPriceCurrency {
  return value !== undefined && VALID_GROUP_PRICE_CURRENCIES.has(value)
}

const badgeNumber = new Intl.NumberFormat('en', {
  maximumFractionDigits: 3,
  useGrouping: false,
})

function formatBadgeValue(ratio: number): string {
  const value = badgeNumber.format(ratio)
  // A positive discount must not look like a free channel after rounding.
  return ratio > 0 && value === '0' ? '<0.001' : value
}

export function formatGroupRatio(
  ratio: number | undefined
): string | undefined {
  return ratio == null ? undefined : `x${formatBadgeValue(ratio)}`
}

export function formatUsdGroupRatioBadge(
  ratio: number | undefined
): string | undefined {
  return ratio == null
    ? undefined
    : formatGroupRatio(ratio / FIXED_USD_EXCHANGE_RATE)
}

/**
 * 按分组价格货币模式解析倍率徽章的展示值。
 * CNY/未配置 → 原始倍率；USD → ÷ 固定汇率折算（最多三位小数，不补零）。
 * 返回 null 表示该倍率不需要展示（缺省 1x 或值为空）。
 */
export function resolveGroupRatioBadgeValue(
  ratio: number | string | null | undefined,
  currencyMode: GroupPriceCurrency | undefined
): string | null {
  const numeric = typeof ratio === 'number' ? ratio : Number(ratio)
  if (!Number.isFinite(numeric)) return null
  if (numeric === 1) return null

  if (currencyMode === 'USD') {
    const badge = formatUsdGroupRatioBadge(numeric)
    return badge ? badge.slice(1) : null
  }
  return formatBadgeValue(numeric)
}
