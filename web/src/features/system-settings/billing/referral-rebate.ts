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
import * as z from 'zod'

const percentage = z.number().min(0).max(100).multipleOf(0.01)
export const rebateSchema = z.object({
  first: percentage,
  repeat: percentage,
  days: z.number().int().min(0).max(36500),
})

export function parseReferralRebate(raw: string) {
  try {
    return rebateSchema.parse(JSON.parse(raw))
  } catch {
    return { first: 0, repeat: 0, days: 180 }
  }
}
