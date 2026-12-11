import type { ActivityStatus } from '../../bindings/changeme/models'
import { formatDuration } from '@/lib/time'

type ActivityBreakdownProps = {
  appSeconds: number
  activities: Record<string, number>
  status: ActivityStatus | null
  isBrowser: boolean
}

export default function ActivityBreakdown({ appSeconds, activities, status, isBrowser }: ActivityBreakdownProps) {
  const rows = Object.entries(activities).sort(([, a], [, b]) => b - a)
  const labelledSeconds = rows.reduce((total, [, seconds]) => total + seconds, 0)
  const waitingSeconds = appSeconds - labelledSeconds
  return (
    <div className="window-breakdown">
      <span className="window-breakdown-heading">{isBrowser ? 'Sites' : 'Activities'}</span>
      {rows.slice(0, 12).map(([activity, seconds]) => (
        <div className="window-usage" key={activity}><span title={activity}>{activity}</span><strong>{formatDuration(seconds)}</strong></div>
      ))}
      {status && status.state !== 'off' && waitingSeconds >= 60 && (
        <div className="window-usage is-pending"><span>Not labelled yet</span><strong>{formatDuration(waitingSeconds)}</strong></div>
      )}
      {status?.state === 'off' && <small>Activity details are turned off in Preferences.</small>}
      {status?.state === 'downloading' && <small>Downloading the activity model… {Math.floor(status.progress * 100)}%</small>}
      {status?.state === 'error' && <small>{status.message}</small>}
      {(status?.state === 'ready' || status?.state === 'checking') && rows.length === 0 && waitingSeconds < 60 && <small>No activity details for this app yet.</small>}
    </div>
  )
}
