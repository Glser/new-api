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
  BILLING_PRICING_VARS,
  CLAUDE_CACHE_CREATION_1H_MULTIPLIER,
  OPENAI_CACHE_CREATION_12H_MULTIPLIER,
} from '@/features/pricing/lib/billing-expr'
import { compileBillingExpression } from '@/features/pricing/lib/billing-expression/parser'

import type { LogOtherData } from '../types'
import {
  decodeBillingExprB64,
  getTieredBillingSummary,
  hasToolSurcharge,
} from './format'
import { isPerCallBilling } from './utils'

interface Charge {
  label: string
  count: number
  usdPrice: number
  perMillion: boolean
  // Show where ordinary input came from when the log's input includes cache hits.
  subtract?: [number, number]
}

/** Reconstruct monetary line items from the settled log, never from today's price list. */
export function getSettledCharges(
  other: LogOtherData,
  prompt: number,
  output: number,
  quotaPerUnit: number
): Charge[] | null {
  const charges: Charge[] = []
  const group =
    other.user_group_ratio != null && other.user_group_ratio !== -1
      ? other.user_group_ratio
      : other.group_ratio
  if (group == null || !Number.isFinite(group)) return null
  const read = other.cache_tokens ?? 0
  const h1 = other.cache_creation_tokens_1h ?? 0
  const h12 = other.cache_creation_tokens_12h ?? 0
  const m5 = other.cache_creation_tokens_5m ?? 0
  const write = Math.max(other.cache_creation_tokens ?? 0, m5 + h1, h12)
  // Older Claude logs predate usage_semantic. An inclusive input could not
  // have fewer tokens than its cache hits. The final quota is checked as well.
  const netInput =
    other.usage_semantic === 'anthropic' ||
    (other.usage_semantic == null && other.claude === true && read > prompt)
  const add = (
    label: string,
    count: number,
    price: number | undefined,
    perMillion = true
  ) => {
    if (count > 0) {
      charges.push({
        label,
        count,
        usdPrice: (price ?? Number.NaN) * group,
        perMillion,
      })
    }
  }
  if (other.billing_mode === 'tiered_expr') {
    const tier = getTieredBillingSummary(other, { includeUnusedPrices: true })
    if (!tier || other.usage_facts) return null
    const factor = (other.request_rules ?? []).reduce(
      (n, rule) => (rule.matched ? n * rule.multiplier : n),
      1
    )
    const fixed = tier.priceEntries.find(
      (entry) => entry.field === 'fixedPrice'
    )
    if (fixed) {
      if (fixed.unit === 'image' && other.image_count == null) return null
      add(fixed.shortLabel, other.image_count ?? 1, fixed.price * factor, false)
    } else {
      let counts = other.billing_tokens
      if (!counts) {
        // Old logs have no settlement snapshot. Use the variables of the entire
        // expression, as BuildTieredTokenParams does, not just the selected tier.
        const expr = compileBillingExpression(
          decodeBillingExprB64(other.expr_b64)
        )
        if (expr.status !== 'ready') return null
        const used = expr.variables
        if (
          (['img', 'img_cr', 'img_o', 'ai', 'ao'] as const).some((key) =>
            used.has(key)
          )
        ) {
          return null
        }
        let p = prompt
        let cc = Math.max(0, write - (netInput ? h1 : h12))
        if (netInput) {
          if (!used.has('cr')) p += read
          if (!used.has('cc1h')) cc += h1 * CLAUDE_CACHE_CREATION_1H_MULTIPLIER
          if (!used.has('cc')) p += cc
        } else {
          if (used.has('cr')) p -= read
          if (used.has('cc12h')) p -= h12
          else cc += h12 * OPENAI_CACHE_CREATION_12H_MULTIPLIER
          if (used.has('cc')) p -= write - (used.has('cc12h') ? h12 : 0)
          else if (!used.has('cc12h')) {
            p += h12 * (OPENAI_CACHE_CREATION_12H_MULTIPLIER - 1)
          }
          if (used.has('cc1h')) p -= h1
        }
        counts = {
          p: Math.max(0, p),
          c: output,
          cr: read,
          cc,
          cc1h: h1,
          cc12h: h12,
        }
      }
      for (const entry of tier.priceEntries) {
        const variable = BILLING_PRICING_VARS.find(
          (v) => v.field === entry.field
        )
        if (!variable || counts[variable.key] == null) return null
        add(entry.shortLabel, counts[variable.key], entry.price * factor)
      }
    }
  } else if (isPerCallBilling(other.model_price) && other.model_price != null) {
    add('Per-call', 1, other.model_price, false)
  } else if (other.model_ratio != null && !other.ws && !other.audio) {
    // One model-ratio unit is one quota unit per token, not always $2/M.
    const base = (other.model_ratio * 1_000_000) / quotaPerUnit
    const image = other.image_output ?? 0
    const audio = other.audio_input_seperate_price
      ? (other.audio_input_token_count ?? 0)
      : 0
    add(
      'Input',
      Math.max(0, prompt - (netInput ? 0 : read + write) - image - audio),
      base
    )
    add('Output', output, base * (other.completion_ratio ?? Number.NaN))
    add('Cache Read', read, base * (other.cache_ratio ?? Number.NaN))
    add(
      'Cache Write',
      write - h1 - h12 - m5,
      base * (other.cache_creation_ratio ?? Number.NaN)
    )
    add('Cache Write', m5, base * (other.cache_creation_ratio_5m ?? Number.NaN))
    add(
      'Cache Write (1h)',
      h1,
      base * (other.cache_creation_ratio_1h ?? Number.NaN)
    )
    add(
      'Cache Write (12h)',
      h12,
      base * (other.cache_creation_ratio_12h ?? Number.NaN)
    )
    add('Image In', image, base * (other.image_ratio ?? Number.NaN))
    add('Audio In', audio, other.audio_input_price)
  } else return null

  // Tool prices are per thousand calls; unlike model prices they do not take request-rule factors.
  if (hasToolSurcharge(other) && !other.tool_surcharges?.length) return null
  for (const tool of other.tool_surcharges ?? []) {
    add(tool.name, tool.count, tool.price / 1000, false)
  }
  const input = charges.find((item) => item.label === 'Input')
  if (!netInput && input && read > 0 && input.count === prompt - read) {
    input.subtract = [prompt, read]
  }
  return charges.length &&
    charges.every(
      (item) => Number.isFinite(item.usdPrice) && item.usdPrice >= 0
    )
    ? charges
    : null
}
