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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  GroupChannelFigures,
  GroupChannelSlice,
  GroupIqGroupChecksInput,
  GroupIqOptions,
  GroupIqRun,
  GroupIqTarget,
  GroupIqTargetInput,
  GroupIqTriggerResult,
} from './types'

type ApiResponse<T> = {
  success: boolean
  message?: string
  data: T
}

/** The read-only board: every target the signed-in user may see, with its latest result and recent checks. */
export async function getGroupIqBoard(): Promise<
  ApiResponse<{
    targets: GroupIqTarget[]
    runs: GroupIqRun[]
    /** Recent checks per target id, oldest first. */
    history: Record<string, GroupIqRun[]>
    /** The status window in slices per target id, oldest first. Absent from an older gateway. */
    strip?: Record<string, GroupChannelSlice[]>
    /** The four figures over that window per target id. Absent from an older gateway. */
    window_figures?: Record<string, GroupChannelFigures>
  }>
> {
  const res = await api.get('/api/group-iq/board')
  return requireServerSuccess(res.data)
}

export async function getGroupIqOptions(): Promise<
  ApiResponse<GroupIqOptions>
> {
  const res = await api.get('/api/group-iq/options')
  return requireServerSuccess(res.data)
}

export async function getGroupIqRuns(
  targetId: number
): Promise<ApiResponse<GroupIqRun[]>> {
  const res = await api.get(`/api/group-iq/board/${targetId}/runs`)
  return requireServerSuccess(res.data)
}

export async function getGroupIqAnimation(
  targetId: number,
  runId: number,
  signal: AbortSignal
): Promise<string> {
  const res = await api.get<ApiResponse<{ html: string }>>(
    `/api/group-iq/board/${targetId}/runs/${runId}/animation`,
    { signal, disableDuplicate: true, skipErrorHandler: true }
  )
  return requireServerSuccess(res.data).data.html
}

export async function addGroupIqTarget(
  input: GroupIqTargetInput
): Promise<ApiResponse<GroupIqTarget>> {
  const res = await api.post('/api/group-iq/', input)
  return requireServerSuccess(res.data)
}

export async function updateGroupIqTarget(
  targetId: number,
  input: GroupIqTargetInput
): Promise<ApiResponse<GroupIqTarget>> {
  const res = await api.put(`/api/group-iq/${targetId}`, input)
  return requireServerSuccess(res.data)
}

/** Turn the checking of a whole group on or off: every check of it is resumed or paused, and what each checks is kept. */
export async function setGroupIqChecksEnabled(
  group: string,
  enabled: boolean
): Promise<ApiResponse<null>> {
  const res = await api.put('/api/group-iq/enabled', { group, enabled })
  return requireServerSuccess(res.data)
}

/** Save every check of one group as a set: checks with an id are updated, the others are made, and the group's checks not named are removed. */
export async function saveGroupIqChecks(
  input: GroupIqGroupChecksInput
): Promise<ApiResponse<GroupIqTarget[]>> {
  const res = await api.put('/api/group-iq/checks', input)
  return requireServerSuccess(res.data)
}

/**
 * Save the order an administrator dragged the board's cards into. A card let
 * go in the row of another tag takes that row's tag, and `rowTags` holds the
 * tags that changed, by check id: they are saved with the order or not at all.
 */
export async function reorderGroupIqTargets(
  ids: number[],
  rowTags: ReadonlyMap<number, string>
): Promise<ApiResponse<null>> {
  const tags: Record<string, string> = {}
  for (const [id, tag] of rowTags) tags[String(id)] = tag
  const res = await api.put('/api/group-iq/order', { ids, row_tags: tags })
  return requireServerSuccess(res.data)
}

/**
 * Remove a group's checking with its history: every check of the group goes,
 * as the card stands for the group. The group itself is not touched.
 */
export async function deleteGroupIqChecks(
  group: string
): Promise<ApiResponse<null>> {
  const res = await api.delete('/api/group-iq/checks', { data: { group } })
  return requireServerSuccess(res.data)
}

/**
 * Queue a check. With no target id, every enabled target is checked; a key
 * can only be given for one target. The key is sent in the request body and
 * is not stored by the gateway.
 */
export async function triggerGroupIqCheck(
  targetId?: number,
  typedKey?: string
): Promise<ApiResponse<GroupIqTriggerResult>> {
  const url =
    targetId === undefined
      ? '/api/group-iq/check'
      : `/api/group-iq/${targetId}/check`
  const res =
    typedKey === undefined
      ? await api.post(url)
      : await api.post(url, { api_key: typedKey })
  return requireServerSuccess(res.data)
}
