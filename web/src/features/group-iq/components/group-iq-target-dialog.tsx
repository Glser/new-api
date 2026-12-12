import { Plus } from 'lucide-react'
import { useEffect, useMemo } from 'react'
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
import { Switch } from '@/components/ui/switch'

import {
  defaultGroupChecksInput,
  groupChecksInputToRequest,
  groupChecksResolver,
  groupChecksToInput,
  newCheckInput,
  type GroupIqGroupChecksFormInput,
  type GroupIqGroupChecksFormValues,
} from '../lib'
import type {
  GroupIqBoardRow,
  GroupIqGroupChecksInput,
  GroupIqOptions,
} from '../types'
import { GroupIqCheckFields } from './group-iq-check-fields'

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
  /** The group being edited, with every check it has; absent when adding a group. */
  row?: GroupIqBoardRow | null
  isSaving?: boolean
  /** Rejects when the save fails, which keeps the dialog open. */
  onSubmit: (input: GroupIqGroupChecksInput) => Promise<void>
}

/**
 * Add a group, or edit one. What belongs to the card, the group, the icon,
 * the row tag and the quiet hours, is written once. What belongs to a check,
 * the service, the scope, the model and the interval, is written for the
 * first check, and for each further one once mixed checking is turned on: a
 * group checked by several services or models is checked once an interval
 * and turns over to the next of them each time.
 */
export function GroupIqTargetDialog(props: GroupIqTargetDialogProps) {
  const { t } = useTranslation()
  const { options, row } = props
  const isSaving = props.isSaving ?? false
  const isEditMode = row != null
  const resolver = useMemo(() => groupChecksResolver(t, options), [t, options])

  const form = useForm<
    GroupIqGroupChecksFormInput,
    unknown,
    GroupIqGroupChecksFormValues
  >({
    resolver,
    defaultValues: defaultGroupChecksInput(options ?? emptyOptions()),
  })

  useEffect(() => {
    if (!props.open) return
    form.reset(
      row
        ? groupChecksToInput(row)
        : defaultGroupChecksInput(options ?? emptyOptions())
    )
    // The form is reset when it opens and for the group it is opened for.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [form, props.open, row])

  const group = form.watch('group')
  const mixed = form.watch('mixed')
  const checks = form.watch('checks')
  const ids = row?.checks.map((check) => check.target.id) ?? []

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

  function changeGroup(next: string | null) {
    if (!next || next === group) return
    form.setValue('group', next, { shouldDirty: true })
    // A model is the gateway's name in the group, so a model that the next
    // group does not serve is cleared, in every check.
    const serves = options?.models_by_group?.[next] ?? []
    checks.forEach((check, index) => {
      if (!serves.includes(check.model_name)) {
        form.setValue(`checks.${index}.model_name`, '', { shouldDirty: true })
      }
    })
  }

  /** The interval of the first check, which a new check starts with. A number is typed before it reaches the form, as the field's own value may still be text. */
  function firstInterval(): number {
    const value = Number(form.getValues('checks')[0]?.interval_minutes)
    return Number.isFinite(value) && value > 0 ? value : 60
  }

  /** Turning mixed checking off keeps the first check; the others are not saved. */
  function toggleMixed(on: boolean) {
    form.setValue('mixed', on, { shouldDirty: true, shouldValidate: on })
    if (on && checks.length < 2) {
      const first = form.getValues('checks')[0]
      if (first) {
        form.setValue('checks', [first, newCheckInput(firstInterval())])
      }
    }
  }

  function addCheck() {
    form.setValue(
      'checks',
      [...form.getValues('checks'), newCheckInput(firstInterval())],
      { shouldDirty: true }
    )
  }

  function removeCheck(index: number) {
    const rest = form.getValues('checks').filter((_, at) => at !== index)
    form.setValue('checks', rest, { shouldDirty: true })
    // The checks left keep their models, so nothing else changes; if one is
    // left, mixed checking is off, as one check is all there is.
    if (rest.length < 2) form.setValue('mixed', false, { shouldDirty: true })
  }

  const handleSubmit = async (values: GroupIqGroupChecksFormValues) => {
    // Where each check is sent is its service's own address. The form never
    // asks for it, and the server ignores whatever a request carries.
    await props.onSubmit(groupChecksInputToRequest(values, ids))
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
          {/* What belongs to the card */}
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
          </fieldset>

          {/* What belongs to each check */}
          <div className='space-y-3'>
            {isEditMode && (
              <FormField
                control={form.control}
                name='mixed'
                render={({ field }) => (
                  <FormItem className='space-y-2'>
                    <FormLabel className='flex items-center justify-between gap-3 font-medium'>
                      <span>{t('Mixed checking')}</span>
                      <Switch
                        size='sm'
                        checked={field.value}
                        onCheckedChange={toggleMixed}
                        aria-label={t('Mixed checking')}
                      />
                    </FormLabel>
                  </FormItem>
                )}
              />
            )}

            {/* With mixed checking off only the first check is saved, so only
                it is shown: the others stay in the form, and come back as
                they were if it is turned on again before the dialog closes. */}
            {checks
              .filter((_, index) => mixed || index === 0)
              .map((check) => {
                const index = checks.indexOf(check)
                return (
                  <div
                    key={check.key}
                    className='border-border space-y-4 rounded-xl border p-3'
                  >
                    {checks.length > 1 && (
                      <p className='text-muted-foreground text-xs font-medium'>
                        {t('Check {{number}}', { number: index + 1 })}
                      </p>
                    )}
                    <GroupIqCheckFields
                      form={form}
                      index={index}
                      options={options}
                      group={group}
                      otherModels={checks
                        .filter((_, at) => at !== index)
                        .map((other) => other.model_name.trim())
                        .filter((name) => name !== '')}
                      onRemove={
                        index === 0 ? undefined : () => removeCheck(index)
                      }
                    />
                  </div>
                )
              })}

            {mixed && (
              <Button
                type='button'
                variant='outline'
                size='sm'
                className='w-full'
                onClick={addCheck}
              >
                <Plus className='mr-2 size-4' aria-hidden='true' />
                {t('Add another check')}
              </Button>
            )}
          </div>
        </form>
      </Form>
    </Dialog>
  )
}
