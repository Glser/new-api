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
import { ClipboardList } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'

import { HISTORY_SLOTS } from '../lib'
import type { GroupIqRun, GroupIqTarget } from '../types'
import { GroupIqRunDetails, GroupIqRunSummary } from './group-iq-run-details'

type GroupIqHistoryDialogProps = {
  target: GroupIqTarget | null
  history: GroupIqRun[]
  onOpenChange: (open: boolean) => void
}

export function GroupIqHistoryDialog(props: GroupIqHistoryDialogProps) {
  const { t } = useTranslation()
  const { target } = props

  const runs = props.history.slice(-HISTORY_SLOTS).reverse()

  let content
  if (runs.length === 0) {
    content = (
      <EmptyState
        icon={ClipboardList}
        title={t('No checks yet')}
        description={t('Results appear here after the first check finishes.')}
      />
    )
  } else {
    content = (
      <Accordion className='overflow-hidden rounded-xl border'>
        {runs.map((run) => (
          <AccordionItem key={run.id} value={run.id}>
            <AccordionTrigger className='hover:bg-muted/50 items-center gap-4 rounded-none px-4 py-3 hover:no-underline'>
              <GroupIqRunSummary run={run} />
            </AccordionTrigger>
            <AccordionContent className='bg-muted/25 border-t px-4 py-3'>
              <GroupIqRunDetails run={run} />
            </AccordionContent>
          </AccordionItem>
        ))}
      </Accordion>
    )
  }

  return (
    <Dialog
      open={target != null}
      onOpenChange={props.onOpenChange}
      title={
        <>
          <ClipboardList className='text-foreground/80 h-5 w-5' />
          {t('Detection report')}
        </>
      }
      description={
        target
          ? [target.group, target.model_name, target.effort]
              .filter(Boolean)
              .join(' · ')
          : undefined
      }
      contentClassName='sm:max-w-xl'
      contentHeight='auto'
      bodyClassName='space-y-3'
      headerClassName='min-w-0 flex-row items-center gap-3 pe-8'
      titleClassName='flex shrink-0 items-center gap-2 text-lg'
      descriptionClassName='min-w-0 truncate'
    >
      {content}
    </Dialog>
  )
}
