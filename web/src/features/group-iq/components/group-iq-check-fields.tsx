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

You should obtain a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { X } from 'lucide-react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { safeNumberFieldProps } from '@/features/system-settings/utils/numeric-field'

import {
  findProvider,
  providerFormDefaults,
  providerLabel,
  type GroupIqGroupChecksFormInput,
} from '../lib'
import type { GroupIqOptions, GroupIqScope } from '../types'

// The form as it is being filled in: a number field may still hold text.
type CheckForm = UseFormReturn<GroupIqGroupChecksFormInput>

/**
 * The fields of one check of a group: the service that runs it, what it
 * measures, the model it sends and how often it runs. What belongs to the
 * card, the group, the icon and the quiet hours, is not here: the form has
 * them once, above the checks.
 */
export function GroupIqCheckFields(props: {
  form: CheckForm
  /** Where this check sits in the form's list of checks. */
  index: number
  options?: GroupIqOptions
  /** The group of the card, for the list of models the gateway serves in it. */
  group: string
  /** The models the other checks send, which this one may not repeat. */
  otherModels: string[]
  /** Shown to take this check out of the list. Absent for the check that has to stay. */
  onRemove?: () => void
}) {
  const { t } = useTranslation()
  // The form's name for one of this check's fields, typed as that field's own
  // path, so that reading it gives the type of that field and nothing wider.
  function at<
    Field extends
      | 'provider'
      | 'scope'
      | 'model_name'
      | 'interval_minutes'
      | 'provider_endpoint',
  >(field: Field): `checks.${number}.${Field}` {
    return `checks.${props.index}.${field}`
  }
  // The value of one of this check's fields, read with the type that field has.
  function watch<Field extends 'provider' | 'scope' | 'model_name'>(
    field: Field
  ): GroupIqGroupChecksFormInput['checks'][number][Field] {
    return props.form.watch(at(field))
  }
  const set = (
    field: 'provider' | 'scope' | 'model_name' | 'provider_endpoint',
    value: string
  ) =>
    props.form.setValue(at(field), value as never, {
      shouldDirty: true,
      shouldValidate: true,
    })

  const providerName = watch('provider') ?? 'chanshui'
  const scope = watch('scope') ?? 'reasoning'
  const model = watch('model_name') ?? ''
  const provider = findProvider(props.options, providerName)
  const scopes = provider?.scopes ?? ['reasoning']
  function scopeLabel(value: GroupIqScope) {
    return value === 'audit' ? t('Full audit') : t('Reasoning and vision')
  }
  const modelOptions = (
    props.options?.models_by_group?.[props.group] ?? []
  ).map((name) => ({ value: name, label: name }))
  // A model another check of the group sends would clash with it on the server.
  const repeated =
    model.trim() !== '' && props.otherModels.includes(model.trim())

  return (
    <div className='space-y-4'>
      <FormField
        control={props.form.control}
        name={at('provider')}
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Detection service')}</FormLabel>
            <Select
              items={(props.options?.providers ?? []).map((item) => ({
                value: item.name,
                label: providerLabel(item.name, t),
              }))}
              value={field.value}
              onValueChange={(value) => {
                const next = (props.options?.providers ?? []).find(
                  (item) => item.name === value
                )
                if (next && next.name !== field.value) {
                  // Another service checks with other fields: switching
                  // puts the new service's first valid choice in each of
                  // them. The group and the interval are the
                  // administrator's and are left as they are.
                  set('provider', next.name)
                  set(
                    'scope',
                    next.scopes.includes(scope)
                      ? scope
                      : (next.scopes[0] ?? 'reasoning')
                  )
                  set('provider_endpoint', next.address ?? '')
                  const defaults = providerFormDefaults(
                    props.options,
                    next.name
                  )
                  set('model_name', defaults.model_name)
                }
              }}
            >
              <FormControl>
                <SelectTrigger className='w-full'>
                  <SelectValue />
                </SelectTrigger>
              </FormControl>
              <SelectContent alignItemWithTrigger={false}>
                {(props.options?.providers ?? []).map((item) => (
                  <SelectItem key={item.name} value={item.name}>
                    {providerLabel(item.name, t)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <FormMessage />
          </FormItem>
        )}
      />

      {scopes.length > 1 && (
        <FormField
          control={props.form.control}
          name={at('scope')}
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('What to check')}</FormLabel>
              <Select
                items={scopes.map((item) => ({
                  value: item,
                  label: scopeLabel(item),
                }))}
                value={field.value}
                onValueChange={(value) => {
                  if (value !== null) field.onChange(value)
                }}
              >
                <FormControl>
                  <SelectTrigger className='w-full'>
                    <SelectValue />
                  </SelectTrigger>
                </FormControl>
                <SelectContent alignItemWithTrigger={false}>
                  {scopes.map((item) => (
                    <SelectItem key={item} value={item}>
                      {scopeLabel(item)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <FormMessage />
            </FormItem>
          )}
        />
      )}

      <FormField
        control={props.form.control}
        name={at('model_name')}
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Model')}</FormLabel>
            <FormControl>
              <Combobox
                options={modelOptions}
                disabled={!props.group}
                value={field.value}
                onValueChange={(value) => {
                  field.onChange(value ?? '')
                }}
                placeholder={
                  props.group
                    ? t('Model name this gateway serves')
                    : t('Select a group')
                }
                allowCustomValue
              />
            </FormControl>
            {repeated && (
              <FormMessage>
                {t('Another check of this group sends that model')}
              </FormMessage>
            )}
            <FormMessage />
          </FormItem>
        )}
      />

      <FormField
        control={props.form.control}
        name={at('interval_minutes')}
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Check interval (minutes)')}</FormLabel>
            <FormControl>
              <Input
                type='number'
                min={props.options?.min_interval}
                max={props.options?.max_interval}
                step='1'
                {...safeNumberFieldProps(field)}
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />

      {props.onRemove && (
        <div className='flex justify-end'>
          <Button
            type='button'
            size='xs'
            variant='ghost'
            onClick={props.onRemove}
          >
            <X className='mr-1 size-3.5' aria-hidden='true' />
            {t('Remove this check')}
          </Button>
        </div>
      )}
    </div>
  )
}
