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
  findModel,
  findProvider,
  providerFormDefaults,
  providerLabel,
  runChoices,
  targetToInput,
  type GroupIqTargetFormInput,
} from '../lib'
import type {
  GroupIqOptions,
  GroupIqProviderName,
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
    question_id: '',
    min_interval: 10,
    max_interval: 43200,
    gateway_address: '',
    groups: [],
    models_by_group: {},
    checkable: {},
  }
}

/** Label the reasoning effort the way the rest of the console does. */
function effortLabel(effort: string, t: (key: string) => string): string {
  switch (effort) {
    case 'low':
      return t('Low')
    case 'medium':
      return t('Medium')
    case 'high':
      return t('High')
    case 'xhigh':
      return t('Extra high')
    default:
      return effort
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
  const isZtest = providerName === 'ztest'
  const scopes = provider?.scopes ?? ['reasoning']
  function scopeLabel(value: GroupIqScope) {
    if (value === 'audit') return t('Full audit')
    return isZtest ? t('Reasoning only') : t('Reasoning and vision')
  }

  const attempts = runChoices(provider)
  const providerModelId = form.watch('provider_model_id') ?? ''
  // Memoized so the effect below does not run on every render.
  const efforts = useMemo(
    () => findModel(options, providerName, providerModelId)?.efforts ?? [],
    [options, providerModelId, providerName]
  )

  // Picking another model may leave an effort that model does not support.
  useEffect(() => {
    const lastEffort = efforts.at(-1)
    if (
      lastEffort !== undefined &&
      !efforts.includes(form.getValues('effort'))
    ) {
      form.setValue('effort', lastEffort, {
        shouldDirty: isEditMode,
        shouldValidate: form.formState.isSubmitted,
      })
    }
  }, [efforts, form, isEditMode])

  // Another service checks with other fields: one takes a model from a list
  // and an attempt count, the other a model name of any kind. Switching puts
  // the new service's first valid choice in each of them, and clears what
  // the form said about the old ones. The group and the interval are the
  // administrator's and are left as they are.
  const changeProvider = (next: GroupIqProviderName) => {
    const nextProvider = findProvider(options, next)
    const nextScope = nextProvider?.scopes.includes(scope)
      ? scope
      : (nextProvider?.scopes[0] ?? 'reasoning')
    form.setValue('provider', next)
    form.setValue('scope', nextScope)
    form.setValue('provider_endpoint', nextProvider?.address ?? '')
    const defaults = providerFormDefaults(options, next)
    form.setValue('provider_model_id', defaults.provider_model_id)
    form.setValue('model_name', defaults.model_name)
    form.setValue('effort', defaults.effort)
    form.setValue('runs', defaults.runs)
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
    if (!isZtest) return names.map((name) => ({ value: name, label: name }))

    const enabled = new Set(names)
    return (provider?.models ?? [])
      .filter(
        (model) =>
          enabled.has(model.code) ||
          (target?.group === group &&
            target.provider_model_id === model.provider_model_id)
      )
      .map((model) => ({
        value: model.provider_model_id,
        label: `${model.name} (${model.code})`,
      }))
  }, [group, isZtest, options, provider, target])

  function changeGroup(next: string | null) {
    if (!next || next === group) return
    form.setValue('group', next, { shouldDirty: true })
    const name = form.getValues('model_name')
    if (!options?.models_by_group?.[next]?.includes(name)) {
      form.setValue('model_name', '')
      form.setValue('provider_model_id', '')
      form.setValue('effort', '')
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
                      changeProvider(next.name)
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

          {isZtest ? (
            <FormField
              control={form.control}
              name='provider_model_id'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Model')}</FormLabel>
                  <FormControl>
                    <Combobox
                      options={modelOptions}
                      disabled={!group}
                      value={field.value}
                      onValueChange={(value) => {
                        if (value !== null) {
                          const code = findModel(
                            options,
                            providerName,
                            value
                          )?.code
                          form.setValue('model_name', code ?? '', {
                            shouldDirty: isEditMode,
                          })
                          field.onChange(value)
                        }
                      }}
                      placeholder={
                        group ? t('Select model') : t('Select a group')
                      }
                      searchPlaceholder={
                        group ? t('Search models...') : t('Select a group')
                      }
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          ) : (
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
          )}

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

          {isZtest && (
            <FormField
              control={form.control}
              name='effort'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Reasoning effort')}</FormLabel>
                  <Select
                    items={efforts.map((effort) => ({
                      value: effort,
                      label: effortLabel(effort, t),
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
                      {efforts.map((effort) => (
                        <SelectItem key={effort} value={effort}>
                          {effortLabel(effort, t)}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}

          <div className={isZtest ? 'grid gap-4 sm:grid-cols-2' : undefined}>
            {isZtest && (
              <FormField
                control={form.control}
                name='runs'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Attempts per check')}</FormLabel>
                    <Select
                      items={attempts.map((count) => ({
                        value: String(count),
                        label: String(count),
                      }))}
                      value={String(field.value)}
                      onValueChange={(value) => {
                        if (value !== null) field.onChange(Number(value))
                      }}
                    >
                      <FormControl>
                        <SelectTrigger className='w-full'>
                          <SelectValue />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent alignItemWithTrigger={false}>
                        {attempts.map((count) => (
                          <SelectItem key={count} value={String(count)}>
                            {count}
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
          </div>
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
