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
import { normalizeInterfaceLanguage } from '@/i18n/languages'

/**
 * Plugin / marketplace copy that may be a bare string (legacy marketplace
 * index) or a BCP-47 map. Gateway APIs always emit the map form.
 */
export type LocalizedTextValue = string | Record<string, string>

// Plugins may carry extra translations. Select only the app languages and
// fall back to the English text required by the plugin contract.
export function resolveLocalizedText(
  value: LocalizedTextValue | undefined | null,
  language: string
): string {
  if (value == null) return ''
  if (typeof value === 'string') return value
  if (typeof value !== 'object' || Array.isArray(value)) return ''

  const texts = new Map<string, string>()
  for (const [key, text] of Object.entries(value)) {
    if (typeof text !== 'string' || text.trim() === '') continue
    const locale = key.trim().replaceAll('_', '-').toLowerCase()
    if (!locale) continue
    texts.set(locale, text)
  }

  if (normalizeInterfaceLanguage(language) === 'zhCN') {
    for (const key of ['zh-cn', 'zh', 'zh-hans', 'zh-hans-cn', 'zhcn']) {
      const text = texts.get(key)
      if (text) return text
    }
  }
  return texts.get('en') ?? ''
}
