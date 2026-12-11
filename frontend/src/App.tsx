import { useEffect, useMemo, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { TrackerService } from '../bindings/changeme'
import { ActivitiesStatus, ActivitiesUpdate, UsageUpdate } from '../bindings/events'
import type { ActivityStatus } from '../bindings/changeme/models'
import { localDateKey, rangeFor, type Period } from '@/lib/time'
import Overview from '@/components/Overview'
import HistoryFilters from '@/components/HistoryFilters'
import AppList from '@/components/AppList'
import StartupPreference from '@/components/StartupPreference'
import ActivityPreference from '@/components/ActivityPreference'

type AppUsage = Record<string, number>
type ActivityUsage = Record<string, Record<string, number>>

function App() {
  const [usage, setUsage] = useState<AppUsage>({})
  const [activityUsage, setActivityUsage] = useState<ActivityUsage>({})
  const [activityStatus, setActivityStatus] = useState<ActivityStatus | null>(null)
  const [webBrowsers, setWebBrowsers] = useState<string[]>([])
  const [reloadKey, setReloadKey] = useState(0)
  const [selectedApp, setSelectedApp] = useState('')
  const [period, setPeriod] = useState<Period>('day')
  const [anchorDate, setAnchorDate] = useState(localDateKey(new Date()))
  const [range, setRange] = useState(() => rangeFor('day', localDateKey(new Date())))
  const rangeRef = useRef(range)
  const [loadError, setLoadError] = useState('')

  useEffect(() => {
    const refreshActivityStatus = () => {
      TrackerService.GetActivityStatus().then(setActivityStatus).catch(() => setActivityStatus(null))
    }
    refreshActivityStatus()
    const unsubscribeStatus = Events.On(ActivitiesStatus, (event) => setActivityStatus(event.data))
    // Labels arrive in batches: reload the totals so newly labelled time shows up.
    const unsubscribeActivities = Events.On(ActivitiesUpdate, () => {
      refreshActivityStatus()
      setReloadKey((key) => key + 1)
    })
    const unsubscribeUsage = Events.On(UsageUpdate, (event) => {
      const { date, appName, seconds, activity } = event.data
      if (!appName || !Number.isFinite(seconds)) return

      const activeRange = rangeRef.current
      if (date < activeRange.start || date > activeRange.end) return
      setUsage((current) => ({ ...current, [appName]: (current[appName] ?? 0) + 1 }))
      if (activity) setActivityUsage((current) => ({
        ...current,
        [appName]: { ...current[appName], [activity]: (current[appName]?.[activity] ?? 0) + 1 },
      }))
      setLoadError('')
    })

    return () => {
      unsubscribeUsage()
      unsubscribeActivities()
      unsubscribeStatus()
    }
  }, [])

  useEffect(() => {
    setSelectedApp('')
  }, [period, anchorDate])

  useEffect(() => {
    const nextRange = rangeFor(period, anchorDate)
    rangeRef.current = nextRange
    setRange(nextRange)
    const isToday = period === 'day' && anchorDate === localDateKey(new Date())
    const query = isToday
      ? TrackerService.GetStats()
      : TrackerService.GetUsageRange(nextRange.start, nextRange.end)
    query
      .then((report) => {
        setUsage(Object.fromEntries(Object.entries(report?.apps ?? {}).map(([appName, seconds]) => [appName, seconds ?? 0])))
        setActivityUsage(Object.fromEntries(Object.entries(report?.activities ?? {}).map(([appName, activities]) => [
          appName,
          Object.fromEntries(Object.entries(activities ?? {}).map(([activity, seconds]) => [activity, seconds ?? 0])),
        ])))
        setWebBrowsers(report?.webBrowsers ?? [])
        setLoadError('')
      })
      .catch(() => { setUsage({}); setActivityUsage({}); setLoadError('Could not load usage for this date range.') })
  }, [period, anchorDate, reloadKey])

  const apps = useMemo(
    () => Object.entries(usage).sort(([, a], [, b]) => b - a),
    [usage],
  )
  const totalSeconds = apps.reduce((total, [, seconds]) => total + seconds, 0)

  return (
    <main className="dashboard">
      <header className="topbar">
        <a className="brand" href="#top" aria-label="Automatic Usage Tracker home">
          <span>Usage<span className="brand-light">Tracker</span></span>
        </a>
      </header>

      <Overview period={period} range={range} apps={apps} totalSeconds={totalSeconds} />

      <section className="apps-section" aria-labelledby="apps-heading">
        <div className="section-heading">
          <div>
            <div className="eyebrow">BREAKDOWN</div>
            <h2 id="apps-heading">Apps</h2>
          </div>
          <HistoryFilters
            period={period}
            onPeriodChange={setPeriod}
            anchorDate={anchorDate}
            onAnchorDateChange={setAnchorDate}
            appCount={apps.length}
          />
        </div>
        <AppList
          apps={apps}
          totalSeconds={totalSeconds}
          activityUsage={activityUsage}
          activityStatus={activityStatus}
          webBrowsers={webBrowsers}
          selectedApp={selectedApp}
          onSelectApp={setSelectedApp}
        />
        {loadError && <p className="load-error" role="status">{loadError}</p>}
      </section>

      <StartupPreference />
      <ActivityPreference status={activityStatus} />

      <footer className="dashboard-footer">
        <span>Close this window to keep tracking in the tray</span>
        <span>Daily totals are saved locally on this device</span>
      </footer>
    </main>
  )
}

export default App
