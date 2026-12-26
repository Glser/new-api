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
  SettingsStack,
  SettingsStackRow,
} from '../components/settings-form-layout'
import { ChannelAffinitySection } from '../general/channel-affinity'
import { IoNetDeploymentSettingsSection } from '../integrations/ionet-deployment-settings-section'
import { getSecuritySectionContent } from '../security/section-registry.tsx'
import type { ModelSettings, SecuritySettings } from '../types'
import { safeJsonParse } from '../utils/json-parser'
import { createSectionRegistry } from '../utils/section-registry'
import { ClaudeSettingsCard } from './claude-settings-card'
import { GeminiSettingsCard } from './gemini-settings-card'
import { GlobalSettingsCard } from './global-settings-card'
import { GrokSettingsCard } from './grok-settings-card'
import { GroupIqSettingsSection } from './group-iq-settings-section'
import { RoutingReliabilitySection } from './routing-reliability-section'
import { formatPrefixList } from './usd-price-prefixes'

export type ModelsPageSettings = ModelSettings & SecuritySettings

function formatJsonForEditor(value: string, fallback: string) {
  const raw = (value ?? '').toString().trim()
  if (!raw) return fallback
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return fallback
  }
}

const MODELS_SECTION_ALIASES = {
  'routing-reliability': 'global',
  gemini: 'global',
  claude: 'global',
  grok: 'global',
  'channel-affinity': 'global',
  'model-deployment': 'global',
  'rate-limit': 'global',
  'group-detection': 'global',
  'sensitive-words': 'global',
  ssrf: 'global',
  'token-limits': 'global',
} as const

const MODELS_SECTIONS = [
  {
    id: 'global',
    titleKey: 'Models & Routing',
    stacked: true,
    build: (settings: ModelsPageSettings) => (
      <SettingsStack>
        <GlobalSettingsCard
          defaultValues={{
            global: {
              pass_through_request_enabled:
                settings['global.pass_through_request_enabled'],
              thinking_model_blacklist: formatJsonForEditor(
                settings['global.thinking_model_blacklist'],
                '[]'
              ),
              chat_completions_to_responses_policy: formatJsonForEditor(
                settings['global.chat_completions_to_responses_policy'],
                '{}'
              ),
            },
            general_setting: {
              ping_interval_enabled:
                settings['general_setting.ping_interval_enabled'],
              ping_interval_seconds:
                settings['general_setting.ping_interval_seconds'],
              model_square_usd_price_prefixes: formatPrefixList(
                safeJsonParse<string[]>(
                  settings['general_setting.model_square_usd_price_prefixes'],
                  { fallback: [] }
                )
              ),
            },
          }}
        />
        <RoutingReliabilitySection
          defaultValues={{
            RetryTimes: settings.RetryTimes,
            ChannelDisableThreshold: settings.ChannelDisableThreshold,
            AutomaticDisableChannelEnabled:
              settings.AutomaticDisableChannelEnabled,
            AutomaticEnableChannelEnabled:
              settings.AutomaticEnableChannelEnabled,
            AutomaticDisableKeywords: settings.AutomaticDisableKeywords,
            AutomaticDisableStatusCodes: settings.AutomaticDisableStatusCodes,
            AutomaticRetryStatusCodes: settings.AutomaticRetryStatusCodes,
            'monitor_setting.auto_test_channel_enabled':
              settings['monitor_setting.auto_test_channel_enabled'],
            'monitor_setting.auto_test_channel_minutes':
              settings['monitor_setting.auto_test_channel_minutes'],
            'monitor_setting.channel_test_concurrency':
              settings['monitor_setting.channel_test_concurrency'],
            'monitor_setting.channel_test_mode':
              settings['monitor_setting.channel_test_mode'],
          }}
        />
        <SettingsStackRow>
          <GeminiSettingsCard
            groupRatio={settings.GroupRatio}
            defaultValues={{
              gemini: {
                anti_truncation_groups: safeJsonParse<string[]>(
                  settings['gemini.anti_truncation_groups'],
                  { fallback: [] }
                ),
                recover_incomplete_stop_enabled:
                  settings['gemini.recover_incomplete_stop_enabled'],
                safety_settings: settings['gemini.safety_settings'],
                version_settings: settings['gemini.version_settings'],
                supported_imagine_models:
                  settings['gemini.supported_imagine_models'],
                thinking_adapter_enabled:
                  settings['gemini.thinking_adapter_enabled'],
                thinking_adapter_budget_tokens_percentage:
                  settings['gemini.thinking_adapter_budget_tokens_percentage'],
                function_call_thought_signature_enabled:
                  settings['gemini.function_call_thought_signature_enabled'],
                remove_function_response_id_enabled:
                  settings['gemini.remove_function_response_id_enabled'],
              },
            }}
          />
          <ClaudeSettingsCard
            groupRatio={settings.GroupRatio}
            defaultValues={{
              claude: {
                anti_truncation_groups: safeJsonParse<string[]>(
                  settings['claude.anti_truncation_groups'],
                  { fallback: [] }
                ),
                recover_incomplete_end_turn_enabled:
                  settings['claude.recover_incomplete_end_turn_enabled'],
                model_headers_settings:
                  settings['claude.model_headers_settings'],
                default_max_tokens: settings['claude.default_max_tokens'],
                thinking_adapter_enabled:
                  settings['claude.thinking_adapter_enabled'],
                thinking_adapter_budget_tokens_percentage:
                  settings['claude.thinking_adapter_budget_tokens_percentage'],
              },
            }}
          />
        </SettingsStackRow>
        <GroupIqSettingsSection
          defaultValues={{
            gatewayAddress:
              settings['monitor_setting.group_iq_gateway_address'],
            retentionDays: String(
              settings['monitor_setting.group_iq_retention_days']
            ),
          }}
        />
        <SettingsStackRow>
          <GrokSettingsCard
            defaultValues={{
              'grok.violation_deduction_enabled':
                settings['grok.violation_deduction_enabled'] ?? true,
              'grok.violation_deduction_amount':
                settings['grok.violation_deduction_amount'] ?? 0.05,
            }}
          />
          <IoNetDeploymentSettingsSection
            defaultValues={{
              enabled: settings['model_deployment.ionet.enabled'],
              apiKey: settings['model_deployment.ionet.api_key'],
            }}
          />
        </SettingsStackRow>
        <ChannelAffinitySection
          defaultValues={{
            'channel_affinity_setting.enabled':
              settings['channel_affinity_setting.enabled'],
            'channel_affinity_setting.switch_on_success':
              settings['channel_affinity_setting.switch_on_success'],
            'channel_affinity_setting.keep_on_channel_disabled':
              settings['channel_affinity_setting.keep_on_channel_disabled'],
            'channel_affinity_setting.max_entries':
              settings['channel_affinity_setting.max_entries'],
            'channel_affinity_setting.default_ttl_seconds':
              settings['channel_affinity_setting.default_ttl_seconds'],
            'channel_affinity_setting.rules':
              settings['channel_affinity_setting.rules'],
          }}
        />
        <SettingsStackRow>
          {getSecuritySectionContent('rate-limit', settings)}
          {getSecuritySectionContent('sensitive-words', settings)}
        </SettingsStackRow>
        <SettingsStackRow>
          {getSecuritySectionContent('ssrf', settings)}
          {getSecuritySectionContent('token-limits', settings)}
        </SettingsStackRow>
      </SettingsStack>
    ),
  },
] as const

export type ModelSectionId = (typeof MODELS_SECTIONS)[number]['id']

const modelsRegistry = createSectionRegistry<
  ModelSectionId,
  ModelsPageSettings
>({
  sections: MODELS_SECTIONS,
  defaultSection: 'global',
  basePath: '/system-settings/models',
  urlStyle: 'path',
})

export const MODELS_SECTION_IDS = modelsRegistry.sectionIds
export const MODELS_DEFAULT_SECTION = modelsRegistry.defaultSection
export const getModelsSectionNavItems = modelsRegistry.getSectionNavItems
export const getModelsSectionContent = modelsRegistry.getSectionContent
export const getModelsSectionMeta = modelsRegistry.getSectionMeta

export function resolveModelsSectionId(section: string): ModelSectionId {
  if ((MODELS_SECTION_IDS as readonly string[]).includes(section)) {
    return section as ModelSectionId
  }

  if (section in MODELS_SECTION_ALIASES) {
    return MODELS_SECTION_ALIASES[
      section as keyof typeof MODELS_SECTION_ALIASES
    ]
  }

  return MODELS_DEFAULT_SECTION
}
