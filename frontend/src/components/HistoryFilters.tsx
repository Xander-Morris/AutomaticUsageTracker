import { useState } from 'react'
import { Calendar } from '@/components/ui/calendar'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { localDateKey, type Period } from '@/lib/time'

type HistoryFiltersProps = {
  period: Period
  onPeriodChange: (period: Period) => void
  anchorDate: string
  onAnchorDateChange: (dateKey: string) => void
  appCount: number
}

export default function HistoryFilters({ period, onPeriodChange, anchorDate, onAnchorDateChange, appCount }: HistoryFiltersProps) {
  const [calendarOpen, setCalendarOpen] = useState(false)
  const selectedDate = new Date(`${anchorDate}T12:00:00`)

  return (
    <div className="history-filters">
      <select aria-label="Statistics period" value={period} onChange={(event) => onPeriodChange(event.target.value as Period)}>
        <option value="day">Day</option><option value="week">Week</option><option value="month">Month</option><option value="year">Year</option>
      </select>
      <Popover open={calendarOpen} onOpenChange={setCalendarOpen}>
        <PopoverTrigger className="date-trigger" aria-label="Choose a date in the period">
          {selectedDate.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })}
        </PopoverTrigger>
        <PopoverContent className="w-auto p-0" align="end">
          <Calendar
            mode="single"
            required
            captionLayout="dropdown"
            weekStartsOn={1}
            selected={selectedDate}
            defaultMonth={selectedDate}
            onSelect={(date) => { onAnchorDateChange(localDateKey(date)); setCalendarOpen(false) }}
          />
        </PopoverContent>
      </Popover>
      <span className="app-count">{appCount} {appCount === 1 ? 'app' : 'apps'}</span>
    </div>
  )
}
