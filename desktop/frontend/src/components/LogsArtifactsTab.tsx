import { useState } from 'react'
import { FileText, Terminal } from 'lucide-react'
import type { ExperimentDetail } from '../../bindings/github.com/RajavarshanM2007/flakelab/desktop/models'

interface LogsArtifactsTabProps {
  experiments: ExperimentDetail[]
}

export function LogsArtifactsTab({ experiments }: LogsArtifactsTabProps) {
  const [selectedIdx, setSelectedIdx] = useState(
    Math.max(0, experiments.length - 1),
  )

  if (!experiments || experiments.length === 0) {
    return (
      <div className="rounded-lg border border-slate-800 bg-[#1e293b] p-6 text-center text-xs text-slate-400">
        No persisted experiments or artifacts for this run yet.
      </div>
    )
  }

  const safeIdx = Math.min(selectedIdx, experiments.length - 1)
  const exp = experiments[safeIdx]

  return (
    <div className="space-y-4">
      {/* Experiment selector */}
      <div className="rounded-lg border border-slate-800 bg-[#1e293b] p-3">
        <div className="mb-2 text-xs font-semibold uppercase tracking-wider text-slate-300">
          Persisted Experiments ({experiments.length})
        </div>
        <div className="flex flex-wrap gap-1.5">
          {experiments.map((item, idx) => {
            const active = idx === safeIdx
            const badgeColor = item.reproduced
              ? 'border-amber-500/40 text-amber-300'
              : item.failure_kind === 'infra'
                ? 'border-orange-500/40 text-orange-300'
                : 'border-emerald-500/30 text-emerald-300'
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => setSelectedIdx(idx)}
                className={`rounded border px-2.5 py-1 font-mono text-[11px] transition ${
                  active
                    ? 'border-sky-500 bg-sky-500/15 text-sky-200'
                    : `bg-[#0f172a] hover:border-slate-600 ${badgeColor}`
                }`}
              >
                {item.kind} #{idx + 1} (exit={item.exit_code})
              </button>
            )
          })}
        </div>
      </div>

      {/* Order & metadata */}
      <div className="rounded-lg border border-slate-800 bg-[#1e293b] p-4">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-800 pb-2">
          <div className="font-mono text-xs font-semibold text-slate-200">
            {exp.id}
          </div>
          <div className="flex flex-wrap gap-3 font-mono text-[11px] text-slate-400">
            <span>sandbox={exp.sandbox || 'local'}</span>
            <span>hashseed={exp.hash_seed}</span>
            <span>exit={exp.exit_code}</span>
            <span>kind={exp.failure_kind || 'none'}</span>
            <span>saw_finish={String(exp.saw_finish)}</span>
            <span>{exp.duration_ms.toFixed(1)}ms</span>
          </div>
        </div>

        {/* JSONL Phase Events from internal/store */}
        <div className="mt-3">
          <div className="mb-2 flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-slate-300">
            <FileText className="h-3.5 w-3.5 text-sky-400" />
            JSONL Phase Events ({exp.attempts?.length ?? 0})
          </div>
          {exp.attempts && exp.attempts.length > 0 ? (
            <div className="max-h-60 overflow-auto rounded border border-slate-800 bg-[#0f172a]">
              <table className="w-full text-left font-mono text-[11px]">
                <thead className="sticky top-0 bg-slate-900 text-slate-400">
                  <tr>
                    <th className="px-2.5 py-1.5">NodeID</th>
                    <th className="px-2.5 py-1.5">Phase</th>
                    <th className="px-2.5 py-1.5">Attempt</th>
                    <th className="px-2.5 py-1.5">Outcome</th>
                    <th className="px-2.5 py-1.5">Duration</th>
                    <th className="px-2.5 py-1.5">Error Sig</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-800/80">
                  {exp.attempts.map((a, i) => (
                    <tr key={`${a.NodeID}-${a.Phase}-${i}`} className="hover:bg-slate-800/40">
                      <td className="px-2.5 py-1.5 text-slate-200">{a.NodeID}</td>
                      <td className="px-2.5 py-1.5 text-slate-400">{a.Phase}</td>
                      <td className="px-2.5 py-1.5 text-slate-400">#{a.AttemptNum}</td>
                      <td
                        className={`px-2.5 py-1.5 font-semibold ${
                          a.Outcome === 'failed'
                            ? 'text-rose-400'
                            : 'text-emerald-400'
                        }`}
                      >
                        {a.Outcome}
                      </td>
                      <td className="px-2.5 py-1.5 text-slate-400">
                        {a.DurationMS.toFixed(2)}ms
                      </td>
                      <td className="px-2.5 py-1.5 text-amber-300/90">
                        {a.ErrorSig || '—'}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <div className="rounded border border-slate-800 bg-[#0f172a] p-3 font-mono text-xs text-slate-400">
              No phase events recorded for this experiment.
            </div>
          )}
        </div>

        {/* Raw stdout / stderr */}
        <div className="mt-4 grid grid-cols-1 gap-3 lg:grid-cols-2">
          <div>
            <div className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-slate-300">
              <Terminal className="h-3.5 w-3.5 text-slate-400" />
              Raw Stdout
            </div>
            <pre className="max-h-56 overflow-auto rounded border border-slate-800 bg-[#0f172a] p-3 font-mono text-[11px] leading-relaxed text-slate-300 whitespace-pre-wrap">
              {exp.stdout?.trim() || '(no captured stdout in current session)'}
            </pre>
          </div>
          <div>
            <div className="mb-1.5 flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-slate-300">
              <Terminal className="h-3.5 w-3.5 text-orange-400" />
              Raw Stderr
            </div>
            <pre className="max-h-56 overflow-auto rounded border border-slate-800 bg-[#0f172a] p-3 font-mono text-[11px] leading-relaxed text-orange-200/90 whitespace-pre-wrap">
              {exp.stderr?.trim() || '(no captured stderr in current session)'}
            </pre>
          </div>
        </div>
      </div>
    </div>
  )
}
