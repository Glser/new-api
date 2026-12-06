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
/** How one detection run ended. */
export type GroupIqRunStatus = 'running' | 'succeeded' | 'failed'

export type GroupIqTrigger = 'scheduled' | 'manual'

/** A detection service a target can be checked by. */
export type GroupIqProviderName = 'chanshui' | 'ztest'

/** What a detection service measures: the reasoning test alone, or a whole audit of the group. */
export type GroupIqScope = 'reasoning' | 'audit'

/** One "group + model" pair that is checked for reasoning quality. */
export type GroupIqTarget = {
  icon: string
  vendor_icon?: string
  group_description?: string
  cache_hit_rate?: number
  availability?: number
  group_ratio?: number
  price_currency?: string
  id: number
  group: string
  /** The detection service's internal identifier of the model; empty for a service that takes any model name. */
  provider_model_id: string
  /** The model name the detection service sends to this gateway. */
  model_name: string
  effort: string
  /** Attempts per check; 0 for a service that decides the attempts itself. */
  runs: number
  quiet_start: string
  quiet_end: string
  interval_minutes: number
  /** The address of the detection service. */
  provider_endpoint: string
  /** The detection service that runs the check. Empty on a target saved before there was more than one; it reads as ztest. */
  provider: GroupIqProviderName | ''
  /** What the service measures. Empty on an older target reads as the reasoning test. */
  scope: GroupIqScope | ''
  enabled: boolean
  last_run_at: number
  last_run_status: GroupIqRunStatus | ''
  created_at: number
  updated_at: number
}

/** One finished check of a target. */
export type GroupIqRun = {
  id: number
  target_id: number
  group: string
  model_name: string
  provider_model_id: string
  provider_endpoint: string
  /** The detection service that ran this check, and what it measured, as configured at the time. */
  provider: GroupIqProviderName | ''
  scope: GroupIqScope | ''
  effort: string
  status: GroupIqRunStatus
  trigger: GroupIqTrigger
  /** This check ran with a key an administrator typed in for it. The key itself is not stored. */
  manual_key: boolean
  /** The detection service's record of the check, for looking it up there. */
  provider_record_id: string
  provider_report_id?: string
  report_expires_at?: number
  question_id: string
  planned: number
  ok: number
  wrong: number
  errors: number
  /** Median reasoning tokens over the correct attempts. */
  reasoning_tokens: number
  min_reasoning_tokens: number
  max_reasoning_tokens: number
  /** Median latency of the correct attempts, in milliseconds. */
  latency_ms: number
  /** The detection service's baseline for the same model and effort. ztest gives one; chanshui does not. */
  official_ok: number
  official_graded: number
  official_reasoning: number
  official_reasoning_min: number
  official_reasoning_max: number
  official_latency_min: number
  official_latency_max: number
  /** The service's own 0-100 score of the check, when it gives one: the paper score of a reasoning test, or the total of an audit. */
  has_score?: boolean
  score: number
  /** How many tokens the check used, when the service reports it. */
  tokens: number
  error_code: string
  error_detail: string
  created_at: number
}

/** A model the detection service is able to check. */
export type GroupIqModel = {
  provider_model_id: string
  code: string
  name: string
  vendor: string
  efforts: string[]
}

/** One detection service as the configuration form offers it. */
export type GroupIqProviderOption = {
  name: GroupIqProviderName
  address: string
  /** What the service can measure. */
  scopes: GroupIqScope[]
  /** The models the service can check; empty for a service that takes any model name. */
  models: GroupIqModel[]
  /** The attempt counts the service accepts; empty for a service that decides itself. */
  run_choices: number[]
  /** The reasoning efforts the service accepts; empty for a service with no such setting. */
  efforts: string[]
}

export type GroupIqOptions = {
  /** The service a new target starts on. */
  default_provider: GroupIqProviderName
  default_scope: GroupIqScope
  providers: GroupIqProviderOption[]
  question_id: string
  min_interval: number
  max_interval: number
  /** The address of this gateway the detection service calls back. */
  gateway_address: string
  groups: string[]
  models_by_group: Record<string, string[]>
  /** Groups the root account can actually route through; the others cannot be checked. */
  checkable: Record<string, boolean>
}

/** What an administrator submits to create or edit a target. */
export type GroupIqTargetInput = {
  icon: string
  group: string
  provider: GroupIqProviderName
  scope: GroupIqScope
  provider_model_id: string
  model_name: string
  effort: string
  runs: number
  quiet_start: string
  quiet_end: string
  interval_minutes: number
  provider_endpoint: string
}

export type GroupIqTriggerResult = {
  task_id: string
  status: string
}

/** One card of the board: a target, its latest result and its recent checks, oldest first. */
export type GroupIqBoardRow = {
  target: GroupIqTarget
  run?: GroupIqRun
  history: GroupIqRun[]
}
