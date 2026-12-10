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

export async function setGroupIqTargetEnabled(
  targetId: number,
  enabled: boolean
): Promise<ApiResponse<null>> {
  const res = await api.put(`/api/group-iq/${targetId}/enabled`, { enabled })
  return requireServerSuccess(res.data)
}

/** Save the order an administrator dragged the board's cards into. */
export async function reorderGroupIqTargets(
  ids: number[]
): Promise<ApiResponse<null>> {
  const res = await api.put('/api/group-iq/order', { ids })
  return requireServerSuccess(res.data)
}

export async function deleteGroupIqTarget(
  targetId: number
): Promise<ApiResponse<null>> {
  const res = await api.delete(`/api/group-iq/${targetId}`)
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
