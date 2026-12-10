import { useEffect, useMemo, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import { TrackerService } from '../bindings/changeme'
import { UsageUpdate } from '../bindings/events'

type AppUsage = Record<string, number>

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

function App() {
  const [usage, setUsage] = useState<AppUsage>({})
  const usageDateRef = useRef(localDateKey(new Date()))
  const [usageDate, setUsageDate] = useState(usageDateRef.current)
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
      const today = localDateKey(new Date())
      if (today !== usageDateRef.current) {
        usageDateRef.current = today
        setUsageDate(today)
        setUsage({})
      }
    }, 1000)
    const unsubscribe = Events.On(UsageUpdate, (event) => {
      const { date, appName, seconds } = event.data
      if (!appName || !Number.isFinite(seconds)) return

      const dayChanged = date !== usageDateRef.current
      if (dayChanged) {
        usageDateRef.current = date
        setUsageDate(date)
      }
      setUsage((current) => {
        const next = dayChanged ? {} : current
        return { ...next, [appName]: Math.max(next[appName] ?? 0, seconds) }
      })
      setLastUpdate(Date.now())
      setLoadError('')
    })

    TrackerService.GetStats()
      .then((stats) => {
        if (!stats || stats.date < usageDateRef.current) return
        const dayChanged = stats.date !== usageDateRef.current
        usageDateRef.current = stats.date
        setUsageDate(stats.date)
        setUsage((current) => {
          const initial = stats.apps ?? {}
          return Object.fromEntries(
            Object.entries(initial).map(([appName, seconds]) => [
              appName,
              Math.max(dayChanged ? 0 : current[appName] ?? 0, seconds ?? 0),
            ]),
          )
        })
        setLoadError('')
      })
      .catch(() => setLoadError('Could not load usage yet.'))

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
            <span className="summary-label">Tracked today · {usageDate}</span>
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
          <span className="app-count">{apps.length} {apps.length === 1 ? 'app' : 'apps'}</span>
        </div>

        <div className="app-list" aria-live="polite">
          {apps.length > 0 ? apps.map(([appName, seconds], index) => {
            const share = totalSeconds > 0 ? (seconds / totalSeconds) * 100 : 0
            return (
              <article className="app-row" key={appName}>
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
          <p>Launch the tracker when you sign in. It starts in the background.</p>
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
