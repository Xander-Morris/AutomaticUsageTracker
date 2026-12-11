import { useEffect, useState } from 'react'
import { TrackerService } from '../../bindings/changeme'

export default function StartupPreference() {
  const [launchAtLogin, setLaunchAtLogin] = useState<boolean | null>(null)
  const [canConfigure, setCanConfigure] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    TrackerService.GetLaunchAtLogin()
      .then(setLaunchAtLogin)
      .catch(() => setError('Could not load startup preference.'))
    TrackerService.CanConfigureLaunchAtLogin()
      .then(setCanConfigure)
      .catch(() => setError('Could not load startup settings.'))
  }, [])

  const change = (enabled: boolean) => {
    setSaving(true)
    TrackerService.SetLaunchAtLogin(enabled)
      .then(() => {
        setLaunchAtLogin(enabled)
        setError('')
      })
      .catch(() => setError('Could not update the startup preference.'))
      .finally(() => setSaving(false))
  }

  return (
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
        disabled={!canConfigure || launchAtLogin === null || saving}
        onChange={(event) => change(event.currentTarget.checked)}
      />
      {error && <span className="settings-error" role="status">{error}</span>}
      {!canConfigure && launchAtLogin !== null && (
        <span className="settings-note">Available in the installed app</span>
      )}
    </section>
  )
}
