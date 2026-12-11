import { useEffect, useState } from 'react'
import { TrackerService } from '../../bindings/changeme'
import type { ActivityStatus } from '../../bindings/changeme/models'

export default function ActivityPreference({ status }: { status: ActivityStatus | null }) {
  const [enabled, setEnabled] = useState<boolean | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    TrackerService.GetActivityDetails()
      .then(setEnabled)
      .catch(() => setError('Could not load the activity details preference.'))
  }, [])

  const change = (next: boolean) => {
    setSaving(true)
    TrackerService.SetActivityDetails(next)
      .then(() => {
        setEnabled(next)
        setError('')
      })
      .catch(() => setError('Could not update the activity details preference.'))
      .finally(() => setSaving(false))
  }

  return (
    <section className="preferences" aria-labelledby="activity-heading">
      <div>
        <h2 id="activity-heading">Activity details</h2>
        <p>An AI model running on this computer labels what you do in each app. Window titles never leave this device and are not saved. Needs a one-time 2.5 GB download.</p>
        {enabled && status?.state === 'downloading' && (
          <div className="download-progress" role="progressbar" aria-label="Activity model download" aria-valuenow={Math.floor(status.progress * 100)} aria-valuemin={0} aria-valuemax={100}>
            <span style={{ width: `${status.progress * 100}%` }} />
          </div>
        )}
        {enabled && status?.state === 'error' && <p className="activity-status-error">{status.message}</p>}
      </div>
      <input
        className="startup-toggle"
        type="checkbox"
        aria-label="Label what you do in each app with a local AI model"
        checked={enabled ?? false}
        disabled={enabled === null || saving}
        onChange={(event) => change(event.currentTarget.checked)}
      />
      {error && <span className="settings-error" role="status">{error}</span>}
    </section>
  )
}
