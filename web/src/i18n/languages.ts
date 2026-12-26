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
export const INTERFACE_LANGUAGE_OPTIONS = [
  { code: 'zhCN', label: '简体中文' },
  { code: 'en', label: 'English' },
] as const

export type InterfaceLanguage =
  (typeof INTERFACE_LANGUAGE_OPTIONS)[number]['code']

// Browser tags and legacy saved Chinese codes all use the Simplified Chinese
// catalog. Keep this in sync with common.MatchLanguage on the server.
export function normalizeInterfaceLanguage(
  value?: string | null
): InterfaceLanguage {
  const base = value?.trim().toLowerCase().split(/[-_]/, 1)[0]
  return base === 'zh' || base === 'zhcn' || base === 'zhtw' ? 'zhCN' : 'en'
}

export const convertDetectedLanguage = normalizeInterfaceLanguage

// Intl needs the canonical language tag instead of the console's zhCN code.
export function toIntlLocale(value?: string | null): 'zh-CN' | 'en' {
  return normalizeInterfaceLanguage(value) === 'zhCN' ? 'zh-CN' : 'en'
}
