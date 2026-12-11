import { formatDuration, type DateRange, type Period } from '@/lib/time'

type OverviewProps = {
  period: Period
  range: DateRange
  apps: [string, number][]
  totalSeconds: number
}

export default function Overview({ period, range, apps, totalSeconds }: OverviewProps) {
  const topApp = apps[0]
  return (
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
  )
}
