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
import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'

import { GroupMultiplierBadge } from '@/components/group-badge'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

import { formatPriceRatio, getPriceDiscount } from '../lib/usd-price'

type PriceDiscountProps = {
  groupRatio: number
  usdOfficial: boolean
  mixedCurrencies?: boolean
  /** What the group is, as an administrator described it; shown at the top of the hint when given. */
  description?: string
}

export function PriceDiscountHint(
  props: PriceDiscountProps & {
    children: ReactElement
    variant?: 'group' | 'summary'
  }
) {
  const { t } = useTranslation()
  const discount = getPriceDiscount(props.groupRatio, props.usdOfficial)
  const effectiveRatio = formatPriceRatio(discount.effectiveRatio)
  const groupRatio = formatPriceRatio(discount.groupRatio)
  const description = props.description?.trim()
  const isGroup = props.variant === 'group'

  return (
    <Tooltip>
      <TooltipTrigger render={props.children} />
      <TooltipContent className='block max-w-72 space-y-2'>
        {isGroup ? (
          description && (
            <p className='border-b pb-2 font-medium whitespace-pre-line'>
              {t(description)}
            </p>
          )
        ) : (
          <p className='font-medium'>{t('Price calculation')}</p>
        )}
        <dl className='grid grid-cols-[auto_1fr] items-center gap-x-5 gap-y-1.5'>
          {isGroup && (
            <>
              <dt className='text-muted-foreground'>
                {t('Actual multiplier')}
              </dt>
              <dd className='text-right font-mono tabular-nums'>
                ×{groupRatio}
              </dd>
            </>
          )}
          {props.usdOfficial && (
            <>
              <dt className='text-muted-foreground'>
                {t('Fixed exchange rate')}
              </dt>
              <dd className='text-right font-mono whitespace-nowrap'>
                1 USD = {discount.exchangeRate} CNY
              </dd>
            </>
          )}
          {isGroup ? (
            <>
              <dt className='font-medium'>{t('Discount ratio')}</dt>
              <dd className='flex flex-col items-end gap-1 font-mono font-semibold tabular-nums'>
                <span className='rounded bg-lime-400 px-1.5 text-black'>
                  {props.mixedCurrencies && 'USD '}×{effectiveRatio}
                </span>
                {props.mixedCurrencies && (
                  <span className='rounded bg-lime-400 px-1.5 text-black'>
                    CNY ×{groupRatio}
                  </span>
                )}
              </dd>
            </>
          ) : (
            <>
              <dt className='text-muted-foreground'>{t('Price ratio')}</dt>
              <dd className='text-right font-mono tabular-nums'>
                {props.usdOfficial ? `÷ ${discount.exchangeRate} = ` : '×'}
                {effectiveRatio}
              </dd>
            </>
          )}
        </dl>
        {!isGroup && (
          <p className='text-muted-foreground border-t pt-2'>
            {t('Group price divided by official price in the same currency.')}
            {discount.discountPercent > 0 && (
              <span className='text-foreground ml-1 font-medium'>
                {t('Save {{percent}}%', { percent: discount.discountPercent })}
              </span>
            )}
          </p>
        )}
      </TooltipContent>
    </Tooltip>
  )
}

export function PriceRatioBadge(
  props: PriceDiscountProps & {
    className?: string
    showOfficialPrice?: boolean
  }
) {
  const { t } = useTranslation()
  const discount = getPriceDiscount(props.groupRatio, props.usdOfficial)
  return (
    <PriceDiscountHint
      variant={props.showOfficialPrice ? 'group' : 'summary'}
      description={props.description}
      groupRatio={props.groupRatio}
      usdOfficial={props.usdOfficial}
    >
      <span
        tabIndex={0}
        className='focus-visible:outline-ring inline-flex cursor-help items-center gap-1.5 rounded whitespace-nowrap focus-visible:outline-2'
      >
        {props.showOfficialPrice && (
          <span className='text-muted-foreground font-sans text-xs'>
            {t('Official price')}
          </span>
        )}
        <GroupMultiplierBadge
          ratio={discount.effectiveRatio}
          label={`×${formatPriceRatio(discount.effectiveRatio)}`}
          className={cn(
            'h-auto min-w-0 rounded border-0 bg-lime-400 px-1.5 py-px text-[11px] font-semibold text-black tabular-nums',
            props.className
          )}
        />
      </span>
    </PriceDiscountHint>
  )
}
