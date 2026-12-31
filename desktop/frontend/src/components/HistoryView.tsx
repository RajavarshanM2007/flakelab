import { useMemo, useState } from 'react'
import { FolderOpen, Play, RefreshCw, Search } from 'lucide-react'
import type { RunSummary } from '../../bindings/github.com/RajavarshanM2007/flakelab/desktop/models'
import { formatPct } from '../types'

interface HistoryViewProps {
  runs: RunSummary[]
  loading: boolean
  onRefresh: () => void
  onLoadRun: (runID: string) => void
  onReplayExperiment: (experimentID: string) => void
}

export function HistoryView({
  runs,
  loading,
  onRefresh,
  onLoadRun,
  onReplayExperiment,
}: HistoryViewProps) {
  const [query, setQuery] = useState('')
  const [verdictFilter, setVerdictFilter] = useState('all')
  const [sandboxFilter, setSandboxFilter] = useState('all')

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    return runs.filter((r) => {
      if (verdictFilter !== 'all' && r.verdict !== verdictFilter) return false
      if (sandboxFilter !== 'all' && r.sandbox !== sandboxFilter) return false
      if (!q) return true
      return (
        r.victim_nodeid.toLowerCase().includes(q) ||
        r.run_id.toLowerCase().includes(q) ||
        r.verdict.toLowerCase().includes(q) ||
        (r.polluters || []).some((p) => p.toLowerCase().includes(q))
      )
    })
  }, [runs, query, verdictFilter, sandboxFilter])

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-slate-800 bg-[#1e293b] p-3">
        <div className="flex flex-1 flex-wrap items-center gap-2">
          <div className="relative min-w-[220px] flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-slate-400" />
            <input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search victim, polluter, or run ID..."
              className="w-full rounded-md border border-slate-700 bg-[#0f172a] py-1.5 pl-8 pr-3 font-mono text-xs text-slate-100 placeholder:text-slate-500 focus:border-sky-500 focus:outline-none"
            />
          </div>

          <select
            value={verdictFilter}
            onChange={(e) => setVerdictFilter(e.target.value)}
            className="rounded-md border border-slate-700 bg-[#0f172a] px-2.5 py-1.5 text-xs text-slate-200 focus:border-sky-500 focus:outline-none"
          >
            <option value="all">All Verdicts</option>
            <option value="order-dependent">order-dependent</option>
            <option value="broken">broken</option>
            <option value="brittle">brittle</option>
            <option value="cpu-sensitive">cpu-sensitive</option>
            <option value="network-dependent">network-dependent</option>
            <option value="unexplained">unexplained</option>
            <option value="infra-error">infra-error</option>
          </select>

          <select
            value={sandboxFilter}
            onChange={(e) => setSandboxFilter(e.target.value)}
            className="rounded-md border border-slate-700 bg-[#0f172a] px-2.5 py-1.5 text-xs text-slate-200 focus:border-sky-500 focus:outline-none"
          >
            <option value="all">All Sandboxes</option>
            <option value="local">local</option>
            <option value="docker">docker</option>
          </select>
        </div>

        <button
          type="button"
          onClick={onRefresh}
          disabled={loading}
          className="inline-flex items-center gap-1.5 rounded-md border border-slate-700 bg-[#0f172a] px-3 py-1.5 text-xs font-medium text-slate-200 transition hover:border-slate-500 disabled:opacity-50"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
          Refresh
        </button>
      </div>

      <div className="overflow-hidden rounded-lg border border-slate-800 bg-[#1e293b]">
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead className="border-b border-slate-800 bg-slate-900/70 text-[11px] uppercase tracking-wider text-slate-400">
              <tr>
                <th className="px-3 py-2.5">Victim</th>
                <th className="px-3 py-2.5">Verdict</th>
                <th className="px-3 py-2.5">Sandbox</th>
                <th className="px-3 py-2.5">Alone</th>
                <th className="px-3 py-2.5">Order</th>
                <th className="px-3 py-2.5">95% CI</th>
                <th className="px-3 py-2.5 text-right">Actions</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800">
              {filtered.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-4 py-8 text-center text-slate-400">
                    No matching runs found in SQLite store.
                  </td>
                </tr>
              ) : (
                filtered.map((r) => (
                  <tr key={r.run_id} className="hover:bg-slate-800/40">
                    <td className="px-3 py-2.5">
                      <div className="font-mono text-xs text-slate-100">
                        {r.victim_nodeid || '—'}
                      </div>
                      <div className="mt-0.5 font-mono text-[10px] text-slate-500">
                        {r.run_id} • seed={r.hash_seed || '0'}
                      </div>
                    </td>
                    <td className="px-3 py-2.5">
                      <VerdictPill verdict={r.verdict} />
                    </td>
                    <td className="px-3 py-2.5 font-mono text-[11px] text-slate-300">
                      [{r.sandbox}]
                    </td>
                    <td className="px-3 py-2.5 font-mono text-[11px] text-slate-300">
                      {r.alone.trials > 0
                        ? `${r.alone.failures}/${r.alone.trials}`
                        : '—'}
                    </td>
                    <td className="px-3 py-2.5 font-mono text-[11px] text-slate-300">
                      {r.order.trials > 0
                        ? `${r.order.failures}/${r.order.trials}`
                        : '—'}
                    </td>
                    <td className="px-3 py-2.5 font-mono text-[11px] text-slate-300">
                      [{formatPct(r.ci_low)}, {formatPct(r.ci_high)}]
                    </td>
                    <td className="px-3 py-2.5 text-right">
                      <div className="inline-flex items-center gap-1.5">
                        <button
                          type="button"
                          onClick={() => onLoadRun(r.run_id)}
                          className="inline-flex items-center gap-1 rounded border border-slate-700 bg-[#0f172a] px-2 py-1 text-[11px] font-medium text-slate-200 hover:border-sky-500 hover:text-sky-300"
                        >
                          <FolderOpen className="h-3 w-3" />
                          Load
                        </button>
                        {r.replay_id && (
                          <button
                            type="button"
                            onClick={() => onReplayExperiment(r.replay_id)}
                            className="inline-flex items-center gap-1 rounded border border-emerald-500/30 bg-emerald-500/10 px-2 py-1 text-[11px] font-medium text-emerald-300 hover:bg-emerald-500/20"
                          >
                            <Play className="h-3 w-3" />
                            Replay
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}

function VerdictPill({ verdict }: { verdict: string }) {
  const styles: Record<string, string> = {
    'order-dependent': 'border-amber-500/40 bg-amber-500/15 text-amber-300',
    broken: 'border-red-500/40 bg-red-500/15 text-red-300',
    brittle: 'border-rose-500/40 bg-rose-500/15 text-rose-300',
    'infra-error': 'border-orange-500/40 bg-orange-500/15 text-orange-300',
    'cpu-sensitive': 'border-amber-500/40 bg-amber-500/15 text-amber-300',
    'network-dependent': 'border-sky-500/40 bg-sky-500/15 text-sky-300',
  }
  const cls = styles[verdict] ?? 'border-slate-600 bg-slate-800 text-slate-300'
  return (
    <span className={`inline-block rounded-full border px-2 py-0.5 font-mono text-[10px] font-semibold ${cls}`}>
      {verdict}
    </span>
  )
}
