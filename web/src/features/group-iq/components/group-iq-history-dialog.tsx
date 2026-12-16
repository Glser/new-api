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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { HISTORY_SLOTS, providerOf } from '../lib'
import type { GroupIqCheck } from '../types'
import { GroupIqRunDetails, GroupIqRunSummary } from './group-iq-run-details'

type GroupIqHistoryDialogProps = {
  checks: GroupIqCheck[]
  onOpenChange: (open: boolean) => void
}

export function GroupIqHistoryDialog(props: GroupIqHistoryDialogProps) {
  const { t } = useTranslation()
  const { checks } = props
  const [selectedId, setSelectedId] = useState<number>()
  const selected =
    checks.find(({ target }) => target.id === selectedId) ?? checks[0]
  if (!selected) return null
  const { target, history } = selected
  const runs = history.slice(-HISTORY_SLOTS).reverse()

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
      <Accordion key={target.id} className='overflow-hidden rounded-xl border'>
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
      open
      onOpenChange={props.onOpenChange}
      title={
        <>
          <ClipboardList className='text-foreground/80 h-5 w-5' />
          {t('IQ test report')}
        </>
      }
      description={[target.group, target.model_name]
        .filter(Boolean)
        .join(' · ')}
      contentClassName='sm:max-w-xl'
      contentHeight='auto'
      bodyClassName='space-y-3'
      headerClassName='min-w-0 flex-row items-center gap-3 pe-8'
      titleClassName='flex shrink-0 items-center gap-2 text-lg'
      descriptionClassName='min-w-0 truncate'
    >
      {checks.length > 1 ? (
        <Tabs
          value={target.id}
          onValueChange={(id) => setSelectedId(Number(id))}
        >
          <div className='overflow-x-auto'>
            <TabsList
              aria-label={t('Detection service')}
              className='min-w-full'
            >
              {checks.map(({ target: item }) => {
                const provider = providerOf(item)
                const repeated = checks.some(
                  ({ target: other }) =>
                    other.id !== item.id && providerOf(other) === provider
                )
                return (
                  <TabsTrigger key={item.id} value={item.id}>
                    {provider === 'manxue'
                      ? t('Pelican test')
                      : t('Chanshui test')}
                    {repeated && ` · ${item.model_name}`}
                  </TabsTrigger>
                )
              })}
            </TabsList>
          </div>
          <TabsContent key={target.id} value={target.id}>
            {content}
          </TabsContent>
        </Tabs>
      ) : (
        content
      )}
    </Dialog>
  )
}
