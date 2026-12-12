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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CirclePlay } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { DataTableRowActionMenu } from '@/components/data-table/core/row-action-menu'
import { Button } from '@/components/ui/button'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
} from '@/components/ui/dropdown-menu'
import { Switch } from '@/components/ui/switch'
import { TooltipHint } from '@/components/ui/tooltip'
import { handleServerError } from '@/lib/handle-server-error'

import { setGroupIqChecksEnabled } from '../api'
import { groupIqQueryKeys } from '../lib'
import type { GroupIqBoardRow, GroupIqCheck } from '../types'

/** What the signed-in administrator may do with a card. */
export type GroupIqCardActions = {
  canWrite: boolean
  onEdit: (row: GroupIqBoardRow) => void
  onDelete: (row: GroupIqBoardRow) => void
}

/**
 * Turn the checking of a group on or off, without deleting anything. It is
 * the one switch of a card: a group checked by several services or models is
 * one check that turns over between them, so the switch is the group's and
 * not one a service. On, every check of the group is resumed; off, every
 * check of it is paused.
 */
export function GroupIqEnabledSwitch(props: {
  /** The group's checks, from which the switch reads whether it is on. */
  checks: readonly GroupIqCheck[]
  disabled: boolean
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  // On when any check of the group is on: the switch stands for the group.
  const enabled = props.checks.some((check) => check.target.enabled)
  const group = props.checks[0]?.target.group ?? ''

  const toggleMutation = useMutation({
    mutationFn: (on: boolean) => setGroupIqChecksEnabled(group, on),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: groupIqQueryKeys.board(),
      })
    },
    onError: (error: Error) => {
      handleServerError(error, t('Failed to update the detection target'))
    },
  })

  return (
    <TooltipHint
      content={
        enabled ? t('Pause scheduled checking') : t('Resume scheduled checking')
      }
    >
      <Switch
        size='sm'
        checked={enabled}
        disabled={props.disabled || toggleMutation.isPending}
        onCheckedChange={(checked) => toggleMutation.mutate(checked)}
        aria-label={t('Scheduled checking for {{group}}', {
          group,
        })}
      />
    </TooltipHint>
  )
}

/** Start a check of this group now. It opens a dialog, so the administrator chooses which check to run and the key. */
export function GroupIqCheckButton(props: {
  disabled: boolean
  onClick: () => void
}) {
  const { t } = useTranslation()
  return (
    <Button
      size='sm'
      variant='outline'
      disabled={props.disabled}
      onClick={props.onClick}
    >
      <CirclePlay className='size-3.5' aria-hidden='true' />
      {t('Check now')}
    </Button>
  )
}

/**
 * The "…" menu of one card: edit and remove. Both stand for the group, so a
 * group checked by several services or models is edited and removed as one,
 * with every check of it.
 */
export function GroupIqCardMenu(props: {
  row: GroupIqBoardRow
  actions: GroupIqCardActions
}) {
  const { t } = useTranslation()
  const { row, actions } = props

  return (
    <DataTableRowActionMenu
      ariaLabel={t('Actions for {{group}}', { group: row.group })}
    >
      <DropdownMenuItem
        disabled={!actions.canWrite}
        onClick={() => actions.onEdit(row)}
      >
        {t('Edit')}
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <DropdownMenuItem
        disabled={!actions.canWrite}
        className='text-destructive focus:text-destructive'
        onClick={() => actions.onDelete(row)}
      >
        {t('Delete')}
      </DropdownMenuItem>
    </DataTableRowActionMenu>
  )
}
