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
import { useRouterState } from '@tanstack/react-router'
import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
  type PointerEvent,
} from 'react'
import { useTranslation } from 'react-i18next'

import { useTheme } from '@/context/theme-provider'
import { useStatus } from '@/hooks/use-status'
import { loadEmotionBall, type EmotionBallInstance } from '@/lib/emotion-ball'
import { isValidHttpUrl, splitHttpUrlList } from '@/lib/http-url-list'

const POSITION_STORAGE_KEY = 'contact-support-widget-position'
const BUTTON_SIZE = 56
const VIEWPORT_MARGIN = 24
const DRAG_THRESHOLD = 6
const DISPLAY_DURATION_MS = 5000

type WidgetPosition = {
  x: number
  y: number
}

type DragState = {
  pointerId: number
  startX: number
  startY: number
  originX: number
  originY: number
  moved: boolean
}

function getDefaultPosition(): WidgetPosition {
  if (typeof window === 'undefined') {
    return { x: VIEWPORT_MARGIN, y: VIEWPORT_MARGIN }
  }

  return {
    x: window.innerWidth - BUTTON_SIZE - VIEWPORT_MARGIN,
    y: window.innerHeight - BUTTON_SIZE - VIEWPORT_MARGIN,
  }
}

function clampPosition(position: WidgetPosition): WidgetPosition {
  if (typeof window === 'undefined') {
    return position
  }

  const maxX = Math.max(
    VIEWPORT_MARGIN,
    window.innerWidth - BUTTON_SIZE - VIEWPORT_MARGIN
  )
  const minY = VIEWPORT_MARGIN + 48
  const maxY = Math.max(
    minY,
    window.innerHeight - BUTTON_SIZE - VIEWPORT_MARGIN
  )

  return {
    x: Math.min(Math.max(position.x, VIEWPORT_MARGIN), maxX),
    y: Math.min(Math.max(position.y, minY), maxY),
  }
}

function readStoredPosition(): WidgetPosition | null {
  if (typeof window === 'undefined') {
    return null
  }

  try {
    const raw = window.localStorage.getItem(POSITION_STORAGE_KEY)
    if (!raw) {
      return null
    }

    const parsed = JSON.parse(raw) as Partial<WidgetPosition>
    if (
      typeof parsed?.x !== 'number' ||
      typeof parsed?.y !== 'number' ||
      !Number.isFinite(parsed.x) ||
      !Number.isFinite(parsed.y)
    ) {
      return null
    }

    return { x: parsed.x, y: parsed.y }
  } catch {
    return null
  }
}

function savePosition(position: WidgetPosition) {
  try {
    window.localStorage.setItem(POSITION_STORAGE_KEY, JSON.stringify(position))
  } catch {
    return
  }
}

function clamp(value: number, min: number, max: number) {
  return Math.min(Math.max(value, min), max)
}

function announcementPlainText(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''

  const withBreaks = trimmed
    .replaceAll(/<\s*br\s*\/?>/gi, '\n')
    .replaceAll(/<\s*\/\s*p\s*>/gi, '\n')
    .replaceAll(/<\s*\/\s*div\s*>/gi, '\n')
    .replaceAll(/<\s*\/\s*h[1-6]\s*>/gi, '\n')

  let text = withBreaks
  if (typeof document === 'undefined') {
    text = withBreaks.replaceAll(/<[^>]+>/g, ' ')
  } else {
    const box = document.createElement('div')
    box.innerHTML = withBreaks
    text = box.textContent || ''
  }

  text = text.replaceAll(/!\[[^\]]*\]\([^)]*\)/g, '')
  text = text.replaceAll(/\[([^\]]+)\]\([^)]*\)/g, '$1')
  text = text.replaceAll(/https?:\/\/[^\s)]+/gi, '')
  text = text.replaceAll(/^#{1,6}\s+/gm, '')
  text = text.replaceAll(/^>\s+/gm, '')
  text = text.replaceAll(/^[-*+]\s+/gm, '')
  text = text.replaceAll(/^\d+\.\s+/gm, '')
  text = text.replaceAll(/`([^`]+)`/g, '$1')
  text = text.replaceAll(/\*\*([^*]+)\*\*/g, '$1')
  text = text.replaceAll(/__([^_]+)__/g, '$1')
  text = text.replaceAll(/\*([^*]+)\*/g, '$1')
  text = text.replaceAll(/_([^_]+)_/g, '$1')
  text = text.replaceAll(/~~([^~]+)~~/g, '$1')
  text = text.replaceAll(/[#*_~`>|[\]()]+/g, '')
  return text.replaceAll(/\s+/g, ' ').trim()
}

function ContactSupportImage(props: { src: string }) {
  const { t } = useTranslation()
  const [failed, setFailed] = useState(false)

  if (failed) {
    return (
      <p className='text-muted-foreground text-xs'>
        {t(
          'Contact image could not be loaded. Close and reopen to try the next image.'
        )}
      </p>
    )
  }

  return (
    <img
      src={props.src}
      alt={t('Contact information')}
      className='h-auto w-full rounded-md object-contain'
      onError={() => setFailed(true)}
    />
  )
}

export function ContactSupportWidget() {
  const { t } = useTranslation()
  const { resolvedTheme } = useTheme()
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const isDark = resolvedTheme === 'dark'
  const [isDragging, setIsDragging] = useState(false)
  const [typedText, setTypedText] = useState('')
  const { status } = useStatus()
  const imageConfig = status?.contact_support_image_url ?? ''
  const imageSources = useMemo(
    () => splitHttpUrlList(imageConfig).filter(isValidHttpUrl),
    [imageConfig]
  )
  const hasImages = imageSources.length > 0
  const nextImageRef = useRef({ config: '', index: 0 })
  const [selection, setSelection] = useState<{
    mode: 'manual' | 'auto'
    config: string
    index: number
  } | null>(null)
  const currentImage = selection?.config === imageConfig ? selection : null
  const imageSrc = currentImage ? imageSources[currentImage.index] : undefined
  const showImage = Boolean(imageSrc)
  const docsLine = t('For AI tool setup issues, check the docs first')
  const contactLine = t('Got a question? Click me to contact support')
  const announcements = status?.announcements_enabled
    ? status.announcements
    : undefined
  const speechLines = useMemo(() => {
    const lines = (Array.isArray(announcements) ? announcements : [])
      .slice(0, 3)
      .map((item) => announcementPlainText(String(item?.content || '')))
      .filter((line) => line.length > 0)
    return [...lines, docsLine, ...(hasImages ? [contactLine] : [])]
  }, [announcements, docsLine, contactLine, hasImages])
  const [position, setPosition] = useState<WidgetPosition>(() =>
    clampPosition(readStoredPosition() ?? getDefaultPosition())
  )
  const dragRef = useRef<DragState | null>(null)
  const suppressClickRef = useRef(false)
  const ballHostRef = useRef<HTMLSpanElement>(null)
  const ballRef = useRef<EmotionBallInstance | null>(null)

  useEffect(() => {
    const handleResize = () => {
      setPosition((current) => clampPosition(current))
    }

    window.addEventListener('resize', handleResize)
    return () => window.removeEventListener('resize', handleResize)
  }, [])

  useEffect(() => {
    if (pathname.startsWith('/setup')) return
    if (showImage || speechLines.length === 0) return

    const reduceMotion = window.matchMedia(
      '(prefers-reduced-motion: reduce)'
    ).matches
    let cancelled = false
    let lineIndex = 0
    let charIndex = 0
    let timer = 0

    const nextLine = () => {
      if (cancelled) return
      if (lineIndex === speechLines.length - 1 && hasImages) {
        setSelection({ mode: 'auto', config: imageConfig, index: 0 })
        return
      }
      lineIndex = (lineIndex + 1) % speechLines.length
      startLine()
    }

    const typeNext = () => {
      if (cancelled) return
      const line = speechLines[lineIndex] || ''
      const chars = [...line]
      charIndex += 1
      setTypedText(chars.slice(0, charIndex).join(''))
      if (charIndex < chars.length) {
        timer = window.setTimeout(typeNext, 90)
        return
      }
      timer = window.setTimeout(nextLine, DISPLAY_DURATION_MS)
    }

    const startLine = () => {
      if (cancelled) return
      const line = speechLines[lineIndex] || ''
      if (reduceMotion || line.length === 0) {
        setTypedText(line)
        timer = window.setTimeout(nextLine, DISPLAY_DURATION_MS)
        return
      }
      charIndex = 0
      setTypedText('')
      timer = window.setTimeout(typeNext, 240)
    }

    startLine()
    return () => {
      cancelled = true
      window.clearTimeout(timer)
    }
  }, [pathname, speechLines, showImage, hasImages, imageConfig])

  useEffect(() => {
    if (currentImage?.mode !== 'auto' || pathname.startsWith('/setup')) return
    const timer = window.setTimeout(() => {
      const next = currentImage.index + 1
      setSelection((current) => {
        if (current !== currentImage) return current
        return next < imageSources.length
          ? { ...currentImage, index: next }
          : null
      })
    }, DISPLAY_DURATION_MS)
    return () => window.clearTimeout(timer)
  }, [currentImage, imageSources.length, pathname])

  useEffect(() => {
    if (pathname.startsWith('/setup')) {
      ballRef.current?.destroy()
      ballRef.current = null
      return
    }

    let cancelled = false

    loadEmotionBall()
      .then((api) => {
        if (cancelled || !ballHostRef.current) return
        ballRef.current?.destroy()
        ballRef.current = api.create(ballHostRef.current, {
          emotion: '03',
          lite: true,
          eyeScale: 1.7,
          idle: true,
          label: 'Contact Support',
          color: isDark ? '#F5F5F5' : '#111111',
          eyeColor: isDark ? '#111111' : '#FFFFFF',
        })
        const svg = ballHostRef.current.querySelector('svg')
        if (svg) {
          svg.setAttribute('width', '100%')
          svg.setAttribute('height', '100%')
          svg.style.width = '100%'
          svg.style.height = '100%'
          svg.style.display = 'block'
        }
      })
      .catch(() => {
        return
      })

    return () => {
      cancelled = true
      ballRef.current?.destroy()
      ballRef.current = null
    }
  }, [pathname, isDark])

  useEffect(() => {
    let rect: DOMRect | null = null
    let measuredAt = 0

    const handlePointerMove = (event: globalThis.PointerEvent) => {
      const host = ballHostRef.current
      const ball = ballRef.current
      if (!host || !ball) return

      const now = performance.now()
      if (!rect || now - measuredAt > 200) {
        rect = host.getBoundingClientRect()
        measuredAt = now
      }
      if (!rect.width || !rect.height) return

      const nx =
        clamp(
          (event.clientX - (rect.left + rect.width / 2)) / rect.width,
          -0.6,
          0.6
        ) / 0.6
      const ny =
        clamp(
          (event.clientY - (rect.top + rect.height / 2)) / rect.height,
          -0.6,
          0.6
        ) / 0.6
      ball.setGaze(nx, ny)
    }

    const handlePointerLeave = () => {
      ballRef.current?.clearGaze()
    }

    window.addEventListener('pointermove', handlePointerMove, { passive: true })
    document.addEventListener('pointerleave', handlePointerLeave)
    return () => {
      window.removeEventListener('pointermove', handlePointerMove)
      document.removeEventListener('pointerleave', handlePointerLeave)
    }
  }, [])

  if (pathname.startsWith('/setup')) return null

  const handlePointerDown = (event: PointerEvent<HTMLButtonElement>) => {
    if (event.button !== 0) return

    dragRef.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      originX: position.x,
      originY: position.y,
      moved: false,
    }
    suppressClickRef.current = false
    setIsDragging(true)
    event.currentTarget.setPointerCapture(event.pointerId)
  }

  const handlePointerMove = (event: PointerEvent<HTMLButtonElement>) => {
    const drag = dragRef.current
    if (!drag || drag.pointerId !== event.pointerId) return

    const dx = event.clientX - drag.startX
    const dy = event.clientY - drag.startY

    if (!drag.moved) {
      if (Math.hypot(dx, dy) < DRAG_THRESHOLD) return
      drag.moved = true
    }

    setPosition(
      clampPosition({
        x: drag.originX + dx,
        y: drag.originY + dy,
      })
    )
  }

  const endDrag = (event: PointerEvent<HTMLButtonElement>) => {
    const drag = dragRef.current
    if (!drag || drag.pointerId !== event.pointerId) return

    if (drag.moved) {
      suppressClickRef.current = true
      setSelection(null)
      setPosition((current) => {
        const next = clampPosition(current)
        savePosition(next)
        return next
      })
    }

    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }

    dragRef.current = null
    setIsDragging(false)
  }

  const handleClick = (event: MouseEvent<HTMLButtonElement>) => {
    event.preventDefault()
    event.stopPropagation()
    if (suppressClickRef.current || dragRef.current?.moved) {
      return
    }
    if (!hasImages) {
      ballRef.current?.spin(1)
      return
    }
    if (showImage) {
      setSelection(null)
    } else {
      if (nextImageRef.current.config !== imageConfig) {
        nextImageRef.current = { config: imageConfig, index: 0 }
      }
      const index = nextImageRef.current.index
      setSelection({ mode: 'manual', config: imageConfig, index })
      nextImageRef.current.index = (index + 1) % imageSources.length
      ballRef.current?.spin(1)
    }
  }

  return (
    <div
      className='fixed z-40'
      style={{
        left: position.x,
        top: position.y,
        width: BUTTON_SIZE,
        height: BUTTON_SIZE,
      }}
    >
      {!showImage && (
        <div
          className='pointer-events-none absolute bottom-full left-1/2 mb-2 w-max max-w-52 -translate-x-1/2'
          aria-hidden='true'
        >
          <div className='bg-popover text-popover-foreground ring-foreground/10 relative rounded-2xl px-3 py-2 text-xs leading-5 font-medium shadow-md ring-1'>
            <span>{typedText}</span>
            <span className='bg-foreground/80 ml-0.5 inline-block h-3 w-px animate-pulse align-[-1px]' />
            <span className='bg-popover ring-foreground/10 absolute top-full left-1/2 size-2 -translate-x-1/2 -translate-y-1 rotate-45 ring-1' />
          </div>
        </div>
      )}
      <button
        type='button'
        className={`pointer-events-auto touch-none overflow-visible rounded-full border-0 bg-transparent p-0 shadow-none transition-transform select-none hover:scale-105 motion-reduce:transition-none motion-reduce:hover:scale-100 ${isDragging ? 'cursor-grabbing' : 'cursor-grab'}`}
        style={{ width: BUTTON_SIZE, height: BUTTON_SIZE }}
        aria-label={t(hasImages ? 'Contact Support' : 'System Announcements')}
        aria-expanded={showImage}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={endDrag}
        onPointerCancel={endDrag}
        onClick={handleClick}
      >
        <span
          ref={ballHostRef}
          className='pointer-events-none block h-full w-full'
          aria-hidden='true'
        />
      </button>
      {imageSrc && (
        <div className='bg-popover text-popover-foreground ring-foreground/10 pointer-events-auto absolute right-0 bottom-full mb-3 w-72 rounded-xl p-3 shadow-md ring-1'>
          <div className='mb-2'>
            <div className='text-sm font-medium'>{t('Contact Support')}</div>
            <p className='text-muted-foreground text-xs'>
              {t('Scan with WeChat to contact us')}
            </p>
          </div>
          <ContactSupportImage key={imageSrc} src={imageSrc} />
        </div>
      )}
    </div>
  )
}
