export type SidebarTab = 'new-run' | 'history' | 'settings'
export type CenterTab = 'summary' | 'logs'

export interface ProgressEventPayload {
  run_id: string
  stage: string
  detail: string
  completed_trials: number
  total_trials: number
  status: string
}

export interface LogEventPayload {
  timestamp: string
  level: string
  stage: string
  message: string
}

export function formatPct(v: number): string {
  return `${Math.round((v || 0) * 100)}%`
}
