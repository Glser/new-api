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
import { cardDragId, groupIqQueryKeys, targetIdsByCards } from '../lib'
import type {
  GroupChannelFigures,
  GroupIqBoardRow,
  GroupIqCheck,
  GroupIqRun,
} from '../types'

/** How long a slice of the channel strip lasts, and so how often the board is read. */
export const BOARD_REFRESH_MS = 5 * 60 * 1000

// How long after a slice begins the read waits for its figures to have been written.
const BOARD_REFRESH_LAG_MS = 5000

/** The board: every target the signed-in user may see, each with its latest result and recent checks. */
export function useGroupIqBoard(options?: { enabled?: boolean }) {
  return useQuery({
    queryKey: groupIqQueryKeys.board(),
    queryFn: async () => {
      const response = await getGroupIqBoard()
      const data = response.data
      const runsByTarget = new Map(
        (data?.runs ?? []).map((run) => [run.target_id, run])
      )
      const historyByTarget = new Map<number, GroupIqRun[]>()
      for (const [targetId, runs] of Object.entries(data?.history ?? {})) {
        historyByTarget.set(Number(targetId), runs ?? [])
      }
      // A gateway from before the channel strip existed sends neither, so a
      // card then shows no slices rather than failing to load.
      const idleWindow: GroupChannelFigures = { requests: 0 }
      // The gateway lists targets in board order. A card is a group, so the
      // targets of one group are gathered under one card that stands where the
      // group first appears, and keep their order inside it.
      const rows: GroupIqBoardRow[] = []
      const rowByGroup = new Map<string, GroupIqBoardRow>()
      for (const target of data?.targets ?? []) {
        const check: GroupIqCheck = {
          target,
          run: runsByTarget.get(target.id),
          history: historyByTarget.get(target.id) ?? [],
        }
        const existing = rowByGroup.get(target.group)
        if (existing) {
          existing.checks.push(check)
          continue
        }
        const row: GroupIqBoardRow = {
          group: target.group,
          checks: [check],
          icon: target.icon,
          vendor_icon: target.vendor_icon,
          group_description: target.group_description,
          group_ratio: target.group_ratio,
          price_currency: target.price_currency,
          sort_order: target.sort_order,
          row_tag: target.row_tag,
          slices: data?.strip?.[String(target.id)] ?? [],
          window: data?.window_figures?.[String(target.id)] ?? idleWindow,
        }
        rowByGroup.set(target.group, row)
        rows.push(row)
      }
      return rows
    },
    enabled: options?.enabled ?? true,
    // The strip moves on one slice at every five-minute mark, so the board is
    // read again shortly after each mark rather than five minutes after the
    // last read: opening the page at 14:37 does not leave the strip a slice
    // behind until 14:42. The read waits a few seconds past the mark for the
    // figures of the finished slice to have been written.
    refetchInterval: (query) => {
      const last = query.state.dataUpdatedAt
      const now = Date.now()
      const mark = now - (now % BOARD_REFRESH_MS)
      // The first read-after-mark that is still ahead of both now and the last read.
      let next = mark + BOARD_REFRESH_LAG_MS
      if (next <= Math.max(now, last)) next += BOARD_REFRESH_MS
      return next - now
    },
    // Read again when the page comes back, so the strip is not a slice behind.
    refetchOnWindowFocus: true,
  })
}

/** The same card with another row tag: the card on the board and each of its checks, which carry the tag too. */
function withRowTag(row: GroupIqBoardRow, row_tag: string): GroupIqBoardRow {
  return {
    ...row,
    row_tag,
    checks: row.checks.map((check) => ({
      ...check,
      target: { ...check.target, row_tag },
    })),
  }
}

/**
 * Drop a dragged card: the board moves at once, the order is saved with the
 * tags the drop changed, and a failed save restores what was on the server.
 */
export function useReorderGroupIqBoard() {
  const queryClient = useQueryClient()
  return useMutation({
    // A card is a group, but the gateway keeps the order of targets: the new
    // order of cards is sent as the ids of all the checks on them, in that
    // order, so the checks of a group keep their place together. A tag that
    // changed belongs to a card, so it is written onto every check of it.
    mutationFn: async (drop: {
      cardIds: number[]
      tags: ReadonlyMap<number, string>
    }) => {
      const { cardIds, tags } = drop
      const rows = queryClient.getQueryData<GroupIqBoardRow[]>(
        groupIqQueryKeys.board()
      )
      if (!rows) return cardIds
      const ids = targetIdsByCards(rows, cardIds)
      if (ids.length === rows.flatMap((row) => row.checks).length) {
        const tagsByCheck = new Map<number, string>()
        for (const row of rows) {
          const tag = tags.get(cardDragId(row))
          if (tag === undefined) continue
          for (const check of row.checks) tagsByCheck.set(check.target.id, tag)
        }
        await reorderGroupIqTargets(ids, tagsByCheck)
      }
      return cardIds
    },
    onMutate: async (drop) => {
      const cardIds = drop.cardIds
      await queryClient.cancelQueries({ queryKey: groupIqQueryKeys.board() })
      const previous = queryClient.getQueryData<GroupIqBoardRow[]>(
        groupIqQueryKeys.board()
      )
      if (previous) {
        const byId = new Map(previous.map((row) => [cardDragId(row), row]))
        // A card moved to another row carries its new tag from the moment
        // it is let go, so the board shows it in that row before the save
        // answers, and not jumping back into its old row while it waits.
        const reordered = cardIds
          .map((id) => byId.get(id))
          .filter((row) => row != null)
          .map((row) => {
            const tag = drop.tags.get(cardDragId(row))
            return tag === undefined ? row : withRowTag(row, tag)
          })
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
