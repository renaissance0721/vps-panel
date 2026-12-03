import { onUnmounted, ref } from 'vue'

export type ColumnSpec = {
  defaultWidth: number
  minWidth: number
  maxWidth: number
}

function clampWidth(value: number, spec: ColumnSpec): number {
  return Math.round(Math.min(spec.maxWidth, Math.max(spec.minWidth, value)))
}

function loadColumnWidths<K extends string>(storageKey: string, specs: Record<K, ColumnSpec>): Record<K, number> {
  const result = {} as Record<K, number>
  for (const key of Object.keys(specs) as K[]) {
    result[key] = specs[key].defaultWidth
  }
  if (typeof window === 'undefined' || !window.localStorage) return result
  try {
    const raw = window.localStorage.getItem(storageKey)
    if (!raw) return result
    const parsed = JSON.parse(raw) as Record<string, unknown>
    for (const key of Object.keys(specs) as K[]) {
      const value = parsed?.[key]
      if (typeof value === 'number' && Number.isFinite(value)) {
        result[key] = clampWidth(value, specs[key])
      }
    }
  } catch {
    // Ignore malformed stored column widths.
  }
  return result
}

function saveColumnWidths(storageKey: string, widths: Record<string, number>) {
  if (typeof window === 'undefined' || !window.localStorage) return
  try {
    window.localStorage.setItem(storageKey, JSON.stringify(widths))
  } catch {
    // Ignore storage quota or private-mode errors.
  }
}

export function useResizableColumns<K extends string>(
  storageKey: string,
  specs: Record<K, ColumnSpec>,
) {
  const widths = ref<Record<K, number>>(loadColumnWidths(storageKey, specs))
  const resizingKey = ref<K | null>(null)
  let cleanup: (() => void) | null = null

  function stopResize() {
    if (cleanup) {
      cleanup()
      cleanup = null
    }
    resizingKey.value = null
  }

  function startResize(event: PointerEvent, key: K) {
    if (event.button !== 0 || typeof window === 'undefined') return
    event.preventDefault()
    event.stopPropagation()
    stopResize()

    const startX = event.clientX
    const spec = specs[key]
    const startWidth = widths.value[key]
    resizingKey.value = key

    const previousCursor = document.body.style.cursor
    const previousUserSelect = document.body.style.userSelect
    document.body.style.cursor = 'col-resize'
    document.body.style.userSelect = 'none'

    const onMove = (moveEvent: PointerEvent) => {
      widths.value = {
        ...widths.value,
        [key]: clampWidth(startWidth + (moveEvent.clientX - startX), spec),
      }
    }

    const onEnd = () => {
      saveColumnWidths(storageKey, widths.value)
      stopResize()
    }

    window.addEventListener('pointermove', onMove)
    window.addEventListener('pointerup', onEnd)
    window.addEventListener('pointercancel', onEnd)

    cleanup = () => {
      window.removeEventListener('pointermove', onMove)
      window.removeEventListener('pointerup', onEnd)
      window.removeEventListener('pointercancel', onEnd)
      document.body.style.cursor = previousCursor
      document.body.style.userSelect = previousUserSelect
    }
  }

  function resetWidth(key: K) {
    widths.value = {
      ...widths.value,
      [key]: specs[key].defaultWidth,
    }
    saveColumnWidths(storageKey, widths.value)
  }

  onUnmounted(stopResize)

  return {
    widths,
    resizingKey,
    startResize,
    resetWidth,
    stopResize,
  }
}
