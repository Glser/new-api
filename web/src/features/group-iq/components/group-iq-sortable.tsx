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
  DndContext,
  KeyboardSensor,
  PointerSensor,
  useSensor,
  useSensors,
  type CollisionDetection,
  type DragEndEvent,
} from '@dnd-kit/core'
import {
  SortableContext,
  rectSortingStrategy,
  sortableKeyboardCoordinates,
  useSortable,
} from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import { GripVertical } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

import { cardDroppedOn, type CardRect } from '../lib'

/**
 * A board card that can be dragged to another position. The card itself is
 * the children; this wrapper only owns the drag handle and the move to where
 * the card is let go. Nothing is made of the dragged card: it looks as it
 * always does and follows the pointer exactly. The other cards, when they
 * step aside, take their new place in one short move.
 */
export function SortableCard(props: {
  id: number
  canDrag: boolean
  children: ReactNode
}) {
  const { t } = useTranslation()
  const { attributes, listeners, setNodeRef, transform, transition, active } =
    useSortable({
      id: props.id,
      // The dragged card follows the pointer with no transition, as the
      // library means it to. The others, stepping aside, take one short move:
      // the library's own 200 ms ease reads as a lazy slide, and none at all
      // as a jump of a whole card's width.
      transition: { duration: 100, easing: 'cubic-bezier(0.2, 0, 0, 1)' },
    })
  const isDragging = active?.id === props.id

  return (
    <div
      ref={setNodeRef}
      style={{ transform: CSS.Translate.toString(transform), transition }}
      // The group is on this wrapper and not on the card: the handle is the
      // card's sibling, so a hover on the card reaches it only through a
      // group that holds them both. The attribute says there is a handle,
      // which is what the card's header keeps a corner clear for.
      data-has-drag-handle={props.canDrag ? '' : undefined}
      // Which card this is, for the board to read the cards' places at a drop.
      data-drag-id={props.canDrag ? props.id : undefined}
      // z-10 is what keeps the dragged card above the others, not a look.
      className={cn('group/giq-card relative min-w-0', isDragging && 'z-10')}
    >
      {props.canDrag && (
        <button
          type='button'
          // The card's top-right corner is the handle's: the state badge in
          // the header leaves it a place (pe-7 on the header).
          className='text-muted-foreground hover:text-foreground absolute top-2 right-2 z-20 hidden cursor-grab touch-none rounded-md p-1 opacity-0 transition-opacity group-hover/giq-card:opacity-100 focus-visible:opacity-100 sm:block'
          aria-label={t('Drag to reorder')}
          // For the board to find the handle and say where the pointer is at a drop.
          data-drag-handle=''
          {...attributes}
          {...listeners}
        >
          <GripVertical className='size-4' aria-hidden='true' />
        </button>
      )}
      {props.children}
    </div>
  )
}

/**
 * The board's cards as a sortable area. Only an administrator who may write
 * drags (the board passes canDrag per card): the order is saved for everyone,
 * so an unprivileged drag would be a silent no-op on reload.
 *
 * Which card the dragged one is over is the board's rule and not the
 * library's, at every move of the drag as at the end of it. So the other
 * cards step aside exactly as far as the dragged card will go when let go:
 * what is shown while dragging is where it lands. The end of the drag is
 * handed to the board as it is; what the drop does to the order and to the
 * card's row is the board's to say.
 */
export function SortableCardGrid(props: {
  ids: number[]
  onDrop: (event: DragEndEvent) => void
  children: ReactNode
}) {
  const sensors = useSensors(
    useSensor(PointerSensor, {
      // A small threshold so a click on the card's own controls still works.
      activationConstraint: { distance: 4 },
    }),
    useSensor(KeyboardSensor, {
      coordinateGetter: sortableKeyboardCoordinates,
    })
  )

  const handleDragEnd = (event: DragEndEvent) => props.onDrop(event)

  return (
    <DndContext
      sensors={sensors}
      collisionDetection={cardUnderDragged}
      onDragEnd={handleDragEnd}
    >
      <SortableContext items={props.ids} strategy={rectSortingStrategy}>
        {props.children}
      </SortableContext>
    </DndContext>
  )
}

/**
 * Says which card the dragged card is over, by the board's own rule.
 *
 * The library's ways of telling compare the pointer with the cards as it
 * measured them, in one list. This board is one list laid out as several
 * grids, one a row, so those are wrong in most directions, and the cards then
 * step aside late and all at once, or not at all. Here the dragged card's
 * middle is read against the cards of the row it is on, which is what the
 * drop is read by too.
 *
 * The positions are the ones the library measured when the drag began and
 * keeps while it lasts, and the dragged card's is where it has got to, so the
 * answer does not shake as the other cards step aside.
 *
 * A dragged card still over its own place is over nothing: that is what
 * keeps the others where they were until it really leaves.
 */
const cardUnderDragged: CollisionDetection = (args) => {
  const draggedId = Number(args.active.id)
  const cards: CardRect[] = []
  for (const [id, rect] of args.droppableRects) {
    if (!rect) continue
    cards.push({
      id: Number(id),
      left: rect.left,
      top: rect.top,
      right: rect.right,
      bottom: rect.bottom,
    })
  }
  const now = args.collisionRect
  const drop = cardDroppedOn(cards, draggedId, {
    id: draggedId,
    left: now.left,
    top: now.top,
    right: now.right,
    bottom: now.bottom,
  })
  if (drop.ontoId === draggedId) return []
  return [{ id: drop.ontoId }]
}
