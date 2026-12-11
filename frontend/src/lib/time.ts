export type Period = 'day' | 'week' | 'month' | 'year'

export type DateRange = { start: string; end: string }

export function localDateKey(date: Date) {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

export function formatDuration(totalSeconds: number) {
  const seconds = Math.max(0, Math.floor(totalSeconds))
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  const remainingSeconds = seconds % 60

  if (hours > 0) return `${hours}h ${minutes}m`
  if (minutes > 0) return `${minutes}m ${remainingSeconds}s`
  return `${remainingSeconds}s`
}

export function rangeFor(period: Period, anchorKey: string): DateRange {
  const anchor = new Date(`${anchorKey}T12:00:00`)
  const start = new Date(anchor)
  const end = new Date(anchor)
  if (period === 'week') {
    const daysFromMonday = (anchor.getDay() + 6) % 7
    start.setDate(anchor.getDate() - daysFromMonday)
    end.setDate(start.getDate() + 6)
  } else if (period === 'month') {
    start.setDate(1)
    end.setMonth(end.getMonth() + 1, 0)
  } else if (period === 'year') {
    start.setMonth(0, 1)
    end.setMonth(11, 31)
  }
  return { start: localDateKey(start), end: localDateKey(end) }
}
