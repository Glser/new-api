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
import { HeartPulse } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'

import { useGroupIqBoard } from '../hooks/use-group-iq-board'
import { boardRowChunks } from '../lib'
import type { GroupIqBoardRow } from '../types'
import { GroupIqCard } from './group-iq-card'
import { SortableCard, SortableCardGrid } from './group-iq-sortable'

type GroupIqBoardProps = {
  /** The cards to show; omit them to let the board load itself. */
  rows?: GroupIqBoardRow[]
  isLoading?: boolean
  isError?: boolean
  onRetry?: () => void
  /** The controls of one card, for an administrator. */
  renderCardActions?: (row: GroupIqBoardRow) => ReactNode
  emptyState?: ReactNode
  /** Whether the cards may be dragged into a new saved order. */
  canSort?: boolean
  onReorder?: (ids: number[]) => void
}

// items-start keeps every card at its own height, so opening the run details
// of one card does not stretch the other cards in its row.
const CARD_GRID_CLASSNAME =
  'grid items-start gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,24rem),1fr))]'

/** The board as rows of cards: one row per row tag, one card per group. */
export function GroupIqBoard(props: GroupIqBoardProps) {
  const { t } = useTranslation()
  const boardQuery = useGroupIqBoard({ enabled: props.rows === undefined })
  const rows = props.rows ?? boardQuery.data ?? []
  const isLoading =
    props.rows === undefined ? boardQuery.isLoading : props.isLoading
  const isError = props.rows === undefined ? boardQuery.isError : props.isError
  const retry = props.rows === undefined ? boardQuery.refetch : props.onRetry
  const canSort = (props.canSort ?? false) && props.onReorder != null

  if (isLoading) {
    return <LoadingState message={t('Loading detection results...')} />
  }
  if (isError) {
    return (
      <ErrorState
        description={t('The detection results could not be loaded.')}
        onRetry={retry ? () => void retry() : undefined}
      />
    )
  }
  if (rows.length === 0) {
    return (
      props.emptyState ?? (
        <EmptyState
          icon={HeartPulse}
          title={t('No groups are being checked')}
          description={t(
            'Once an administrator adds a group and model, their reasoning check results show up here.'
          )}
        />
      )
    )
  }
  // Dragging reorders the board's flat list; the split into rows below only
  // lays the cards out, so a card dragged anywhere keeps its row tag and
  // rejoins its row wherever in the order it lands.
  const chunks = boardRowChunks(rows)
  const grid = (
    <div className='flex flex-col gap-4'>
      {chunks.map((chunk) => (
        <div key={chunk.tag || `untagged-${chunk.rows[0]?.target.id}`}>
          {chunk.tag && (
            <div className='text-muted-foreground mb-2 text-xs font-medium'>
              {chunk.tag}
            </div>
          )}
          <div className={CARD_GRID_CLASSNAME}>
            {chunk.rows.map((row) => (
              <SortableCard
                key={row.target.id}
                id={row.target.id}
                canDrag={canSort}
              >
                <GroupIqCard
                  row={row}
                  actions={props.renderCardActions?.(row)}
                />
              </SortableCard>
            ))}
          </div>
        </div>
      ))}
    </div>
  )
  if (!canSort || !props.onReorder) {
    return grid
  }
  return (
    <SortableCardGrid
      ids={rows.map((row) => row.target.id)}
      onReorder={props.onReorder}
    >
      {grid}
    </SortableCardGrid>
  )
}
