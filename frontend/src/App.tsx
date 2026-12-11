import { useEffect, useMemo, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { TrackerService } from '../bindings/changeme'
import { ActivitiesStatus, ActivitiesUpdate, UsageUpdate } from '../bindings/events'
import type { ActivityStatus } from '../bindings/changeme/models'
import { Calendar } from '@/components/ui/calendar'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { ChevronDown, ChevronUp } from "lucide-react";

type AppUsage = Record<string, number>
type ActivityUsage = Record<string, Record<string, number>>
type Period = 'day' | 'week' | 'month' | 'year'

function localDateKey(date: Date) {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

function formatDuration(totalSeconds: number) {
  const seconds = Math.max(0, Math.floor(totalSeconds))
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  const remainingSeconds = seconds % 60

  if (hours > 0) return `${hours}h ${minutes}m`
  if (minutes > 0) return `${minutes}m ${remainingSeconds}s`
  return `${remainingSeconds}s`
}

function rangeFor(period: Period, anchorKey: string) {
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

function ActivityBreakdown({ appSeconds, activities, status }: {
  appSeconds: number
  activities: Record<string, number>
  status: ActivityStatus | null
}) {
  const rows = Object.entries(activities).sort(([, a], [, b]) => b - a)
  const labelledSeconds = rows.reduce((total, [, seconds]) => total + seconds, 0)
  const waitingSeconds = appSeconds - labelledSeconds
  return (
    <div className="window-breakdown">
      <span className="window-breakdown-heading">Activities</span>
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

function App() {
  const [usage, setUsage] = useState<AppUsage>({})
  const [activityUsage, setActivityUsage] = useState<ActivityUsage>({})
  const [activityStatus, setActivityStatus] = useState<ActivityStatus | null>(null)
  const [reloadKey, setReloadKey] = useState(0)
  const [selectedApp, setSelectedApp] = useState('')
  const [period, setPeriod] = useState<Period>('day')
  const [anchorDate, setAnchorDate] = useState(localDateKey(new Date()))
  const [range, setRange] = useState(() => rangeFor('day', localDateKey(new Date())))
  const rangeRef = useRef(range)
  const [calendarOpen, setCalendarOpen] = useState(false)
  const [loadError, setLoadError] = useState('')
  const [launchAtLogin, setLaunchAtLogin] = useState<boolean | null>(null)
  const [canConfigureLaunchAtLogin, setCanConfigureLaunchAtLogin] = useState(false)
  const [savingLaunchPreference, setSavingLaunchPreference] = useState(false)
  const [settingsError, setSettingsError] = useState('')
  const [activityDetails, setActivityDetails] = useState<boolean | null>(null)
  const [savingActivityPreference, setSavingActivityPreference] = useState(false)
  const [activityError, setActivityError] = useState('')

  useEffect(() => {
    const refreshActivityStatus = () => {
      TrackerService.GetActivityStatus().then(setActivityStatus).catch(() => setActivityStatus(null))
    }
    refreshActivityStatus()
    TrackerService.GetActivityDetails()
      .then(setActivityDetails)
      .catch(() => setActivityError('Could not load the activity details preference.'))
    const unsubscribeStatus = Events.On(ActivitiesStatus, (event) => setActivityStatus(event.data))
    // Labels arrive in batches: reload the totals so newly labelled time shows up.
    const unsubscribeActivities = Events.On(ActivitiesUpdate, () => {
      refreshActivityStatus()
      setReloadKey((key) => key + 1)
    })
    const unsubscribe = Events.On(UsageUpdate, (event) => {
      const { date, appName, seconds, activity } = event.data
      if (!appName || !Number.isFinite(seconds)) return

      const activeRange = rangeRef.current
      if (date < activeRange.start || date > activeRange.end) return
      setUsage((current) => {
        return { ...current, [appName]: (current[appName] ?? 0) + 1 }
      })
      if (activity) setActivityUsage((current) => ({
        ...current,
        [appName]: { ...current[appName], [activity]: (current[appName]?.[activity] ?? 0) + 1 },
      }))
      setLoadError('')
    })

    TrackerService.GetLaunchAtLogin()
      .then(setLaunchAtLogin)
      .catch(() => setSettingsError('Could not load startup preference.'))
    TrackerService.CanConfigureLaunchAtLogin()
      .then(setCanConfigureLaunchAtLogin)
      .catch(() => setSettingsError('Could not load startup settings.'))

    return () => {
      unsubscribe()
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
        setLoadError('')
      })
      .catch(() => { setUsage({}); setActivityUsage({}); setLoadError('Could not load usage for this date range.') })
  }, [period, anchorDate, reloadKey])

  const changeLaunchAtLogin = (enabled: boolean) => {
    setSavingLaunchPreference(true)
    TrackerService.SetLaunchAtLogin(enabled)
      .then(() => {
        setLaunchAtLogin(enabled)
        setSettingsError('')
      })
      .catch(() => setSettingsError('Could not update the startup preference.'))
      .finally(() => setSavingLaunchPreference(false))
  }

  const changeActivityDetails = (enabled: boolean) => {
    setSavingActivityPreference(true)
    TrackerService.SetActivityDetails(enabled)
      .then(() => {
        setActivityDetails(enabled)
        setActivityError('')
      })
      .catch(() => setActivityError('Could not update the activity details preference.'))
      .finally(() => setSavingActivityPreference(false))
  }

  const apps = useMemo(
    () => Object.entries(usage).sort(([, a], [, b]) => b - a),
    [usage],
  )
  const totalSeconds = apps.reduce((total, [, seconds]) => total + seconds, 0)
  const topApp = apps[0]
  const selectedDate = new Date(`${anchorDate}T12:00:00`)

  return (
    <main className="dashboard">
      <header className="topbar">
        <a className="brand" href="#top" aria-label="Automatic Usage Tracker home">
          <span>Usage<span className="brand-light">Tracker</span></span>
        </a>
      </header>

      <section className="overview" id="top">
        <div className="eyebrow">YOUR ACTIVITY</div>
        <h1>Time, accounted for.</h1>
        <p className="intro">See where your attention goes while you use your computer.</p>

        <div className="summary-grid">
          <article className="summary-card total-card">
            <span className="summary-label">Tracked {period} · {range.start}{range.start !== range.end ? ` – ${range.end}` : ''}</span>
            <strong>{formatDuration(totalSeconds)}</strong>
            <span className="summary-note">Across {apps.length} {apps.length === 1 ? 'app' : 'apps'}</span>
          </article>
          <article className="summary-card focus-card">
            <span className="summary-label">Top app</span>
            <strong className="top-app-name" title={topApp?.[0]}>{topApp?.[0] ?? '—'}</strong>
            <span className="summary-note">{topApp ? `${formatDuration(topApp[1])} tracked` : 'No activity recorded yet'}</span>
          </article>
        </div>
      </section>

      <section className="apps-section" aria-labelledby="apps-heading">
        <div className="section-heading">
          <div>
            <div className="eyebrow">BREAKDOWN</div>
            <h2 id="apps-heading">Apps</h2>
          </div>
          <div className="history-filters">
            <select aria-label="Statistics period" value={period} onChange={(event) => setPeriod(event.target.value as Period)}>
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
                  onSelect={(date) => { setAnchorDate(localDateKey(date)); setCalendarOpen(false) }}
                />
              </PopoverContent>
            </Popover>
            <span className="app-count">{apps.length} {apps.length === 1 ? 'app' : 'apps'}</span>
          </div>
        </div>

        <div className="app-list" aria-live="polite">
          {apps.length > 0 ? apps.map(([appName, seconds], index) => {
            const share = totalSeconds > 0 ? (seconds / totalSeconds) * 100 : 0

            return (
              <article className={`app-row ${selectedApp === appName ? 'is-expanded' : ''}`} key={appName} role="button" tabIndex={0} aria-expanded={selectedApp === appName} onClick={() => setSelectedApp(selectedApp === appName ? '' : appName)} onKeyDown={(event) => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); setSelectedApp(selectedApp === appName ? '' : appName) } }}>
                <span className={`app-monogram monogram-${index % 5}`} aria-hidden="true">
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
                {selectedApp === appName ? (
                  <>
                  <ChevronUp/>
                  <ActivityBreakdown
                    appSeconds={seconds}
                    activities={activityUsage[appName] ?? {}}
                    status={activityStatus}
                  />
                  </>
                ) : (<ChevronDown/>)}
              </article>
            )
          }) : (
            <div className="empty-state">
              <span className="empty-icon" aria-hidden="true">⌁</span>
              <strong>No app activity yet</strong>
              <p>Keep using your computer and tracked apps will show up here.</p>
            </div>
          )}
        </div>
        {loadError && <p className="load-error" role="status">{loadError}</p>}
      </section>

      <section className="preferences" aria-labelledby="preferences-heading">
        <div>
          <div className="eyebrow">PREFERENCES</div>
          <h2 id="preferences-heading">Startup</h2>
          <p>Launch at sign in.</p>
        </div>
        <input
          className="startup-toggle"
          type="checkbox"
          aria-label="Open Automatic Usage Tracker at login"
          checked={launchAtLogin ?? false}
          disabled={!canConfigureLaunchAtLogin || launchAtLogin === null || savingLaunchPreference}
          onChange={(event) => changeLaunchAtLogin(event.currentTarget.checked)}
        />
        {settingsError && <span className="settings-error" role="status">{settingsError}</span>}
        {!canConfigureLaunchAtLogin && launchAtLogin !== null && (
          <span className="settings-note">Available in the installed app</span>
        )}
      </section>

      <section className="preferences" aria-labelledby="activity-heading">
        <div>
          <h2 id="activity-heading">Activity details</h2>
          <p>An AI model running on this computer labels what you do in each app. Window titles never leave this device and are not saved. Needs a one-time 2.5 GB download.</p>
          {activityDetails && activityStatus?.state === 'downloading' && (
            <div className="download-progress" role="progressbar" aria-label="Activity model download" aria-valuenow={Math.floor(activityStatus.progress * 100)} aria-valuemin={0} aria-valuemax={100}>
              <span style={{ width: `${activityStatus.progress * 100}%` }} />
            </div>
          )}
          {activityDetails && activityStatus?.state === 'error' && <p className="activity-status-error">{activityStatus.message}</p>}
        </div>
        <input
          className="startup-toggle"
          type="checkbox"
          aria-label="Label what you do in each app with a local AI model"
          checked={activityDetails ?? false}
          disabled={activityDetails === null || savingActivityPreference}
          onChange={(event) => changeActivityDetails(event.currentTarget.checked)}
        />
        {activityError && <span className="settings-error" role="status">{activityError}</span>}
      </section>

      <footer className="dashboard-footer">
        <span>Close this window to keep tracking in the tray</span>
        <span>Daily totals are saved locally on this device</span>
      </footer>
    </main>
  )
}

export default App
