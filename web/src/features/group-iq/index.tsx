/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.
*/
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, RefreshCcw } from 'lucide-react'
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import {
  ADMIN_PERMISSION_ACTIONS,
  hasPermission,
} from '@/lib/admin-permissions'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  addGroupIqTarget,
  deleteGroupIqChecks,
  getGroupIqOptions,
  saveGroupIqChecks,
  triggerGroupIqCheck,
  updateGroupIqTarget,
} from './api'
import { GroupIqBoard } from './components/group-iq-board'
import { GroupIqCheckDialog } from './components/group-iq-check-dialog'
import {
  GroupIqCardMenu,
  GroupIqCheckButton,
  GroupIqEnabledSwitch,
  type GroupIqCardActions,
} from './components/group-iq-row-actions'
import { GroupIqTargetDialog } from './components/group-iq-target-dialog'
import {
  BOARD_REFRESH_MS,
  useGroupIqBoard,
  useReorderGroupIqBoard,
} from './hooks/use-group-iq-board'
import { GROUP_IQ_RESOURCE, groupIqQueryKeys, nextCheckOf } from './lib'
import type {
  GroupIqBoardRow,
  GroupIqCheck,
  GroupIqGroupChecksInput,
  GroupIqTarget,
  GroupIqTargetInput,
} from './types'

/** Says that the board refreshes itself, and when. It is not a control: nobody has to remember to press it. */
function BoardRefreshStatus(props: { refreshing: boolean }) {
  const { t } = useTranslation()
  // Both sentences are drawn, the shorter one invisibly, so the note takes
  // the width of the wider one whatever it says. Swapping a shorter sentence
  // in for a moment otherwise pulls the buttons beside it sideways.
  const refreshingText = t('Refreshing…')
  const idleText = t('Auto-refreshing every {{minutes}} min', {
    minutes: BOARD_REFRESH_MS / 60000,
  })
  return (
    <span
      role='status'
      aria-live='polite'
      className='text-muted-foreground flex items-center gap-2 text-xs'
    >
      <RefreshCcw
        aria-hidden='true'
        className={props.refreshing ? 'size-3.5 animate-spin' : 'size-3.5'}
      />
      <span className='grid'>
        <span
          aria-hidden={props.refreshing ? undefined : true}
          className={cn(
            'col-start-1 row-start-1',
            !props.refreshing && 'invisible'
          )}
        >
          {refreshingText}
        </span>
        <span
          aria-hidden={props.refreshing ? true : undefined}
          className={cn(
            'col-start-1 row-start-1',
            props.refreshing && 'invisible'
          )}
        >
          {idleText}
        </span>
      </span>
    </span>
  )
}

function useGroupIqOptions(enabled: boolean) {
  return useQuery({
    queryKey: groupIqQueryKeys.options(),
    queryFn: async () => {
      const response = await getGroupIqOptions()
      return response.data
    },
    enabled,
    // Options change only when an administrator edits settings or groups.
    staleTime: 5 * 60 * 1000,
  })
}

/** Everything the page can change, each followed by a refresh of the board. */
function useGroupIqMutations() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const refreshBoard = () =>
    queryClient.invalidateQueries({ queryKey: groupIqQueryKeys.board() })

  // What is saved: one target on its own, or a group with every check of it.
  // The kind is said outright, as a target without an id has no key to tell
  // it by.
  type SaveOne = { kind: 'one'; targetId?: number; input: GroupIqTargetInput }
  type SaveGroup = { kind: 'group'; input: GroupIqGroupChecksInput }

  const save = useMutation({
    mutationFn: async (variables: SaveOne | SaveGroup) => {
      if (variables.kind === 'group') {
        // A group on the board, with every check of it.
        await saveGroupIqChecks(variables.input)
      } else if (variables.targetId === undefined) {
        await addGroupIqTarget(variables.input)
      } else {
        await updateGroupIqTarget(variables.targetId, variables.input)
      }
    },
    onSuccess: async () => {
      toast.success(t('Detection target saved'))
      await refreshBoard()
    },
    onError: (error: Error) => {
      handleServerError(error, t('Failed to save the detection target'))
    },
  })

  const remove = useMutation({
    mutationFn: (group: string) => deleteGroupIqChecks(group),
    onSuccess: async () => {
      toast.success(t('Detection target deleted'))
      queryClient.removeQueries({ queryKey: groupIqQueryKeys.runLists() })
      await refreshBoard()
    },
    onError: (error: Error) => {
      handleServerError(error, t('Failed to delete the detection target'))
    },
  })

  // The typed-in key, when there is one, is only ever an argument of this
  // call: it is not kept in the query cache or in any other state.
  const check = useMutation({
    mutationFn: (variables: { targetId?: number; typedKey?: string }) =>
      triggerGroupIqCheck(variables.targetId, variables.typedKey),
    onSuccess: async () => {
      toast.success(t('Check started. Results appear when it finishes.'))
      await refreshBoard()
    },
    onError: (error: Error) => {
      handleServerError(error, t('Failed to start the check'))
    },
  })

  return { save, remove, check }
}

export function GroupIq() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const isAdmin = (user?.role ?? 0) >= ROLE.ADMIN
  const canRead =
    isAdmin &&
    hasPermission(user, GROUP_IQ_RESOURCE, ADMIN_PERMISSION_ACTIONS.READ)
  const canOperate =
    isAdmin &&
    hasPermission(user, GROUP_IQ_RESOURCE, ADMIN_PERMISSION_ACTIONS.OPERATE)
  const canWrite =
    isAdmin &&
    hasPermission(user, GROUP_IQ_RESOURCE, ADMIN_PERMISSION_ACTIONS.WRITE)

  // Only an administrator may read the options, so a regular user's cards
  // fall back to the target's own model name and a generic icon.
  const optionsQuery = useGroupIqOptions(canRead || canWrite)
  const boardQuery = useGroupIqBoard()
  const reorder = useReorderGroupIqBoard()
  const { save, remove, check } = useGroupIqMutations()

  const [targetDialog, setTargetDialog] = useState<{
    open: boolean
    /** The group being edited, with every check of it; null when adding a group. */
    row: GroupIqBoardRow | null
  }>({ open: false, row: null })
  // The check that was asked for, with every check of its group: a group
  // checked by several services or models lets the reader choose which to run.
  const [checkRequest, setCheckRequest] = useState<{
    target: GroupIqTarget
    checks: GroupIqCheck[]
  } | null>(null)
  // The card whose removal was asked for; null closes the dialog.
  const [deleteRow, setDeleteRow] = useState<GroupIqBoardRow | null>(null)

  const openCreateDialog = () => setTargetDialog({ open: true, row: null })

  // Every control stands for the group: mixed checking is one check that
  // turns over between the group's services or models, so the card is edited
  // and removed as one and not a check at a time.
  const cardActions: GroupIqCardActions = {
    canWrite,
    // The dialog edits a group with all of its checks, so it is given the card.
    onEdit: (row) => setTargetDialog({ open: true, row }),
    onDelete: (row) => setDeleteRow(row),
  }

  // A regular user only reads results, so a card shows them no controls.
  const showControls = canOperate || canWrite

  // The controls of one card, all of them the group's. A card is only drawn
  // with controls by an administrator who may use at least one of them.
  const renderCardActions = (row: GroupIqBoardRow): ReactElement | null => {
    const first = row.checks[0]
    if (!first) return null
    return (
      <>
        {canOperate && (
          <GroupIqCheckButton
            disabled={check.isPending}
            onClick={() =>
              setCheckRequest({
                target: nextCheckOf(row.checks)?.target ?? first.target,
                checks: row.checks,
              })
            }
          />
        )}
        {canWrite && (
          <GroupIqEnabledSwitch
            checks={row.checks}
            disabled={remove.isPending}
          />
        )}
        {canWrite && <GroupIqCardMenu row={row} actions={cardActions} />}
      </>
    )
  }

  const deleteConfirm = () => {
    if (!deleteRow) return
    remove.mutate(deleteRow.group, {
      onSuccess: () => setDeleteRow(null),
    })
  }

  // The check to run is the one chosen in the dialog, which for a group with
  // several checks need not be the one whose button was pressed.
  const startCheck = async (targetId: number, typedKey: string | undefined) => {
    await check.mutateAsync({ targetId, typedKey })
    setCheckRequest(null)
  }

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>
          <span className='truncate text-xl font-bold tracking-tight sm:text-2xl 2xl:text-3xl'>
            {t('Channel Status')}
          </span>
        </SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          {canOperate && (
            <Button
              size='sm'
              variant='outline'
              disabled={check.isPending}
              onClick={() => check.mutate({})}
            >
              {t('Check all')}
            </Button>
          )}
          {canWrite && (
            <Button size='sm' onClick={openCreateDialog}>
              <Plus className='mr-2 h-4 w-4' />
              {t('Add detection target')}
            </Button>
          )}
          <BoardRefreshStatus refreshing={boardQuery.isFetching} />
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <GroupIqBoard
            rows={boardQuery.data}
            isLoading={boardQuery.isLoading}
            isError={boardQuery.isError}
            onRetry={boardQuery.refetch}
            renderCardActions={showControls ? renderCardActions : undefined}
            canSort={canWrite}
            onReorder={(ids, tags) => {
              reorder.mutate(
                { cardIds: ids, tags },
                {
                  onError: (error: Error) => {
                    handleServerError(error, t('Failed to save the card order'))
                  },
                }
              )
            }}
            emptyState={
              canWrite ? (
                <EmptyState
                  title={t('No groups are being checked')}
                  description={t(
                    'Add a group and a model to start checking how well the group reasons.'
                  )}
                  action={
                    <Button size='sm' onClick={openCreateDialog}>
                      <Plus className='mr-2 h-4 w-4' />
                      {t('Add detection target')}
                    </Button>
                  }
                />
              ) : undefined
            }
          />
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <GroupIqTargetDialog
        open={targetDialog.open}
        onOpenChange={(open) =>
          setTargetDialog((previous) => ({ ...previous, open }))
        }
        options={optionsQuery.data}
        row={targetDialog.row}
        isSaving={save.isPending}
        onSubmit={async (input) => {
          if (targetDialog.row) {
            // A group on the board is saved with all of its checks at once.
            await save.mutateAsync({ kind: 'group', input })
          } else {
            // A new group starts with its first check, added as a target.
            const first = input.checks[0]
            if (!first) return
            await save.mutateAsync({
              kind: 'one',
              input: {
                group: input.group,
                icon: input.icon,
                row_tag: input.row_tag,
                quiet_start: input.quiet_start,
                quiet_end: input.quiet_end,
                provider: first.provider,
                scope: first.scope,
                model_name: first.model_name,
                provider_endpoint: first.provider_endpoint,
                interval_minutes: first.interval_minutes,
              },
            })
          }
          setTargetDialog({ open: false, row: null })
        }}
      />

      <GroupIqCheckDialog
        target={checkRequest?.target ?? null}
        checks={checkRequest?.checks ?? []}
        isChecking={check.isPending}
        onOpenChange={(open) => {
          if (!open) setCheckRequest(null)
        }}
        onSubmit={startCheck}
      />

      <ConfirmDialog
        open={deleteRow != null}
        onOpenChange={(open) => {
          if (!open) setDeleteRow(null)
        }}
        title={t('Delete detection target')}
        desc={
          <p>
            {t(
              'Stop checking {{group}}? Every check of it and its check history are deleted too.',
              { group: deleteRow?.group ?? '' }
            )}
          </p>
        }
        destructive
        confirmText={remove.isPending ? t('Deleting...') : t('Delete')}
        isLoading={remove.isPending}
        handleConfirm={deleteConfirm}
      />
    </>
  )
}
