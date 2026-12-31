import {
  AlertTriangle,
  ArrowRight,
  Bug,
  CheckCircle2,
  Cpu,
  FileCode2,
  Flame,
  GitBranch,
  HelpCircle,
  Layers,
  Network,
  ShieldAlert,
} from 'lucide-react'
import type { RunDetails } from '../../bindings/github.com/RajavarshanM2007/flakelab/desktop/models'

interface VerdictBannerProps {
  details: RunDetails
}

export function VerdictBanner({ details }: VerdictBannerProps) {
  const { result, infra_error, infra_exit_code, experiments } = details

  if (infra_error) {
    const lastExp = experiments[experiments.length - 1]
    const snippet =
      lastExp?.stderr?.trim() ||
      lastExp?.stdout?.trim() ||
      infra_error
    return (
      <div className="rounded-lg border border-orange-500/40 bg-orange-950/30 p-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex items-start gap-3">
            <div className="mt-0.5 rounded-md bg-orange-500/15 p-2 text-orange-400">
              <ShieldAlert className="h-5 w-5" />
            </div>
            <div>
              <div className="flex items-center gap-2">
                <span className="inline-flex items-center rounded-full border border-orange-500/40 bg-orange-500/15 px-2.5 py-0.5 text-xs font-semibold uppercase tracking-wide text-orange-300">
                  Infra Error
                </span>
                <span className="font-mono text-xs text-orange-300/90">
                  exit={infra_exit_code ?? lastExp?.exit_code ?? -1}
                </span>
                <span className="rounded border border-slate-700 bg-slate-900/70 px-1.5 py-0.5 font-mono text-[11px] text-slate-300">
                  [{details.sandbox}]
                </span>
              </div>
              <p className="mt-1.5 text-sm font-medium text-slate-100">
                Pytest runner failed before completing the diagnostic stage
              </p>
              <p className="mt-0.5 font-mono text-xs text-orange-200/80">
                {details.victim_nodeid}
              </p>
            </div>
          </div>
        </div>
        <pre className="mt-3 max-h-40 overflow-auto rounded-md border border-orange-500/20 bg-slate-950/80 p-3 font-mono text-xs leading-relaxed text-orange-200 whitespace-pre-wrap">
          {snippet}
        </pre>
      </div>
    )
  }

  const verdict = result.verdict || 'unexplained'

  const theme = getVerdictTheme(verdict)
  const VerdictIcon = theme.icon

  return (
    <div className={`rounded-lg border ${theme.border} ${theme.bg} p-4`}>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex items-start gap-3">
          <div className={`mt-0.5 rounded-md p-2 ${theme.iconBg} ${theme.iconText}`}>
            <VerdictIcon className="h-5 w-5" />
          </div>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <span
                className={`inline-flex items-center rounded-full border px-2.5 py-0.5 text-xs font-semibold uppercase tracking-wide ${theme.badge}`}
              >
                {verdict}
              </span>
              <span className="rounded border border-slate-700 bg-slate-900/80 px-1.5 py-0.5 font-mono text-[11px] text-slate-300">
                [{details.sandbox}]
              </span>
              <span className="rounded border border-slate-700 bg-slate-900/80 px-1.5 py-0.5 font-mono text-[11px] text-slate-300">
                PYTHONHASHSEED={details.hash_seed || '0'}
              </span>
              {result.used_ddmin && (
                <span className="inline-flex items-center gap-1 rounded border border-rose-500/30 bg-rose-500/10 px-1.5 py-0.5 font-mono text-[11px] text-rose-300">
                  <GitBranch className="h-3 w-3" />
                  ddmin pair/subset
                </span>
              )}
            </div>
            <p className="mt-1.5 font-mono text-sm font-medium text-slate-100">
              {details.victim_nodeid}
            </p>
            <p className="mt-0.5 text-xs text-slate-300">
              {result.reason || details.evidence}
            </p>
          </div>
        </div>
        <div className="text-right">
          <div className="text-[11px] uppercase tracking-wider text-slate-400">
            Run ID
          </div>
          <div className="font-mono text-xs text-slate-300">{details.run_id}</div>
        </div>
      </div>

      {verdict === 'order-dependent' && (result.polluters?.length ?? 0) > 0 && (
        <div className="mt-4 rounded-md border border-slate-800 bg-[#0f172a]/90 p-3">
          <div className="mb-2 flex items-center justify-between">
            <span className="flex items-center gap-1.5 text-xs font-semibold uppercase tracking-wider text-amber-300">
              <Layers className="h-3.5 w-3.5" />
              Polluter → Victim Execution Trace
            </span>
            {result.guilty_files && result.guilty_files.length > 0 && (
              <span className="flex items-center gap-1 font-mono text-[11px] text-slate-400">
                <FileCode2 className="h-3 w-3" />
                {result.guilty_files.join(', ')}
              </span>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {result.polluters?.map((p, idx) => (
              <div key={p} className="flex items-center gap-2">
                <div className="flex items-center gap-1.5 rounded border border-amber-500/35 bg-amber-500/10 px-2.5 py-1 font-mono text-xs text-amber-200">
                  <span className="text-[10px] font-semibold text-amber-400">
                    P{idx + 1}
                  </span>
                  <span>{p}</span>
                </div>
                <ArrowRight className="h-3.5 w-3.5 text-slate-500" />
              </div>
            ))}
            <div className="flex items-center gap-1.5 rounded border border-rose-500/40 bg-rose-500/15 px-2.5 py-1 font-mono text-xs text-rose-200">
              <span className="text-[10px] font-semibold text-rose-400">
                VICTIM
              </span>
              <span>{details.victim_nodeid}</span>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}

function getVerdictTheme(verdict: string) {
  switch (verdict) {
    case 'order-dependent':
      return {
        border: 'border-amber-500/40',
        bg: 'bg-amber-950/20',
        iconBg: 'bg-amber-500/15',
        iconText: 'text-amber-400',
        badge: 'border-amber-500/40 bg-amber-500/15 text-amber-300',
        icon: AlertTriangle,
      }
    case 'broken':
      return {
        border: 'border-red-500/40',
        bg: 'bg-red-950/25',
        iconBg: 'bg-red-500/15',
        iconText: 'text-red-400',
        badge: 'border-red-500/40 bg-red-500/15 text-red-300',
        icon: Flame,
      }
    case 'brittle':
      return {
        border: 'border-rose-500/40',
        bg: 'bg-rose-950/20',
        iconBg: 'bg-rose-500/15',
        iconText: 'text-rose-400',
        badge: 'border-rose-500/40 bg-rose-500/15 text-rose-300',
        icon: Bug,
      }
    case 'cpu-sensitive':
      return {
        border: 'border-amber-500/40',
        bg: 'bg-amber-950/20',
        iconBg: 'bg-amber-500/15',
        iconText: 'text-amber-400',
        badge: 'border-amber-500/40 bg-amber-500/15 text-amber-300',
        icon: Cpu,
      }
    case 'network-dependent':
      return {
        border: 'border-sky-500/40',
        bg: 'bg-sky-950/20',
        iconBg: 'bg-sky-500/15',
        iconText: 'text-sky-400',
        badge: 'border-sky-500/40 bg-sky-500/15 text-sky-300',
        icon: Network,
      }
    case 'passing':
      return {
        border: 'border-emerald-500/40',
        bg: 'bg-emerald-950/20',
        iconBg: 'bg-emerald-500/15',
        iconText: 'text-emerald-400',
        badge: 'border-emerald-500/40 bg-emerald-500/15 text-emerald-300',
        icon: CheckCircle2,
      }
    default:
      return {
        border: 'border-slate-700',
        bg: 'bg-[#1e293b]',
        iconBg: 'bg-slate-800',
        iconText: 'text-slate-300',
        badge: 'border-slate-600 bg-slate-800 text-slate-300',
        icon: HelpCircle,
      }
  }
}
