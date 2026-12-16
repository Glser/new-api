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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { formatQuota } from '@/lib/format'

import { getReferralHistory } from '../api'
import { formatTimestamp } from '../lib/billing'

export function ReferralHistory({
  onOpenChange,
}: {
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const { data, isPending, isError, refetch } = useQuery({
    queryKey: ['wallet', 'referral-history', page],
    queryFn: () => getReferralHistory(page),
    gcTime: 0,
  })
  const labels = {
    first: t('First top-up rebate'),
    repeat: t('Repeat top-up rebate'),
    signup: t('Inviter Reward'),
    transfer: t('Transfer to Balance'),
    reversal: t('Rebate reversed'),
  }
  const pages = Math.ceil((data?.total ?? 0) / 10)
  return (
    <Dialog
      open
      onOpenChange={onOpenChange}
      title={t('Reward history')}
      contentClassName='sm:max-w-lg'
    >
      {isPending && <LoadingState />}
      {isError && <ErrorState onRetry={() => void refetch()} />}
      {data && !data.items.length && <EmptyState title={t('No rewards yet')} />}
      <ul className='divide-y'>
        {data?.items.map((row) => (
          <li
            key={row.id}
            className='flex items-center justify-between gap-2 py-3'
          >
            <div className='min-w-0 space-y-1'>
              <div className='flex flex-wrap items-center gap-2 text-sm font-medium'>
                {labels[row.kind]}
                {row.invitee_id && (
                  <span className='text-muted-foreground text-xs'>
                    {t('User ID')} {row.invitee_id}
                  </span>
                )}
              </div>
              <div className='text-muted-foreground text-xs tabular-nums'>
                {formatTimestamp(row.created_at)}
              </div>
            </div>
            <div className='shrink-0 space-y-1 text-end tabular-nums'>
              <div
                className={
                  row.quota > 0 ? 'text-success font-medium' : 'font-medium'
                }
              >
                {row.quota > 0 ? '+' : '−'}
                {formatQuota(Math.abs(row.quota))}
              </div>
              {row.base_quota && (
                <div className='text-muted-foreground text-xs'>
                  {formatQuota(row.base_quota)} × {row.rate}%
                </div>
              )}
            </div>
          </li>
        ))}
      </ul>
      {pages > 1 && (
        <div className='flex items-center justify-end gap-3 border-t pt-3 text-sm'>
          <Button
            variant='outline'
            size='sm'
            disabled={page <= 1}
            onClick={() => setPage(page - 1)}
          >
            {t('Previous')}
          </Button>
          {page} / {pages}
          <Button
            variant='outline'
            size='sm'
            disabled={page >= pages}
            onClick={() => setPage(page + 1)}
          >
            {t('Next')}
          </Button>
        </div>
      )}
    </Dialog>
  )
}
