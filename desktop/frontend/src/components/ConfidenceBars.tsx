import type { StageStats } from '../../bindings/github.com/RajavarshanM2007/flakelab/internal/battery/models'
import { formatPct } from '../types'

interface ConfidenceBarsProps {
  stages: StageStats[]
}

export function ConfidenceBars({ stages }: ConfidenceBarsProps) {
  if (!stages || stages.length === 0) {
    return null
  }

  return (
    <div className="rounded-lg border border-slate-800 bg-[#1e293b] p-4">
      <div className="mb-3 flex items-center justify-between">
        <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-300">
          Stage Evidence &amp; 95% Wilson Confidence Intervals
        </h3>
        <span className="text-[11px] text-slate-400">
          Controlled single-variable comparison
        </span>
      </div>

      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
        {stages.map((st) => {
          const isClean = st.failures === 0
          const lowPct = Math.max(0, Math.min(100, st.ci_low * 100))
          const highPct = Math.max(lowPct, Math.min(100, st.ci_high * 100))
          const ratePct = Math.max(0, Math.min(100, st.repro_rate * 100))

          const barColor = isClean
            ? 'bg-emerald-500/80'
            : st.stage === 'order'
              ? 'bg-amber-500/85'
              : 'bg-rose-500/85'
          const rateText = isClean
            ? 'text-emerald-400'
            : st.stage === 'order'
              ? 'text-amber-300'
              : 'text-rose-300'

          return (
            <div
              key={`${st.stage}-${st.sandbox}`}
              className="rounded-md border border-slate-800 bg-[#0f172a] p-3"
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <span className="font-mono text-xs font-semibold uppercase text-slate-200">
                    {st.stage}
                  </span>
                  <span className="rounded border border-slate-700 bg-slate-800/80 px-1.5 py-0.5 font-mono text-[10px] text-slate-300">
                    [{st.sandbox || 'local'}]
                  </span>
                </div>
                <span className={`font-mono text-xs font-semibold ${rateText}`}>
                  {st.failures}/{st.trials} failed ({formatPct(st.repro_rate)})
                </span>
              </div>

              {/* 95% CI Track */}
              <div className="relative mt-3 h-2.5 w-full overflow-hidden rounded-full bg-slate-800">
                {/* CI span */}
                <div
                  className={`absolute top-0 h-full rounded-full opacity-40 ${barColor}`}
                  style={{
                    left: `${lowPct}%`,
                    width: `${Math.max(2, highPct - lowPct)}%`,
                  }}
                />
                {/* Point estimate marker */}
                <div
                  className={`absolute top-0 h-full w-1.5 rounded-full ${barColor}`}
                  style={{ left: `calc(${ratePct}% - 3px)` }}
                />
              </div>

              <div className="mt-2 flex items-center justify-between font-mono text-[11px] text-slate-400">
                <span>
                  95% CI [{formatPct(st.ci_low)}, {formatPct(st.ci_high)}]
                </span>
                {st.constraints?.cpus ? (
                  <span>cpus={st.constraints.cpus}</span>
                ) : st.constraints?.network ? (
                  <span>network={st.constraints.network}</span>
                ) : (
                  <span>unthrottled</span>
                )}
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}
