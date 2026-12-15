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
import type { DragEndEvent } from '@dnd-kit/core'
import { HeartPulse } from 'lucide-react'
import { useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'

import { useGroupIqBoard } from '../hooks/use-group-iq-board'
import {
  boardRowChunks,
  cardDragId,
  cardDroppedOn,
  dropOnCard,
  type CardDrop,
  type CardRect,
} from '../lib'
import type { GroupIqBoardRow } from '../types'
import { GroupIqCard } from './group-iq-card'
import { SortableCard, SortableCardGrid } from './group-iq-sortable'

type GroupIqBoardProps = {
  /** The cards to show; omit them to let the board load itself. */
  rows?: GroupIqBoardRow[]
  isLoading?: boolean
  isError?: boolean
  onRetry?: () => void
  /** The controls of a group's checking, for an administrator. */
  renderCardActions?: (row: GroupIqBoardRow) => ReactNode
  emptyState?: ReactNode
  /** Whether the cards may be dragged into a new saved order. */
  canSort?: boolean
  /** A drag that ended on another card: the new order of every card, and the tags that changed with it, by card. */
  onReorder?: (ids: number[], tags: Map<number, string>) => void
}

// items-start keeps every card at its own height, so opening the run details
// of one card does not stretch the other cards in its row.
const CARD_GRID_CLASSNAME =
  'grid items-start gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,24rem),1fr))]'

/** The board as rows of cards, one row per tag and one card per group, in the saved order. */
export function GroupIqBoard(props: GroupIqBoardProps) {
  const { t } = useTranslation()
  const boardQuery = useGroupIqBoard({ enabled: props.rows === undefined })
  const rows = props.rows ?? boardQuery.data ?? []
  const isLoading =
    props.rows === undefined ? boardQuery.isLoading : props.isLoading
  const isError = props.rows === undefined ? boardQuery.isError : props.isError
  const retry = props.rows === undefined ? boardQuery.refetch : props.onRetry
  const canSort = (props.canSort ?? false) && props.onReorder != null
  // The board's own element, to read where the cards are when a drag ends.
  // It is made before the early returns below: a hook is called every time.
  const boardRef = useRef<HTMLDivElement>(null)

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
  // The cards are laid out in rows by tag, each row headed by its tag. A drag
  // runs over the whole board, which is one list: the card let go in another
  // row is put there in the order and takes that row's tag, so it is still
  // on that row when the board is read again.
  const chunks = boardRowChunks(rows)
  // Read once per drawing of the board, so every strip with no data labels
  // the same span however many cards there are. The board is drawn again at
  // each five-minute read, so the span keeps up with the slices.
  const nowSeconds = Math.floor(Date.now() / 1000)
  const board = (
    <div ref={boardRef} className='flex flex-col gap-4'>
      {chunks.map((chunk) => (
        <div key={chunk.tag || 'untagged'}>
          {chunk.tag && (
            <div className='text-muted-foreground mb-2 text-xs font-medium'>
              {chunk.tag}
            </div>
          )}
          <div className={CARD_GRID_CLASSNAME}>
            {chunk.rows.map((row) => (
              <SortableCard
                key={row.group}
                id={cardDragId(row)}
                canDrag={canSort}
              >
                <GroupIqCard
                  row={row}
                  nowSeconds={nowSeconds}
                  renderCardActions={props.renderCardActions}
                />
              </SortableCard>
            ))}
          </div>
        </div>
      ))}
    </div>
  )
  if (!canSort || !props.onReorder) {
    return board
  }
  const handleDrop = (event: DragEndEvent) => {
    const draggedId = Number(event.active.id)
    // A drag by keyboard moves one place at a time and the library knows
    // those places, so its own answer is taken. A drag by pointer is read
    // from the page, see whereItWasLetGo.
    let drop: CardDrop | undefined
    if (isPointerEvent(event.activatorEvent)) {
      drop = whereItWasLetGo(event, boardRef.current)
    }
    if (!drop) {
      // Let go by keyboard over nothing is a drag that did not go anywhere.
      if (!event.over) return
      drop = { ontoId: Number(event.over.id), half: 'before' }
    }
    const { order, tags } = dropOnCard(rows, draggedId, drop.ontoId, drop.half)
    props.onReorder?.(order.map(cardDragId), tags)
  }
  return (
    <SortableCardGrid ids={rows.map(cardDragId)} onDrop={handleDrop}>
      {board}
    </SortableCardGrid>
  )
}

function isPointerEvent(event: Event): event is PointerEvent {
  return typeof PointerEvent !== 'undefined' && event instanceof PointerEvent
}

/**
 * Where a dragged card was let go, read from the page at that moment: every
 * card as it stood before the drag, and the dragged card as it stands now.
 * The dragged one is following the pointer, so the distance it has travelled
 * is taken off its rectangle to get the place it came from.
 */
function whereItWasLetGo(
  event: DragEndEvent,
  board: HTMLDivElement | null
): CardDrop | undefined {
  if (!board) return undefined
  const draggedId = Number(event.active.id)
  const { delta } = event
  const cards: CardRect[] = []
  let draggedNow: CardRect | undefined
  for (const element of board.querySelectorAll<HTMLElement>('[data-drag-id]')) {
    const id = Number(element.dataset.dragId)
    const rect = element.getBoundingClientRect()
    const card: CardRect = {
      id,
      left: rect.left,
      top: rect.top,
      right: rect.right,
      bottom: rect.bottom,
    }
    if (id === draggedId) {
      draggedNow = card
      cards.push({
        ...card,
        left: card.left - delta.x,
        top: card.top - delta.y,
        right: card.right - delta.x,
        bottom: card.bottom - delta.y,
      })
    } else {
      cards.push(card)
    }
  }
  // The dragged card has to be on the board to say where it was let go.
  if (!draggedNow) return undefined
  return cardDroppedOn(cards, draggedId, draggedNow)
}
