import { useState } from 'react'
import { Check, CheckCircle2, Copy, Play, RefreshCw, XCircle } from 'lucide-react'
import type {
  ReplayResult,
  RunDetails,
} from '../../bindings/github.com/RajavarshanM2007/flakelab/desktop/models'

interface ReplayCardProps {
  details: RunDetails
  replayResult: ReplayResult | null
  replaying: boolean
  onReplay: (experimentID: string) => void
}

export function ReplayCard({
  details,
  replayResult,
  replaying,
  onReplay,
}: ReplayCardProps) {
  const [copied, setCopied] = useState(false)

  if (!details.replay_id) {
    return null
  }

  const cmd = details.replay_command || `flakelab replay ${details.replay_id}`

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(cmd)
      setCopied(true)
      setTimeout(() => setCopied(false), 1800)
    } catch {
      // ignore clipboard errors in restricted contexts
    }
  }

  return (
    <div className="rounded-lg border border-slate-800 bg-[#1e293b] p-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-300">
            One-Click Replay &amp; Verification
          </h3>
          <p className="mt-0.5 text-xs text-slate-400">
            Reuses persisted <span className="font-mono text-slate-300">python={details.python_bin || 'default'}</span>,{' '}
            <span className="font-mono text-slate-300">hashseed={details.hash_seed || '0'}</span>
            {details.sandbox === 'docker' && details.docker_image
              ? `, image=${details.docker_image}`
              : ''}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={handleCopy}
            className="flex items-center gap-2 rounded-md border border-slate-700 bg-[#0f172a] px-3 py-1.5 font-mono text-xs text-slate-200 transition hover:border-slate-500"
            title="Copy CLI replay command"
          >
            <span className="max-w-[340px] truncate">{cmd}</span>
            {copied ? (
              <Check className="h-3.5 w-3.5 text-emerald-400" />
            ) : (
              <Copy className="h-3.5 w-3.5 text-slate-400" />
            )}
          </button>

          <button
            type="button"
            disabled={replaying}
            onClick={() => onReplay(details.replay_id)}
            className="inline-flex items-center gap-1.5 rounded-md bg-emerald-600 px-3 py-1.5 text-xs font-semibold text-white transition hover:bg-emerald-500 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {replaying ? (
              <RefreshCw className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Play className="h-3.5 w-3.5" />
            )}
            {replaying ? 'Replaying...' : 'Replay'}
          </button>
        </div>
      </div>

      {replayResult && replayResult.experiment_id === details.replay_id && (
        <div className="mt-4 rounded-md border border-slate-800 bg-[#0f172a] p-3">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2 border-b border-slate-800 pb-2">
            <div className="flex items-center gap-2">
              {replayResult.matched ? (
                <CheckCircle2 className="h-4 w-4 text-emerald-400" />
              ) : (
                <XCircle className="h-4 w-4 text-rose-400" />
              )}
              <span
                className={`font-mono text-xs font-semibold ${
                  replayResult.matched ? 'text-emerald-300' : 'text-rose-300'
                }`}
              >
                matched={String(replayResult.matched)}
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-2 font-mono text-[11px] text-slate-400">
              <span>sandbox={replayResult.sandbox}</span>
              <span>•</span>
              <span>hashseed={replayResult.hash_seed}</span>
              <span>•</span>
              <span>tests={replayResult.order?.length ?? 0}</span>
              <span>•</span>
              <span>{replayResult.duration_ms.toFixed(0)}ms</span>
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="rounded border border-slate-800 bg-[#1e293b]/60 p-2.5">
              <div className="text-[11px] font-semibold uppercase tracking-wider text-slate-400">
                Original Experiment
              </div>
              <div className="mt-1.5 space-y-1 font-mono text-xs">
                <div>
                  reproduced:{' '}
                  <span
                    className={
                      replayResult.original_reproduced
                        ? 'text-amber-300'
                        : 'text-emerald-300'
                    }
                  >
                    {String(replayResult.original_reproduced)}
                  </span>
                </div>
                <div className="text-slate-300">
                  exit={replayResult.original_exit_code}, kind=
                  {replayResult.original_failure_kind || 'none'}
                </div>
              </div>
            </div>

            <div className="rounded border border-slate-800 bg-[#1e293b]/60 p-2.5">
              <div className="text-[11px] font-semibold uppercase tracking-wider text-slate-400">
                Replay Verification
              </div>
              <div className="mt-1.5 space-y-1 font-mono text-xs">
                <div>
                  reproduced:{' '}
                  <span
                    className={
                      replayResult.replay_reproduced
                        ? 'text-amber-300'
                        : 'text-emerald-300'
                    }
                  >
                    {String(replayResult.replay_reproduced)}
                  </span>
                </div>
                <div className="text-slate-300">
                  exit={replayResult.replay_exit_code}, kind=
                  {replayResult.replay_failure_kind || 'none'}
                </div>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
