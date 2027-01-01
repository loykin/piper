import { useMemo, useState } from 'react'
import { useIsDarkTheme } from '@/shared/hooks/useIsDarkTheme'

/** A canvas cannot read a CSS variable, so the theme's color is resolved, again when the theme changes. */
export function useChartColors() {
  const dark = useIsDarkTheme()
  return useMemo(() => {
    void dark
    const style = getComputedStyle(document.documentElement)
    const lines = [1, 2, 3, 4, 5].map(n => style.getPropertyValue(`--chart-${n}`).trim())
    /** Five colors, then the same ones lighter. */
    const of = (i: number) => i < lines.length ? lines[i] : `color-mix(in oklab, ${lines[i % lines.length]} 50%, white)`
    return {
      run: lines[0], baseline: lines[1],
      of,
      /** The line of a run, the same in every chart: the lighter ones are dashed too. */
      line: (i: number) => ({ color: of(i), ...(i >= lines.length ? { dash: [6, 4] } : {}) }),
    }
  }, [dark])
}

/** The color of what has a name in a chart: the one chosen for it, or else that of its place. */
export function useSeriesColor(chosen: Record<string, string> | undefined) {
  const colors = useChartColors()
  // An object has another identity each time the panel is read.
  const text = JSON.stringify(chosen ?? {})
  return useMemo(() => {
    const own = new Map(Object.entries(JSON.parse(text) as Record<string, string>))
    return (id: string, i: number) => own.get(id) ?? colors.of(i)
  }, [colors, text])
}

/** Any CSS color as #rrggbb, which is all that a color field takes. */
export function hexColor(color: string): string {
  const context = Object.assign(document.createElement('canvas'), { width: 1, height: 1 }).getContext('2d')!
  context.fillStyle = color
  context.fillRect(0, 0, 1, 1)
  return `#${[...context.getImageData(0, 0, 1, 1).data.slice(0, 3)].map(part => part.toString(16).padStart(2, '0')).join('')}`
}

export interface Hover<T> { item: T; x: number; y: number }

/** ChartTooltip is placed from the corner of the box around the chart. */
export function useHover<T>() {
  const [hover, setHover] = useState<Hover<T> | null>(null)
  const [box, setBox] = useState<HTMLDivElement | null>(null)
  function show(item: T | undefined, event: { clientX: number; clientY: number } | null) {
    if (item === undefined || !event || !box) return setHover(null)
    const { left, top } = box.getBoundingClientRect()
    setHover({ item, x: event.clientX - left, y: event.clientY - top })
  }
  return { hover, show, setBox }
}
