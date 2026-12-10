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
import { useEffect, useMemo } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { LobeIconField } from '@/components/lobe-icon-field'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import type { ComboboxInputOption } from '@/components/ui/combobox-input'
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { safeNumberFieldProps } from '@/features/system-settings/utils/numeric-field'

import {
  createTargetSchema,
  defaultTargetInput,
  findProvider,
  providerFormDefaults,
  providerLabel,
  targetToInput,
  type GroupIqTargetFormInput,
} from '../lib'
import type {
  GroupIqOptions,
  GroupIqScope,
  GroupIqTarget,
  GroupIqTargetInput,
} from '../types'

const TARGET_FORM_ID = 'group-iq-target-form'

/** The shape the form needs before the options have loaded. */
function emptyOptions(): GroupIqOptions {
  return {
    default_provider: 'chanshui',
    default_scope: 'reasoning',
    providers: [],
    min_interval: 10,
    max_interval: 43200,
    gateway_address: '',
    groups: [],
    models_by_group: {},
    checkable: {},
  }
}

type GroupIqTargetDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  options?: GroupIqOptions
  /** The target being edited; absent when adding one. */
  target?: GroupIqTarget | null
  isSaving?: boolean
  /** Rejects when the save fails, which keeps the dialog open. */
  onSubmit: (input: GroupIqTargetInput) => Promise<void>
}

export function GroupIqTargetDialog(props: GroupIqTargetDialogProps) {
  const { t } = useTranslation()
  const { options, target } = props
  const isSaving = props.isSaving ?? false
  const isEditMode = target != null
  const targetSchema = createTargetSchema(t, options)

  const form = useForm<GroupIqTargetFormInput, unknown, GroupIqTargetInput>({
    resolver: zodResolver(targetSchema),
    defaultValues: defaultTargetInput(options ?? emptyOptions()),
  })

  useEffect(() => {
    if (!props.open) return
    form.reset(
      target
        ? targetToInput(target)
        : defaultTargetInput(options ?? emptyOptions())
    )
  }, [form, options, props.open, target])

  const group = form.watch('group')
  const providerName = form.watch('provider') ?? 'chanshui'
  const scope = form.watch('scope') ?? 'reasoning'
  const provider = findProvider(options, providerName)
  const scopes = provider?.scopes ?? ['reasoning']
  function scopeLabel(value: GroupIqScope) {
    if (value === 'audit') return t('Full audit')
    return t('Reasoning and vision')
  }

  const groupOptions = useMemo<ComboboxInputOption[]>(() => {
    const checkable = options?.checkable ?? {}
    return (options?.groups ?? [])
      .filter((group) => group !== 'auto')
      .sort((a, b) => a.localeCompare(b))
      .map((group) => ({
        value: group,
        label:
          checkable[group] === false
            ? `${group} — ${t('cannot be checked')}`
            : group,
        disabled: checkable[group] === false,
      }))
  }, [options, t])

  const modelOptions = useMemo<ComboboxInputOption[]>(() => {
    const names = options?.models_by_group?.[group] ?? []
    return names.map((name) => ({ value: name, label: name }))
  }, [group, options])

  function changeGroup(next: string | null) {
    if (!next || next === group) return
    form.setValue('group', next, { shouldDirty: true })
    const name = form.getValues('model_name')
    if (!options?.models_by_group?.[next]?.includes(name)) {
      form.setValue('model_name', '')
    }
  }

  const handleSubmit = async (values: GroupIqTargetInput) => {
    // Where the check is sent is the service's own address. The form never
    // asks for it, and the server ignores whatever a request carries.
    await props.onSubmit({
      ...values,
      provider_endpoint: provider?.address ?? '',
    })
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={(open) => {
        if (!isSaving) props.onOpenChange(open)
      }}
      title={
        isEditMode ? t('Edit detection target') : t('Add detection target')
      }
      contentClassName='sm:max-w-lg'
      contentHeight='auto'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            disabled={isSaving}
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={TARGET_FORM_ID} disabled={isSaving}>
            {isEditMode ? t('Save') : t('Add')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={TARGET_FORM_ID}
          onSubmit={form.handleSubmit(handleSubmit)}
          className='space-y-4'
        >
          <FormField
            control={form.control}
            name='provider'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Detection service')}</FormLabel>
                <Select
                  items={(options?.providers ?? []).map((item) => ({
                    value: item.name,
                    label: providerLabel(item.name, t),
                  }))}
                  value={field.value}
                  onValueChange={(value) => {
                    const next = (options?.providers ?? []).find(
                      (item) => item.name === value
                    )
                    if (next && next.name !== field.value) {
                      // Another service checks with other fields: switching
                      // puts the new service's first valid choice in each of
                      // them. The group and the interval are the
                      // administrator's and are left as they are.
                      form.setValue('provider', next.name)
                      const nextScope = next.scopes.includes(scope)
                        ? scope
                        : (next.scopes[0] ?? 'reasoning')
                      form.setValue('scope', nextScope)
                      form.setValue('provider_endpoint', next.address ?? '')
                      const defaults = providerFormDefaults(options, next.name)
                      form.setValue('model_name', defaults.model_name)
                    }
                  }}
                >
                  <FormControl>
                    <SelectTrigger className='w-full'>
                      <SelectValue />
                    </SelectTrigger>
                  </FormControl>
                  <SelectContent alignItemWithTrigger={false}>
                    {(options?.providers ?? []).map((item) => (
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
              control={form.control}
              name='scope'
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
            control={form.control}
            name='group'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Group')}</FormLabel>
                <FormControl>
                  <Combobox
                    options={groupOptions}
                    value={field.value}
                    onValueChange={changeGroup}
                    placeholder={t('Select a group')}
                    searchPlaceholder={t('Search groups...')}
                    // The dialog focuses this field on open. Opening the list
                    // then would hide the selected group behind an empty
                    // search box.
                    openOnFocus={false}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='model_name'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Model')}</FormLabel>
                <FormControl>
                  <Combobox
                    options={modelOptions}
                    disabled={!group}
                    value={field.value}
                    onValueChange={(value) => {
                      field.onChange(value ?? '')
                    }}
                    placeholder={
                      group
                        ? t('Model name this gateway serves')
                        : t('Select a group')
                    }
                    allowCustomValue
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='icon'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Icon')}</FormLabel>
                <FormControl>
                  <LobeIconField
                    value={field.value}
                    onChange={field.onChange}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='row_tag'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Board row tag')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder={t('Claude, GPT, ...')}
                    maxLength={32}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Cards with the same tag sit on the same board row. Leave empty to place by order alone.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='interval_minutes'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Check interval (minutes)')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={options?.min_interval}
                    max={options?.max_interval}
                    step='1'
                    {...safeNumberFieldProps(field)}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <fieldset className='space-y-2'>
            <legend className='text-sm font-medium'>
              {t('Scheduled check quiet hours (Beijing time)')}
            </legend>
            <div className='grid grid-cols-2 gap-3'>
              {(['quiet_start', 'quiet_end'] as const).map((name) => (
                <FormField
                  key={name}
                  control={form.control}
                  name={name}
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>
                        {name === 'quiet_start'
                          ? t('Pause at')
                          : t('Resume at')}
                      </FormLabel>
                      <FormControl>
                        <Input type='time' step={60} {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              ))}
            </div>
            <p className='text-muted-foreground text-xs'>
              {t('Use the same time for both to allow checks all day.')}
            </p>
          </fieldset>
        </form>
      </Form>
    </Dialog>
  )
}
