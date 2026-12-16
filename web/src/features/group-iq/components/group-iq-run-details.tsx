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
import { ExternalLink } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { TruncatedCell } from '@/components/data-table/core/truncated-cell'
import { cn } from '@/lib/utils'

import {
  failureReason,
  formatLatency,
  formatTimestamp,
  formatTokens,
  hasServiceScore,
  historyTone,
} from '../lib'
import type { GroupIqRun } from '../types'
import { GroupIqPelicanPreview } from './group-iq-pelican-preview'

export function GroupIqRunSummary({ run }: { run: GroupIqRun }) {
  const { t } = useTranslation()
  const { status, score, ok, wrong } = run
  const graded = ok + wrong
  const tone = historyTone({ run })
  let result = t('Completed')
  if (status === 'failed') result = t('Failed')
  else if (status === 'running') result = t('Checking')
  else if (run.provider === 'manxue') result = t('Inconclusive')
  else if (graded > 0) result = t('{{ok}} / {{graded}} right', { ok, graded })

  return (
    <span className='flex min-w-0 flex-1 items-center justify-between gap-3'>
      <time className='min-w-0 text-start text-sm font-semibold tabular-nums'>
        {formatTimestamp(run.created_at)}
      </time>
      <span
        className={cn(
          'shrink-0 text-sm font-semibold tabular-nums',
          tone === 'pass' && 'text-success',
          tone === 'warn' && 'text-warning',
          (tone === 'fail' || tone === 'error') && 'text-destructive'
        )}
      >
        {hasServiceScore(run) ? (
          <>
            <span className='text-xl'>{score}</span>
            <span className='text-muted-foreground ml-0.5 text-xs font-normal'>
              /100
            </span>
          </>
        ) : (
          result
        )}
      </span>
    </span>
  )
}

function DetailedReportLink({ run }: { run: GroupIqRun }) {
  const { t } = useTranslation()
  // Only chanshui has a report page to link to; manxue's records are not
  // public, and a retired service's ids resolve nowhere.
  const isChanshui = run.provider === 'chanshui'
  if (!isChanshui) return null
  const reportId = run.provider_report_id
  const id = reportId || run.provider_record_id?.trim()
  if (!id) return null

  const legacyAudit = !reportId
  const label = legacyAudit
    ? t('Raw result (JSON)')
    : t('Detailed detection report')
  const expiresAt =
    run.report_expires_at || (legacyAudit ? run.created_at + 86400 : 0)
  if (expiresAt && Date.now() >= expiresAt * 1000) {
    return (
      <p className='text-muted-foreground text-xs'>
        {label} · {t('Expired')}
      </p>
    )
  }

  const encoded = encodeURIComponent(id)
  const reportUrl = legacyAudit
    ? `https://chanshui.dev/api/v1/audits/${encoded}`
    : `https://chanshui.dev/history?id=${encoded}`
  return (
    <a
      href={reportUrl}
      target='_blank'
      rel='noopener noreferrer'
      className='text-primary inline-flex items-center gap-1 rounded-sm text-xs font-medium underline-offset-4 hover:underline focus-visible:underline'
    >
      {label}
      <ExternalLink className='size-3.5' aria-hidden='true' />
    </a>
  )
}

export function GroupIqRunDetails({ run }: { run: GroupIqRun }) {
  const { t } = useTranslation()
  const graded = run.ok + run.wrong
  const reason = failureReason(run)
  const metrics = [
    {
      label: t('Reasoning questions correct'),
      value:
        run.provider !== 'manxue' && graded > 0
          ? [run.ok, graded].join(' / ')
          : null,
    },
    {
      label: t('Total tokens'),
      value: run.tokens > 0 ? formatTokens(run.tokens) : null,
    },
    {
      label: t('Latency'),
      value: run.latency_ms > 0 ? formatLatency(run.latency_ms) : null,
    },
  ].filter((item) => item.value !== null)
  return (
    <div className='space-y-3'>
      {(run.model_name || metrics.length > 0) && (
        <dl className='flex min-w-0 items-start gap-x-3 overflow-x-auto'>
          {run.model_name && (
            <div className='min-w-16 flex-1'>
              <dt className='text-muted-foreground text-xs'>
                {t('Tested model')}
              </dt>
              <dd className='mt-1 text-sm font-medium'>
                <TruncatedCell tabIndex={0}>{run.model_name}</TruncatedCell>
              </dd>
            </div>
          )}
          {metrics.map((item) => (
            <div key={item.label} className='shrink-0 whitespace-nowrap'>
              <dt className='text-muted-foreground text-xs'>{item.label}</dt>
              <dd className='mt-1 text-sm font-medium wrap-anywhere tabular-nums'>
                {item.value}
              </dd>
            </div>
          ))}
        </dl>
      )}
      {reason && (
        <p className='border-destructive/40 border-s-2 ps-2 text-sm wrap-anywhere whitespace-pre-wrap'>
          {reason}
        </p>
      )}
      {run.provider === 'manxue' && run.status === 'succeeded' && (
        <GroupIqPelicanPreview run={run} />
      )}
      <DetailedReportLink run={run} />
    </div>
  )
}
