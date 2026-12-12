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
import { zodResolver } from '@hookform/resolvers/zod'
import { useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import { Dialog } from '@/components/dialog'
import { GroupBadge } from '@/components/group-badge'
import { PasswordInput } from '@/components/password-input'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { cn } from '@/lib/utils'

import { nextCheckOf, providerLabel, providerOf, scopeOf } from '../lib'
import type { GroupIqCheck, GroupIqTarget } from '../types'

/** How the check gets a key: one the gateway issues for it, or one typed in for it alone. */
type KeyMode = 'issued' | 'typed'

const KEY_MODES: ReadonlyArray<{ value: KeyMode; titleKey: string }> = [
  { value: 'issued', titleKey: 'Issue a temporary key' },
  { value: 'typed', titleKey: 'Use a key I type in' },
]

function createSchema(t: (key: string) => string) {
  return z
    .object({
      targetId: z.number().int().positive(),
      mode: z.enum(['issued', 'typed']),
      apiKey: z.string().trim(),
    })
    .superRefine((values, ctx) => {
      if (values.mode !== 'typed') return
      if (values.apiKey === '') {
        ctx.addIssue({
          code: 'custom',
          path: ['apiKey'],
          message: t('Enter the key to use for this check'),
        })
        return
      }
      if (!/^[A-Za-z0-9._-]+$/.test(values.apiKey)) {
        ctx.addIssue({
          code: 'custom',
          path: ['apiKey'],
          message: t('A key contains only letters, digits and - _ .'),
        })
      }
    })
}

type CheckFormValues = z.infer<ReturnType<typeof createSchema>>

type GroupIqCheckDialogProps = {
  /** The check that was asked for: null closes the dialog. */
  target: GroupIqTarget | null
  /** Every check of that target's group. A group checked by several services or models lets the reader choose which to run. */
  checks: GroupIqCheck[]
  isChecking: boolean
  onOpenChange: (open: boolean) => void
  /** Rejects when the check could not be started, which keeps the dialog open. */
  onSubmit: (targetId: number, typedKey: string | undefined) => Promise<void>
}

/** Start a check of one group now, choosing which of its checks to run and which key it runs with. */
export function GroupIqCheckDialog(props: GroupIqCheckDialogProps) {
  const { t } = useTranslation()
  const { target } = props
  const choices = props.checks.length > 1 ? props.checks : []
  const initialId = target?.id ?? 0
  const form = useForm<CheckFormValues>({
    resolver: zodResolver(createSchema(t)),
    defaultValues: { targetId: initialId, mode: 'issued', apiKey: '' },
  })
  const mode = form.watch('mode')
  const next = nextCheckOf(props.checks)
  const chosenId = form.watch('targetId')
  const chosen =
    props.checks.find((check) => check.target.id === chosenId)?.target ?? target

  // A typed-in key must not outlive the dialog: nothing keeps it once the
  // dialog closes, whether the check was started or not.
  useEffect(() => {
    if (!target) form.reset({ targetId: 0, mode: 'issued', apiKey: '' })
  }, [form, target])

  // The check asked for is the one selected: the check whose turn it is when
  // it is asked for from a card, whichever was picked last time.
  useEffect(() => {
    if (target) form.setValue('targetId', target.id)
  }, [form, target])

  const handleSubmit = async (values: CheckFormValues) => {
    const typedKey = values.mode === 'typed' ? values.apiKey : undefined
    await props.onSubmit(values.targetId, typedKey)
  }

  return (
    <Dialog
      open={target != null}
      onOpenChange={(open) => {
        if (!props.isChecking) props.onOpenChange(open)
      }}
      title={t('Check now')}
      description={
        target ? (
          <span className='flex flex-wrap items-center gap-1.5'>
            <GroupBadge group={target.group} size='sm' copyable={false} />
            <span>{chosen?.model_name ?? target.model_name}</span>
          </span>
        ) : undefined
      }
      contentClassName='sm:max-w-lg'
      contentHeight='auto'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            disabled={props.isChecking}
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='group-iq-check-form'
            disabled={props.isChecking}
          >
            {props.isChecking ? t('Starting...') : t('Check now')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id='group-iq-check-form'
          onSubmit={form.handleSubmit(handleSubmit)}
          className='space-y-4'
        >
          {choices.length > 0 && (
            <FormField
              control={form.control}
              name='targetId'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Check to run')}</FormLabel>
                  <FormControl>
                    <RadioGroup
                      value={String(field.value)}
                      onValueChange={(value) => field.onChange(Number(value))}
                      className='grid gap-2'
                    >
                      {choices.map((check) => (
                        <Label
                          key={check.target.id}
                          htmlFor={`group-iq-check-${check.target.id}`}
                          className={cn(
                            'hover:border-primary/40 focus-within:border-primary/50 has-data-[checked]:border-primary has-data-[checked]:ring-primary/20 bg-card border-muted flex cursor-pointer items-start gap-3 rounded-xl border p-3 font-normal transition-all has-data-[checked]:ring-2'
                          )}
                        >
                          <RadioGroupItem
                            id={`group-iq-check-${check.target.id}`}
                            value={String(check.target.id)}
                          />
                          <span className='flex min-w-0 flex-col gap-1'>
                            <span className='text-sm leading-none font-semibold'>
                              {check.target.model_name}
                            </span>
                            <span className='text-muted-foreground text-xs'>
                              {providerLabel(providerOf(check.target), t)} ·{' '}
                              {scopeOf(check.target) === 'audit'
                                ? t('Full audit')
                                : t('Reasoning and vision')}
                              {next?.target.id === check.target.id && (
                                <span className='text-primary'>
                                  {' '}
                                  · {t('next in turn')}
                                </span>
                              )}
                            </span>
                          </span>
                        </Label>
                      ))}
                    </RadioGroup>
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}
          <FormField
            control={form.control}
            name='mode'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Key for this check')}</FormLabel>
                <FormControl>
                  <RadioGroup
                    value={field.value}
                    onValueChange={(value) => {
                      form.clearErrors('apiKey')
                      field.onChange(value as KeyMode)
                    }}
                    className='grid gap-2'
                  >
                    {KEY_MODES.map((option) => (
                      <Label
                        key={option.value}
                        htmlFor={`group-iq-key-${option.value}`}
                        className={cn(
                          'hover:border-primary/40 focus-within:border-primary/50 has-data-[checked]:border-primary has-data-[checked]:ring-primary/20 bg-card border-muted flex cursor-pointer items-start gap-3 rounded-xl border p-3 font-normal transition-all has-data-[checked]:ring-2'
                        )}
                      >
                        <RadioGroupItem
                          id={`group-iq-key-${option.value}`}
                          value={option.value}
                        />
                        <span className='text-sm leading-none font-semibold'>
                          {t(option.titleKey)}
                        </span>
                      </Label>
                    ))}
                  </RadioGroup>
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          {mode === 'typed' && (
            <FormField
              control={form.control}
              name='apiKey'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Gateway key')}</FormLabel>
                  <FormControl>
                    <PasswordInput
                      autoComplete='off'
                      placeholder={t('sk-...')}
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}
        </form>
      </Form>
    </Dialog>
  )
}
