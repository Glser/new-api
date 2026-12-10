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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import { getGroupIqBoard, reorderGroupIqTargets } from '../api'
import { groupIqQueryKeys } from '../lib'
import type { GroupIqBoardRow, GroupIqRun } from '../types'

/** The board: every target the signed-in user may see, each with its latest result and recent checks. */
export function useGroupIqBoard(options?: { enabled?: boolean }) {
  return useQuery({
    queryKey: groupIqQueryKeys.board(),
    queryFn: async () => {
      const response = await getGroupIqBoard()
      const runsByTarget = new Map(
        (response.data?.runs ?? []).map((run) => [run.target_id, run])
      )
      const historyByTarget = new Map<number, GroupIqRun[]>()
      for (const [targetId, runs] of Object.entries(
        response.data?.history ?? {}
      )) {
        historyByTarget.set(Number(targetId), runs ?? [])
      }
      return (response.data?.targets ?? []).map<GroupIqBoardRow>((target) => ({
        target,
        run: runsByTarget.get(target.id),
        history: historyByTarget.get(target.id) ?? [],
      }))
    },
    enabled: options?.enabled ?? true,
    // A scheduled check can finish at any moment, so keep the board fresh.
    refetchInterval: 15000,
  })
}

/** Drag a card to a new position: the board moves at once, the order is saved, and a failed save restores what was on the server. */
export function useReorderGroupIqBoard() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (ids: number[]) => {
      await reorderGroupIqTargets(ids)
      return ids
    },
    onMutate: async (ids) => {
      await queryClient.cancelQueries({ queryKey: groupIqQueryKeys.board() })
      const previous = queryClient.getQueryData<GroupIqBoardRow[]>(
        groupIqQueryKeys.board()
      )
      if (previous) {
        const byId = new Map(previous.map((row) => [row.target.id, row]))
        const reordered = ids
          .map((id) => byId.get(id))
          .filter((row) => row != null)
        // The board renders what it holds, so only a complete reorder
        // replaces the cache: a partial one would drop cards from view.
        if (reordered.length === previous.length) {
          queryClient.setQueryData<GroupIqBoardRow[]>(
            groupIqQueryKeys.board(),
            reordered
          )
        }
      }
      return { previous }
    },
    onError: (_error, _ids, context) => {
      if (context?.previous) {
        queryClient.setQueryData(groupIqQueryKeys.board(), context.previous)
      }
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: groupIqQueryKeys.board() })
    },
  })
}
