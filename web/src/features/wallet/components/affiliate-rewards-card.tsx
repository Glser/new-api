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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { formatQuota } from '@/lib/format'

import type { UserWalletData, TopupInfo } from '../types'
import { ReferralHistory } from './referral-history'

interface AffiliateRewardsCardProps {
  info?: TopupInfo | null
  user: UserWalletData | null
  affiliateLink: string
  onTransfer: () => void
  complianceConfirmed?: boolean
  loading?: boolean
}

export function AffiliateRewardsCard(props: AffiliateRewardsCardProps) {
  const { t } = useTranslation()
  const [showHistory, setShowHistory] = useState(false)
  const rules = props.info?.referral_rebate
  const hasRebates = rules && (rules.first > 0 || rules.repeat > 0)
  const hasRewards = (props.user?.aff_quota ?? 0) > 0
  const complianceConfirmed = props.complianceConfirmed !== false

  if (props.loading) {
    return (
      <section className='bg-card overflow-hidden rounded-2xl border'>
        <div className='grid gap-4 px-3 py-3 sm:px-5 lg:grid-cols-[minmax(220px,1fr)_minmax(220px,0.72fr)_minmax(320px,1.15fr)] lg:items-center'>
          <div>
            <Skeleton className='h-4 w-32' />
            <Skeleton className='mt-2 h-3 w-48' />
          </div>
          <Skeleton className='h-14 rounded-lg' />
          <Skeleton className='h-10 rounded-lg' />
        </div>
      </section>
    )
  }

  return (
    <section className='bg-card overflow-hidden rounded-2xl border'>
      <div className='grid gap-3 px-3 py-3 sm:gap-4 sm:px-5 lg:grid-cols-[minmax(200px,1fr)_minmax(180px,0.65fr)_minmax(280px,1fr)] lg:items-center'>
        <div className='min-w-0'>
          <div className='flex items-center gap-3'>
            <h3 className='text-xs font-semibold @min-[48rem]/wallet:text-sm'>
              {t('Referral Program')}
            </h3>
            <Button
              variant='link'
              className='h-auto p-0 text-xs'
              onClick={() => setShowHistory(true)}
            >
              {t('Reward history')}
            </Button>
          </div>
          <div className='text-muted-foreground mt-1 space-y-1 text-xs leading-relaxed'>
            {hasRebates && (
              <p>
                {t(
                  'First top-up {{first}}% · Later top-ups {{repeat}}%',
                  rules
                )}{' '}
                ·{' '}
                {rules.days === 0
                  ? t('Lifetime')
                  : t('{{days}} days from sign-up', { days: rules.days })}
              </p>
            )}
            {complianceConfirmed && !!props.info?.inviter_reward && (
              <p>
                {t('Earn {{amount}} per sign-up', {
                  amount: formatQuota(props.info.inviter_reward),
                })}
              </p>
            )}
            {complianceConfirmed && !!props.info?.invitee_reward && (
              <p>
                {t('New referrals receive {{amount}}', {
                  amount: formatQuota(props.info.invitee_reward),
                })}
              </p>
            )}
            {!hasRebates &&
              !props.info?.inviter_reward &&
              !props.info?.invitee_reward && (
                <p>{t('Share your link to invite new users.')}</p>
              )}
            {(props.user?.aff_quota ?? 0) < 0 && (
              <p>
                {t('Reversed rewards will be deducted from future earnings.')}
              </p>
            )}
          </div>
          {showHistory && <ReferralHistory onOpenChange={setShowHistory} />}
        </div>

        <div className='grid grid-cols-3 gap-1.5 text-center'>
          {[
            [t('Pending'), formatQuota(props.user?.aff_quota ?? 0)],
            [
              t('Total Earned'),
              formatQuota(props.user?.aff_history_quota ?? 0),
            ],
            [t('Invites'), String(props.user?.aff_count ?? 0)],
          ].map(([label, value]) => (
            <div key={label}>
              <div className='text-muted-foreground truncate text-[10px] font-medium'>
                {label}
              </div>
              <div className='mt-0.5 truncate font-mono text-sm font-semibold tabular-nums'>
                {value}
              </div>
            </div>
          ))}
        </div>

        <div className='flex items-center gap-2'>
          <Input
            value={props.affiliateLink}
            readOnly
            className='h-8 min-w-0 flex-1 font-mono text-xs'
          />
          <CopyButton
            value={props.affiliateLink}
            variant='outline'
            className='size-8 shrink-0'
            iconClassName='size-3.5'
            tooltip={t('Copy referral link')}
            aria-label={t('Copy referral link')}
          />
          {hasRewards ? (
            <Button
              onClick={props.onTransfer}
              disabled={!complianceConfirmed}
              className='h-8 shrink-0 px-3'
              size='sm'
            >
              {t('Transfer to Balance')}
            </Button>
          ) : null}
        </div>
        {complianceConfirmed === false ? (
          <p className='text-muted-foreground text-xs lg:col-span-3'>
            {t(
              'Referral reward transfer is disabled until the administrator confirms compliance terms.'
            )}
          </p>
        ) : null}
      </div>
    </section>
  )
}
