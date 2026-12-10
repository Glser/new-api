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
  closestCenter,
  useSensor,
  useSensors,
  type DragEndEvent,
} from '@dnd-kit/core'
import {
  SortableContext,
  arrayMove,
  rectSortingStrategy,
  sortableKeyboardCoordinates,
  useSortable,
} from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import { GripVertical } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

/**
 * A board card that can be dragged to another position. The card itself is
 * the children; this wrapper only owns the drag handle, the lifted look while
 * dragging, and the drop slot the grid animates through.
 */
export function SortableCard(props: {
  id: number
  canDrag: boolean
  children: ReactNode
}) {
  const { t } = useTranslation()
  const { attributes, listeners, setNodeRef, transform, transition, active } =
    useSortable({ id: props.id })
  const isDragging = active?.id === props.id

  return (
    <div
      ref={setNodeRef}
      style={{ transform: CSS.Translate.toString(transform), transition }}
      className={cn(
        'relative min-w-0',
        isDragging && 'z-10 opacity-80'
      )}
    >
      {props.canDrag && (
        <button
          type='button'
          className='text-muted-foreground hover:text-foreground absolute top-2.5 right-2.5 z-20 hidden cursor-grab touch-none rounded-md p-1 opacity-0 transition-opacity group-hover/giq-card:opacity-100 focus-visible:opacity-100 sm:block'
          aria-label={t('Drag to reorder')}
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
 * The board's card grid as a sortable area. Only an administrator who may
 * write drags (the board passes canDrag per card): the order is saved for
 * everyone, so an unprivileged drag would be a silent no-op on reload.
 */
export function SortableCardGrid(props: {
  ids: number[]
  onReorder: (ids: number[]) => void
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

  const handleDragEnd = (event: DragEndEvent) => {
    const { active, over } = event
    if (over == null || active.id === over.id) return
    const oldIndex = props.ids.indexOf(Number(active.id))
    const newIndex = props.ids.indexOf(Number(over.id))
    if (oldIndex < 0 || newIndex < 0) return
    props.onReorder(arrayMove(props.ids, oldIndex, newIndex))
  }

  return (
    <DndContext
      sensors={sensors}
      collisionDetection={closestCenter}
      onDragEnd={handleDragEnd}
    >
      <SortableContext items={props.ids} strategy={rectSortingStrategy}>
        {props.children}
      </SortableContext>
    </DndContext>
  )
}
