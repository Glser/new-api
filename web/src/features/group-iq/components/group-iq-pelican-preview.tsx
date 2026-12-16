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
import { useQuery } from '@tanstack/react-query'
import { Maximize2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge, type StatusVariant } from '@/components/status-badge'
import { Button } from '@/components/ui/button'

import { getGroupIqAnimation } from '../api'
import { groupIqQueryKeys } from '../lib'
import type { GroupIqRun } from '../types'

// Generated documents need inline JS and CSS. Keep them in an opaque origin,
// with the policy parsed before any part of the provider's HTML.
const previewPreamble = `<!doctype html><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'">
<meta name="referrer" content="no-referrer">`

function PelicanAnimation({ run }: { run: GroupIqRun }) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(false)
  const { data, isPending, refetch } = useQuery({
    queryKey: groupIqQueryKeys.animation(run.target_id, run.id),
    queryFn: ({ signal }) => getGroupIqAnimation(run.target_id, run.id, signal),
    retry: false,
    staleTime: Infinity,
    gcTime: 0,
  })

  if (isPending) return <LoadingState className='aspect-[8/5] min-h-0' />
  if (!data) {
    return (
      <ErrorState
        className='min-h-0 p-4'
        title={t('Could not load the animation')}
        onRetry={() => void refetch()}
      />
    )
  }

  const frame = (
    <iframe
      title={t('Pelican ride')}
      className='pointer-events-none block size-full border-0 bg-white'
      sandbox='allow-scripts'
      referrerPolicy='no-referrer'
      tabIndex={-1}
      srcDoc={previewPreamble + data}
    />
  )
  return (
    <div className='bg-muted relative aspect-[8/5] overflow-hidden rounded-lg border'>
      {!expanded && frame}
      <Button
        variant='secondary'
        size='icon-sm'
        aria-label={t('View fullscreen')}
        title={t('View fullscreen')}
        className='bg-background/90 absolute end-2 top-2 shadow-sm'
        onClick={() => setExpanded(true)}
      >
        <Maximize2 aria-hidden='true' />
      </Button>
      <Dialog
        open={expanded}
        onOpenChange={setExpanded}
        title={t('Pelican ride')}
        description={run.model_name}
        contentClassName='h-dvh max-h-dvh max-w-full gap-3 rounded-none sm:max-w-full sm:p-4'
        headerClassName='flex-row items-center gap-3 pe-8'
        descriptionClassName='truncate'
        scrollClassName='max-h-none flex-1'
        bodyClassName='h-full py-0'
      >
        {expanded && frame}
      </Dialog>
    </div>
  )
}

export function GroupIqPelicanPreview({ run }: { run: GroupIqRun }) {
  const { t } = useTranslation()
  let label = t('Inconclusive')
  let variant: StatusVariant = 'neutral'
  if (run.score === 100) {
    label = t('Normal performance')
    variant = 'success'
  } else if (run.score === 50) {
    label = t('Suspected degradation')
    variant = 'warning'
  }

  return (
    <section className='space-y-2 border-t pt-3'>
      <div className='flex items-center justify-between gap-2'>
        <h4 className='font-medium'>{t('Pelican ride')}</h4>
        <StatusBadge label={label} variant={variant} copyable={false} />
      </div>
      {run.has_pelican_animation ? (
        <PelicanAnimation run={run} />
      ) : (
        <p className='text-muted-foreground text-xs'>
          {t('No animation was saved for this test.')}
        </p>
      )}
    </section>
  )
}
