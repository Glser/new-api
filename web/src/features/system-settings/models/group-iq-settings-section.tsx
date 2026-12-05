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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMemo, useRef } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { GROUP_IQ_SETTING_KEYS } from '../lib/group-iq-setting-keys'
import { safeNumberFieldProps } from '../utils/numeric-field'

const MIN_RETENTION_DAYS = 1
const MAX_RETENTION_DAYS = 365
const DEFAULT_RETENTION_DAYS = 30

const createGroupIqSchema = (
  t: (key: string, params?: Record<string, unknown>) => string
) =>
  z
    .object({
      gatewayAddress: z.string(),
      retentionDays: z.coerce
        .number()
        .int(t('Enter a whole number'))
        .min(
          MIN_RETENTION_DAYS,
          t('Detection results must be kept between {{min}} and {{max}} days', {
            min: MIN_RETENTION_DAYS,
            max: MAX_RETENTION_DAYS,
          })
        )
        .max(
          MAX_RETENTION_DAYS,
          t('Detection results must be kept between {{min}} and {{max}} days', {
            min: MIN_RETENTION_DAYS,
            max: MAX_RETENTION_DAYS,
          })
        ),
    })
    .superRefine((values, ctx) => {
      if (
        values.gatewayAddress.trim() !== '' &&
        !isPlainHttpUrl(stripVersionSuffix(values.gatewayAddress.trim()))
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['gatewayAddress'],
          message: t(
            'Detection gateway address must be an http or https URL without credentials, a query or a fragment'
          ),
        })
      }
    })

type GroupIqFormValues = z.output<ReturnType<typeof createGroupIqSchema>>
type GroupIqFormInput = z.input<ReturnType<typeof createGroupIqSchema>>

/** An http(s) URL without credentials, a query or a fragment. */
function isPlainHttpUrl(value: string): boolean {
  try {
    const url = new URL(value)
    return (
      (url.protocol === 'http:' || url.protocol === 'https:') &&
      url.username === '' &&
      url.password === '' &&
      url.search === '' &&
      url.hash === ''
    )
  } catch {
    return false
  }
}

function stripVersionSuffix(value: string): string {
  return value.replace(/\/+$/, '').replace(/\/v1$/i, '')
}

type GroupIqSettingsSectionProps = {
  defaultValues: {
    gatewayAddress: string
    retentionDays: string
  }
}

type NormalizedValues = {
  gatewayAddress: string
  retentionDays: string
}

function normalizeValues(values: GroupIqFormValues): NormalizedValues {
  return {
    gatewayAddress: values.gatewayAddress.trim(),
    retentionDays: String(values.retentionDays),
  }
}

// The retention field is a number input, so its default must be a number:
// handed a string, the input shows nothing and the form starts out invalid.
function retentionDaysOrDefault(value: string): number {
  const days = Number(value)
  return Number.isFinite(days) && days >= MIN_RETENTION_DAYS
    ? days
    : DEFAULT_RETENTION_DAYS
}

function toFormInput(
  defaults: GroupIqSettingsSectionProps['defaultValues']
): GroupIqFormInput {
  return {
    gatewayAddress: defaults.gatewayAddress,
    retentionDays: retentionDaysOrDefault(defaults.retentionDays),
  }
}

/** Where group detection runs and how long it keeps results. */
export function GroupIqSettingsSection(props: GroupIqSettingsSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const groupIqSchema = createGroupIqSchema(t)
  const formDefaults = useMemo(
    () => toFormInput(props.defaultValues),
    [props.defaultValues]
  )
  const baselineRef = useRef<NormalizedValues>(
    normalizeValues({
      gatewayAddress: props.defaultValues.gatewayAddress,
      retentionDays: retentionDaysOrDefault(props.defaultValues.retentionDays),
    })
  )

  const form = useForm<GroupIqFormInput, unknown, GroupIqFormValues>({
    resolver: zodResolver(groupIqSchema),
    defaultValues: formDefaults,
  })

  useResetForm(form, formDefaults)

  const onSubmit = async (values: GroupIqFormValues) => {
    const normalized = normalizeValues(values)
    const changes: Array<{ key: string; value: string }> = []
    if (normalized.gatewayAddress !== baselineRef.current.gatewayAddress) {
      changes.push({
        key: GROUP_IQ_SETTING_KEYS.gatewayAddress,
        value: normalized.gatewayAddress,
      })
    }
    if (normalized.retentionDays !== baselineRef.current.retentionDays) {
      changes.push({
        key: GROUP_IQ_SETTING_KEYS.retentionDays,
        value: normalized.retentionDays,
      })
    }

    if (changes.length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    for (const change of changes) {
      await updateOption.mutateAsync(change)
    }
    baselineRef.current = normalized
  }

  return (
    <SettingsSection title={t('Group Detection')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />

          <div className='flex min-w-0 flex-col gap-4'>
            <p className='text-muted-foreground text-sm'>
              {t(
                'Group Detection asks a third-party service to check how well each group reasons. The service calls this gateway with a temporary key that is destroyed after every check.'
              )}
            </p>

            <FormField
              control={form.control}
              name='gatewayAddress'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Detection gateway address')}</FormLabel>
                  <FormControl>
                    <Input placeholder='https://api.example.com' {...field} />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'The public address of this gateway that the detection service calls. A trailing "/v1" is ignored. Leave empty to use the server address from the site settings.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='retentionDays'
              render={({ field }) => (
                <FormItem className='max-w-sm'>
                  <FormLabel>
                    {t('Keep detection results for (days)')}
                  </FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={MIN_RETENTION_DAYS}
                      max={MAX_RETENTION_DAYS}
                      step='1'
                      {...safeNumberFieldProps(field)}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Older results are deleted by the daily cleanup. The latest result of every group is always kept.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
