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

import { setGroupIqTargetEnabled } from '../api'
import { groupIqQueryKeys } from '../lib'
import type { GroupIqTarget } from '../types'

/** What the signed-in administrator may do with a card. */
export type GroupIqCardActions = {
  canWrite: boolean
  onEdit: (target: GroupIqTarget) => void
  onDelete: (target: GroupIqTarget) => void
}

/** Pause or resume a target without deleting its history. */
export function GroupIqEnabledSwitch(props: {
  target: GroupIqTarget
  disabled: boolean
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const toggleMutation = useMutation({
    mutationFn: (enabled: boolean) =>
      setGroupIqTargetEnabled(props.target.id, enabled),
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
        props.target.enabled
          ? t('Pause scheduled checking')
          : t('Resume scheduled checking')
      }
    >
      <Switch
        size='sm'
        checked={props.target.enabled}
        disabled={props.disabled || toggleMutation.isPending}
        onCheckedChange={(checked) => toggleMutation.mutate(checked)}
        aria-label={t('Scheduled checking for {{group}}', {
          group: props.target.group,
        })}
      />
    </TooltipHint>
  )
}

/** Start a check of this group now. It opens a dialog, so the administrator chooses the key. */
export function GroupIqCheckButton(props: {
  target: GroupIqTarget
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

/** The "…" menu of one card: edit and remove. */
export function GroupIqCardMenu(props: {
  target: GroupIqTarget
  actions: GroupIqCardActions
}) {
  const { t } = useTranslation()
  const { target, actions } = props

  return (
    <DataTableRowActionMenu
      ariaLabel={t('Actions for {{group}}', { group: target.group })}
    >
      <DropdownMenuItem
        disabled={!actions.canWrite}
        onClick={() => actions.onEdit(target)}
      >
        {t('Edit')}
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <DropdownMenuItem
        disabled={!actions.canWrite}
        className='text-destructive focus:text-destructive'
        onClick={() => actions.onDelete(target)}
      >
        {t('Delete')}
      </DropdownMenuItem>
    </DataTableRowActionMenu>
  )
}
