import { ChevronDown, ChevronUp } from 'lucide-react'
import type { ActivityStatus } from '../../bindings/changeme/models'
import { formatDuration } from '@/lib/time'
import ActivityBreakdown from './ActivityBreakdown'

type AppRowProps = {
  appName: string
  seconds: number
  share: number
  colorIndex: number
  expanded: boolean
  onToggle: () => void
  activities: Record<string, number>
  activityStatus: ActivityStatus | null
  isBrowser: boolean
}

export default function AppRow({ appName, seconds, share, colorIndex, expanded, onToggle, activities, activityStatus, isBrowser }: AppRowProps) {
  return (
    <article
      className={`app-row ${expanded ? 'is-expanded' : ''}`}
      role="button"
      tabIndex={0}
      aria-expanded={expanded}
      onClick={onToggle}
      onKeyDown={(event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault()
          onToggle()
        }
      }}
    >
      <span className={`app-monogram monogram-${colorIndex % 5}`} aria-hidden="true">
        {appName.slice(0, 1).toUpperCase()}
      </span>
      <div className="app-details">
        <div className="app-line">
          <span className="app-name" title={appName}>{appName}</span>
          <span className="app-duration">{formatDuration(seconds)}</span>
        </div>
        <div className="app-progress" aria-label={`${Math.round(share)} percent of tracked time`}>
          <span style={{ width: `${share}%` }} />
        </div>
      </div>
      <span className="app-share">{Math.round(share)}%</span>
      {expanded ? <ChevronUp /> : <ChevronDown />}
      {expanded && <ActivityBreakdown appSeconds={seconds} activities={activities} status={activityStatus} isBrowser={isBrowser} />}
    </article>
  )
}
