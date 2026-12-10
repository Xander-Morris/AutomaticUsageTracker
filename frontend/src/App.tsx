import { useEffect, useMemo, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { TrackerService } from '../bindings/changeme'
import { UsageUpdate } from '../bindings/events'

type AppUsage = Record<string, number>
type WindowUsage = Record<string, Record<string, number>>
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

function App() {
  const [usage, setUsage] = useState<AppUsage>({})
  const [windowUsage, setWindowUsage] = useState<WindowUsage>({})
  const [selectedApp, setSelectedApp] = useState('')
  const [period, setPeriod] = useState<Period>('day')
  const [anchorDate, setAnchorDate] = useState(localDateKey(new Date()))
  const [range, setRange] = useState(() => rangeFor('day', localDateKey(new Date())))
  const rangeRef = useRef(range)
  const [lastUpdate, setLastUpdate] = useState<number | null>(null)
  const [now, setNow] = useState(Date.now())
  const [loadError, setLoadError] = useState('')
  const [launchAtLogin, setLaunchAtLogin] = useState<boolean | null>(null)
  const [canConfigureLaunchAtLogin, setCanConfigureLaunchAtLogin] = useState(false)
  const [savingLaunchPreference, setSavingLaunchPreference] = useState(false)
  const [settingsError, setSettingsError] = useState('')

  useEffect(() => {
    const clock = window.setInterval(() => {
      setNow(Date.now())
    }, 1000)
    const unsubscribe = Events.On(UsageUpdate, (event) => {
      const { date, appName, seconds, windowTitle } = event.data
      if (!appName || !Number.isFinite(seconds)) return

      const activeRange = rangeRef.current
      if (date < activeRange.start || date > activeRange.end) return
      setUsage((current) => {
        return { ...current, [appName]: (current[appName] ?? 0) + 1 }
      })
      if (windowTitle) setWindowUsage((current) => ({
        ...current,
        [appName]: { ...current[appName], [windowTitle]: (current[appName]?.[windowTitle] ?? 0) + 1 },
      }))
      setLastUpdate(Date.now())
      setLoadError('')
    })

    TrackerService.GetLaunchAtLogin()
      .then(setLaunchAtLogin)
      .catch(() => setSettingsError('Could not load startup preference.'))
    TrackerService.CanConfigureLaunchAtLogin()
      .then(setCanConfigureLaunchAtLogin)
      .catch(() => setSettingsError('Could not load startup settings.'))

    return () => {
      window.clearInterval(clock)
      unsubscribe()
    }
  }, [])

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
        setWindowUsage(Object.fromEntries(Object.entries(report?.windows ?? {}).map(([appName, titles]) => [
          appName,
          Object.fromEntries(Object.entries(titles ?? {}).map(([title, seconds]) => [title, seconds ?? 0])),
        ])))
        setSelectedApp('')
        setLoadError('')
      })
      .catch(() => { setUsage({}); setWindowUsage({}); setLoadError('Could not load usage for this date range.') })
  }, [period, anchorDate])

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

  const apps = useMemo(
    () => Object.entries(usage).sort(([, a], [, b]) => b - a),
    [usage],
  )
  const totalSeconds = apps.reduce((total, [, seconds]) => total + seconds, 0)
  const topApp = apps[0]
  const trackingRecently = lastUpdate !== null && now - lastUpdate < 5000

  return (
    <main className="dashboard">
      <header className="topbar">
        <a className="brand" href="#top" aria-label="Automatic Usage Tracker home">
          <span className="brand-icon" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
              <path d="M3 12h4l2.2-7 4.1 14 2.2-7H21" />
            </svg>
          </span>
          <span>Usage<span className="brand-light">Tracker</span></span>
        </a>
        <div className={`tracking-status ${trackingRecently ? 'is-live' : ''}`}>
          <span className="status-dot" />
          {trackingRecently ? 'Tracking' : 'Waiting for activity'}
        </div>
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
            <input aria-label="Choose a date in the period" type="date" value={anchorDate} onChange={(event) => event.currentTarget.value && setAnchorDate(event.currentTarget.value)} />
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
                {selectedApp === appName && (
                  <div className="window-breakdown">
                    <span className="window-breakdown-heading">Window titles</span>
                    {Object.entries(windowUsage[appName] ?? {}).sort(([, a], [, b]) => b - a).slice(0, 12).map(([title, seconds]) => (
                      <div className="window-usage" key={title}><span title={title}>{title}</span><strong>{formatDuration(seconds)}</strong></div>
                    ))}
                    {!windowUsage[appName] || Object.keys(windowUsage[appName]).length === 0 ? <small>Window titles are unavailable for this app or platform.</small> : null}
                  </div>
                )}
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
        <p>Launch at sign in. Window titles are recorded with app usage and saved locally on this device.</p>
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

      <footer className="dashboard-footer">
        <span><span className="footer-pulse" /> Updates automatically</span>
        <span>Close this window to keep tracking in the tray</span>
        <span>Daily totals are saved locally on this device</span>
      </footer>
    </main>
  )
}

export default App
