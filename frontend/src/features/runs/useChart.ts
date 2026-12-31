import { useMemo, useState } from 'react'
import { useIsDarkTheme } from '@/shared/hooks/useIsDarkTheme'

/** A canvas cannot read a CSS variable, so the theme's color is resolved, again when the theme changes. */
export function useChartColors() {
  const dark = useIsDarkTheme()
  return useMemo(() => {
    void dark
    const style = getComputedStyle(document.documentElement)
    const lines = [1, 2, 3, 4, 5].map(n => style.getPropertyValue(`--chart-${n}`).trim())
    return {
      run: lines[0], baseline: lines[1], lines,
      /** Five colors, then the same ones lighter. */
      of: (i: number) => i < lines.length ? lines[i] : `color-mix(in oklab, ${lines[i % lines.length]} 50%, white)`,
    }
  }, [dark])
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
