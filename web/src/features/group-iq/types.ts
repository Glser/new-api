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
export type GroupIqProviderName = 'chanshui' | 'manxue'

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
  /** The model name the detection service sends to this gateway. */
  model_name: string
  quiet_start: string
  quiet_end: string
  interval_minutes: number
  /** The address of the detection service. */
  provider_endpoint: string
  /** The detection service that runs the check. Empty or 'ztest' on a legacy target reads as chanshui. */
  provider: GroupIqProviderName | 'ztest' | ''
  /** What the service measures. Empty on an older target reads as the reasoning test. */
  scope: GroupIqScope | ''
  /** The board position an administrator dragged the card to. */
  sort_order: number
  /** A free label: cards that share it sit on the same board row, under a heading that is the tag. Empty is untagged. */
  row_tag: string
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
  provider_endpoint: string
  /** The detection service that ran this check, and what it measured, as configured at the time. */
  provider: GroupIqProviderName | 'ztest' | ''
  scope: GroupIqScope | ''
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
  /** Baseline figures a retired detection service reported; kept so old runs still render. */
  official_ok: number
  official_graded: number
  official_reasoning: number
  official_reasoning_min: number
  official_reasoning_max: number
  official_latency_min: number
  official_latency_max: number
  /** The service's own 0-100 score of the check, when it gives one: the paper score of a reasoning test, or the total of an audit. */
  has_score?: boolean
  has_pelican_animation?: boolean
  score: number
  /** How many tokens the check used, when the service reports it. */
  tokens: number
  error_code: string
  error_detail: string
  created_at: number
}

/** One detection service as the configuration form offers it. */
export type GroupIqProviderOption = {
  name: GroupIqProviderName
  address: string
  /** What the service can measure. */
  scopes: GroupIqScope[]
  /** The models the service can check; empty for a service that takes any model name. */
  models: string[]
}

export type GroupIqOptions = {
  /** The service a new target starts on. */
  default_provider: GroupIqProviderName
  default_scope: GroupIqScope
  providers: GroupIqProviderOption[]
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
  model_name: string
  quiet_start: string
  quiet_end: string
  interval_minutes: number
  provider_endpoint: string
  /** A row tag: cards sharing it sit on the same board row. '' is untagged. */
  row_tag: string
}

export type GroupIqTriggerResult = {
  task_id: string
  status: string
}

/** The four figures a channel's status is read from over a span of time. A figure is absent when nothing in the span could measure it. */
export type GroupChannelFigures = {
  /** Successful requests as a share of all requests, in percent. */
  availability?: number
  /** Cached tokens as a share of the input tokens of the requests that read a cache, in percent. */
  cache_hit_rate?: number
  /** Output tokens per second of generation. */
  tokens_per_second?: number
  /** The mean time to the first token of a streamed answer, in milliseconds. */
  first_token_ms?: number
  /** How many requests ended in the span; 0 means the span was idle. */
  requests: number
}

/** What is one check's own, as the gateway takes it: the service, the scope, the model and the interval. `id` names a check already on the board and is absent for one to be made. */
export type GroupIqCheckInput = Pick<
  GroupIqTargetInput,
  'provider' | 'scope' | 'model_name' | 'provider_endpoint' | 'interval_minutes'
> & { id?: number }

/** Every check of one group, sent together so that the group is saved whole or not at all. */
export type GroupIqGroupChecksInput = {
  group: string
  icon: string
  quiet_start: string
  quiet_end: string
  row_tag: string
  checks: GroupIqCheckInput[]
}

/** One slice of the channel's status window, and what it measured. */
export type GroupChannelSlice = {
  /** When the slice begins, as a Unix timestamp in seconds. */
  start_ts: number
} & GroupChannelFigures

/** One check of a group: the target that schedules it, with its latest result and its recent checks oldest first. */
export type GroupIqCheck = {
  target: GroupIqTarget
  run?: GroupIqRun
  history: GroupIqRun[]
}

/** One card of the board: a group, every check made on it, and the channel's status window in slices. */
export type GroupIqBoardRow = {
  /** The group the card is for. */
  group: string
  /** Every check of the group, in the order the board keeps. One group, however many services or models check it. */
  checks: GroupIqCheck[]
  /** The card's icon and row tag, which its checks share; the first check's are read. */
  icon: string
  vendor_icon?: string
  group_description?: string
  group_ratio?: number
  price_currency?: string
  /** The board position an administrator dragged the card to. */
  sort_order: number
  row_tag: string
  /** The status window in slices of equal length, oldest first. */
  slices: GroupChannelSlice[]
  /** The four figures over the whole of that window. The card's state badge reads these. */
  window: GroupChannelFigures
}
