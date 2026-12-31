import { useEffect, useRef } from 'react'
import { ChevronDown, ChevronUp, Terminal, Trash2 } from 'lucide-react'
import type { LogEventPayload, ProgressEventPayload } from '../types'

interface BottomLogDrawerProps {
  open: boolean
  onToggle: () => void
  logs: LogEventPayload[]
  progress: ProgressEventPayload | null
  onClear: () => void
}

export function BottomLogDrawer({
  open,
  onToggle,
  logs,
  progress,
  onClear,
}: BottomLogDrawerProps) {
  const endRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    if (open) {
      endRef.current?.scrollIntoView({ behavior: 'smooth' })
    }
  }, [logs.length, open])

  return (
    <div className="border-t border-slate-800 bg-[#0b1120]">
      <div className="flex items-center justify-between px-4 py-2">
        <button
          type="button"
          onClick={onToggle}
          className="flex items-center gap-2 text-xs font-medium text-slate-300 hover:text-white"
        >
          <Terminal className="h-3.5 w-3.5 text-emerald-400" />
          <span>Live Execution Logs</span>
          <span className="rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[10px] text-slate-400">
            {logs.length}
          </span>
          {progress && (
            <span className="ml-2 font-mono text-[11px] text-sky-300">
              [{progress.stage}] {progress.detail}
            </span>
          )}
          {open ? (
            <ChevronDown className="h-3.5 w-3.5 text-slate-400" />
          ) : (
            <ChevronUp className="h-3.5 w-3.5 text-slate-400" />
          )}
        </button>

        {open && (
          <button
            type="button"
            onClick={onClear}
            className="inline-flex items-center gap-1 rounded px-2 py-0.5 text-[11px] text-slate-400 hover:bg-slate-800 hover:text-slate-200"
          >
            <Trash2 className="h-3 w-3" />
            Clear
          </button>
        )}
      </div>

      {open && (
        <div className="h-44 overflow-y-auto border-t border-slate-800/80 bg-[#090e1a] px-4 py-2 font-mono text-[11px] leading-relaxed">
          {logs.length === 0 ? (
            <div className="text-slate-500">
              Waiting for diagnostic or replay output...
            </div>
          ) : (
            logs.map((entry, idx) => {
              const lvlColor =
                entry.level === 'error' || entry.level === 'stderr'
                  ? 'text-orange-300'
                  : entry.level === 'stdout'
                    ? 'text-slate-300'
                    : 'text-emerald-300'
              return (
                <div key={idx} className="flex gap-2 whitespace-pre-wrap break-all">
                  <span className="shrink-0 text-slate-600">{entry.timestamp}</span>
                  <span className="shrink-0 text-sky-400">[{entry.stage}]</span>
                  <span className={lvlColor}>{entry.message}</span>
                </div>
              )
            })
          )}
          <div ref={endRef} />
        </div>
      )}
    </div>
  )
}
