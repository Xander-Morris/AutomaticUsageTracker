import type { ActivityStatus } from '../../bindings/changeme/models'
import AppRow from './AppRow'

type AppListProps = {
  apps: [string, number][]
  totalSeconds: number
  activityUsage: Record<string, Record<string, number>>
  activityStatus: ActivityStatus | null
  webBrowsers: string[]
  selectedApp: string
  onSelectApp: (appName: string) => void
}

export default function AppList({ apps, totalSeconds, activityUsage, activityStatus, webBrowsers, selectedApp, onSelectApp }: AppListProps) {
  return (
    <div className="app-list" aria-live="polite">
      {apps.length > 0 ? apps.map(([appName, seconds], index) => (
        <AppRow
          key={appName}
          appName={appName}
          seconds={seconds}
          share={totalSeconds > 0 ? (seconds / totalSeconds) * 100 : 0}
          colorIndex={index}
          expanded={selectedApp === appName}
          onToggle={() => onSelectApp(selectedApp === appName ? '' : appName)}
          activities={activityUsage[appName] ?? {}}
          activityStatus={activityStatus}
          isBrowser={webBrowsers.includes(appName)}
        />
      )) : (
        <div className="empty-state">
          <span className="empty-icon" aria-hidden="true">⌁</span>
          <strong>No app activity yet</strong>
          <p>Keep using your computer and tracked apps will show up here.</p>
        </div>
      )}
    </div>
  )
}
