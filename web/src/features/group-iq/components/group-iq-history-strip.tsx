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

For commercial licensing, please contact support@quantumnous.com
*/
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

import {
  formatTimestamp,
  hasServiceScore,
  HISTORY_SLOTS,
  historySlots,
  historyTone,
  type HistoryTone,
} from '../lib'
import type { GroupIqRun, GroupIqTarget } from '../types'
import { GroupIqHistoryDialog } from './group-iq-history-dialog'
import { GroupIqRunDetails, GroupIqRunSummary } from './group-iq-run-details'

const blockColor: Record<HistoryTone, string> = {
  pass: 'bg-success',
  warn: 'bg-warning',
  fail: 'bg-destructive',
  error: 'bg-muted-foreground/40',
  unrated: 'bg-muted-foreground/40',
  running: 'bg-info',
  empty: 'bg-border',
}

function blockLabel(
  tone: HistoryTone,
  run: GroupIqRun | undefined,
  t: (key: string, params?: Record<string, unknown>) => string
): string {
  if (!run) return t('No check')
  const time = formatTimestamp(run.created_at)
  if (tone === 'running') return t('Checking, started {{time}}', { time })
  if (tone === 'error') return t('Failed, {{time}}', { time })
  const { ok, wrong } = run
  if (hasServiceScore(run)) {
    const scope = run.scope === 'audit' ? t('Full audit') : t('IQ test')
    return [scope, `${run.score}/100`, time].join(' · ')
  }
  const graded = ok + wrong
  if (!graded) return t('No answer, {{time}}', { time })
  return [t('{{ok}} / {{graded}} right', { ok, graded }), time].join(' · ')
}

/** The strip of recent checks, oldest on the left, that a reader scans for a trend. */
export function GroupIqHistoryStrip(props: {
  history: GroupIqRun[]
  target: GroupIqTarget
}) {
  const { t } = useTranslation()
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const [reportOpen, setReportOpen] = useState(false)
  const detailId = useId()
  const selected = props.history.find((run) => run.id === selectedId)
  const slots = historySlots(props.history)
  const checked = slots.filter((slot) => slot.run).length

  return (
    <div>
      <div className='text-muted-foreground flex items-center justify-between gap-3 text-xs'>
        <span className='text-foreground font-medium'>
          {t('IQ test history')}
        </span>
        <Button size='xs' variant='outline' onClick={() => setReportOpen(true)}>
          {t('Detection report')}
        </Button>
      </div>
      <div
        role='group'
        aria-label={t('{{checked}} of the last {{slots}} checks recorded', {
          checked,
          slots: HISTORY_SLOTS,
        })}
        className='mt-1.5 grid gap-1'
        style={{
          gridTemplateColumns: `repeat(${HISTORY_SLOTS}, minmax(0, 1fr))`,
        }}
      >
        {slots.map((slot, index) => {
          const tone = historyTone(slot)
          const run = slot.run
          const color = cn(
            'block h-2 w-full min-w-0 rounded-[3px]',
            blockColor[tone]
          )
          if (!run) {
            // Empty slots have no record identity.
            // oxlint-disable-next-line react/no-array-index-key
            return <span key={`empty-${index}`} aria-hidden className={color} />
          }
          const label = blockLabel(tone, run, t)
          return (
            <Tooltip key={run.id}>
              <TooltipTrigger
                render={
                  <Button
                    type='button'
                    variant='ghost'
                    className='aria-expanded:ring-foreground relative h-2 w-full min-w-0 rounded-[3px] border-0 p-0 after:absolute after:inset-x-0 after:-inset-y-1 aria-expanded:ring-1 aria-expanded:ring-offset-2'
                    aria-label={label}
                    aria-expanded={run.id === selectedId}
                    aria-controls={run.id === selectedId ? detailId : undefined}
                    onClick={() =>
                      setSelectedId((id) => (id === run.id ? null : run.id))
                    }
                  >
                    <span aria-hidden className={color} />
                  </Button>
                }
              />
              <TooltipContent side='top' className='text-xs'>
                {label}
              </TooltipContent>
            </Tooltip>
          )
        })}
      </div>
      <div className='text-muted-foreground mt-1 flex justify-between gap-2 text-xs'>
        <span>{t('Past')}</span>
        <span>{t('Now')}</span>
      </div>
      {selected && (
        <div id={detailId} className='mt-3 overflow-hidden rounded-lg border'>
          <div className='bg-muted/40 px-3 py-2.5'>
            <GroupIqRunSummary run={selected} />
          </div>
          <div className='border-t px-3 py-3'>
            <GroupIqRunDetails run={selected} />
          </div>
        </div>
      )}
      {reportOpen && (
        <GroupIqHistoryDialog
          target={props.target}
          history={props.history}
          onOpenChange={setReportOpen}
        />
      )}
    </div>
  )
}
