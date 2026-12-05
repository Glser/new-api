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
import { useTranslation } from 'react-i18next'

import { StatusBadge, type StatusVariant } from '@/components/status-badge'

import { hasScore, verdict, verdictLabel } from '../lib'
import type { GroupIqRun, GroupIqTarget } from '../types'

const verdictVariant: Record<ReturnType<typeof verdict>, StatusVariant> = {
  'clearly-below': 'danger',
  'slightly-below': 'warning',
  close: 'success',
  unknown: 'neutral',
}

function notMeasured() {
  return <StatusBadge label='—' copyable={false} />
}

/** Correct answers out of graded attempts, coloured by the verdict. */
export function CorrectnessBadge(props: { run?: GroupIqRun }) {
  const { t } = useTranslation()
  const run = props.run
  if (!hasScore(run)) return notMeasured()

  const graded = run.ok + run.wrong
  const label =
    run.errors > 0
      ? `${run.ok}/${graded} +${run.errors}`
      : `${run.ok}/${graded}`

  return (
    <StatusBadge
      label={label}
      variant={verdictVariant[verdict(run)]}
      copyable={false}
      title={
        run.errors > 0
          ? t(
              '{{ok}} correct of {{graded}} graded attempts, {{errors}} more did not produce an answer',
              { ok: run.ok, graded, errors: run.errors }
            )
          : t('{{ok}} correct of {{graded}} graded attempts', {
              ok: run.ok,
              graded,
            })
      }
    />
  )
}

/** The state of the latest check when it did not produce a score. */
export function RunStateBadge(props: {
  target: GroupIqTarget
  run?: GroupIqRun
}) {
  const { t } = useTranslation()

  if (props.target.last_run_status === 'running') {
    return (
      <StatusBadge
        label={t('Checking')}
        variant='warning'
        pulse
        copyable={false}
      />
    )
  }
  if (hasScore(props.run)) return null
  if (!props.run) {
    return <StatusBadge label={t('Not checked')} copyable={false} />
  }
  return <StatusBadge label={t('Failed')} variant='danger' copyable={false} />
}

/** The verdict in words. */
export function VerdictBadge(props: { run?: GroupIqRun }) {
  const { t } = useTranslation()
  const result = verdict(props.run)
  let label: string
  if (result === 'unknown' && hasScore(props.run)) {
    // The check produced answers but nothing to judge them by.
    label = t('No baseline to compare')
  } else {
    label = verdictLabel(props.run, t)
  }
  return (
    <StatusBadge
      label={label}
      variant={verdictVariant[result]}
      copyable={false}
    />
  )
}
