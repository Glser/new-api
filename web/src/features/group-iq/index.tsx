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
import { useAuthStore } from '@/stores/auth-store'

import {
  addGroupIqTarget,
  deleteGroupIqTarget,
  getGroupIqOptions,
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
  useGroupIqBoard,
  useReorderGroupIqBoard,
} from './hooks/use-group-iq-board'
import { GROUP_IQ_RESOURCE, groupIqQueryKeys } from './lib'
import type {
  GroupIqBoardRow,
  GroupIqTarget,
  GroupIqTargetInput,
} from './types'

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

  const save = useMutation({
    mutationFn: async (variables: {
      targetId?: number
      input: GroupIqTargetInput
    }) => {
      if (variables.targetId === undefined) {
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
    mutationFn: (targetId: number) => deleteGroupIqTarget(targetId),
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
    target: GroupIqTarget | null
  }>({ open: false, target: null })
  const [checkTarget, setCheckTarget] = useState<GroupIqTarget | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<GroupIqTarget | null>(null)

  const openCreateDialog = () => setTargetDialog({ open: true, target: null })

  const cardActions: GroupIqCardActions = {
    canWrite,
    onEdit: (target) => setTargetDialog({ open: true, target }),
    onDelete: (target) => setDeleteTarget(target),
  }

  // A regular user only reads results, so a card shows them no controls.
  const showControls = canOperate || canWrite

  const renderCardActions = (row: GroupIqBoardRow): ReactElement => (
    <>
      {canOperate && (
        <GroupIqCheckButton
          target={row.target}
          disabled={check.isPending}
          onClick={() => setCheckTarget(row.target)}
        />
      )}
      {canWrite && (
        <GroupIqEnabledSwitch target={row.target} disabled={remove.isPending} />
      )}
      {canWrite && (
        <GroupIqCardMenu target={row.target} actions={cardActions} />
      )}
    </>
  )

  const deleteConfirm = () => {
    if (!deleteTarget) return
    const targetId = deleteTarget.id
    remove.mutate(targetId, {
      onSuccess: () => setDeleteTarget(null),
    })
  }

  const startCheck = async (typedKey: string | undefined) => {
    const targetId = checkTarget?.id
    if (targetId === undefined) return
    await check.mutateAsync({ targetId, typedKey })
    setCheckTarget(null)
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
          <Button
            size='sm'
            variant='ghost'
            disabled={boardQuery.isFetching}
            onClick={() => void boardQuery.refetch()}
          >
            <RefreshCcw
              className={
                boardQuery.isFetching
                  ? 'mr-2 h-4 w-4 animate-spin'
                  : 'mr-2 h-4 w-4'
              }
            />
            {t('Refresh')}
          </Button>
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <GroupIqBoard
            rows={boardQuery.data}
            isLoading={boardQuery.isLoading}
            isError={boardQuery.isError}
            onRetry={boardQuery.refetch}
            renderCardActions={showControls ? renderCardActions : undefined}
            canSort={canWrite}
            onReorder={(ids) => {
              reorder.mutate(ids, {
                onError: (error: Error) => {
                  handleServerError(
                    error,
                    t('Failed to save the card order')
                  )
                },
              })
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
        target={targetDialog.target}
        isSaving={save.isPending}
        onSubmit={async (input) => {
          await save.mutateAsync({ targetId: targetDialog.target?.id, input })
          setTargetDialog({ open: false, target: null })
        }}
      />

      <GroupIqCheckDialog
        target={checkTarget}
        isChecking={check.isPending}
        onOpenChange={(open) => {
          if (!open) setCheckTarget(null)
        }}
        onSubmit={startCheck}
      />

      <ConfirmDialog
        open={deleteTarget != null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null)
        }}
        title={t('Delete detection target')}
        desc={
          <p>
            {t(
              'Stop checking {{group}} with {{model}}? Its check history is deleted too.',
              {
                group: deleteTarget?.group ?? '',
                model: deleteTarget?.model_name ?? '',
              }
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
