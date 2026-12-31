import { useCallback, useEffect, useState } from 'react'
import { Events } from '@wailsio/runtime'
import {
  Activity,
  ChevronDown,
  ChevronRight,
  Container,
  FlaskConical,
  History,
  Laptop,
  Play,
  Settings as SettingsIcon,
  SlidersHorizontal,
} from 'lucide-react'
import * as FlakelabService from '../bindings/github.com/RajavarshanM2007/flakelab/desktop/flakelabservice'
import {
  RunRequest,
  Settings,
  type ReplayResult,
  type RunDetails,
  type RunSummary,
} from '../bindings/github.com/RajavarshanM2007/flakelab/desktop/models'
import { BottomLogDrawer } from './components/BottomLogDrawer'
import { ConfidenceBars } from './components/ConfidenceBars'
import { HistoryView } from './components/HistoryView'
import { LogsArtifactsTab } from './components/LogsArtifactsTab'
import { ReplayCard } from './components/ReplayCard'
import { SettingsView } from './components/SettingsView'
import { VerdictBanner } from './components/VerdictBanner'
import type {
  CenterTab,
  LogEventPayload,
  ProgressEventPayload,
  SidebarTab,
} from './types'

export function App() {
  const [sidebarTab, setSidebarTab] = useState<SidebarTab>('new-run')
  const [centerTab, setCenterTab] = useState<CenterTab>('summary')

  const [settings, setSettings] = useState<Settings>(new Settings())
  const [victim, setVictim] = useState('test_env_leak.py::test_victim_env_clean')
  const [workDir, setWorkDir] = useState('')
  const [sandbox, setSandbox] = useState<'local' | 'docker'>('local')
  const [pythonBin, setPythonBin] = useState('py')
  const [budget, setBudget] = useState(30)
  const [trials, setTrials] = useState(6)

  // Advanced options
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [containerPython, setContainerPython] = useState('python3')
  const [dockerImage, setDockerImage] = useState('flakelab-testbed:latest')
  const [pluginDir, setPluginDir] = useState('')
  const [prefixFile, setPrefixFile] = useState('')
  const [hashSeed, setHashSeed] = useState('0')

  const [running, setRunning] = useState(false)
  const [replaying, setReplaying] = useState(false)
  const [runError, setRunError] = useState<string | null>(null)
  const [details, setDetails] = useState<RunDetails | null>(null)
  const [replayResult, setReplayResult] = useState<ReplayResult | null>(null)

  const [historyRuns, setHistoryRuns] = useState<RunSummary[]>([])
  const [historyLoading, setHistoryLoading] = useState(false)

  const [drawerOpen, setDrawerOpen] = useState(true)
  const [progress, setProgress] = useState<ProgressEventPayload | null>(null)
  const [logs, setLogs] = useState<LogEventPayload[]>([])

  const refreshHistory = useCallback(async () => {
    setHistoryLoading(true)
    try {
      const list = await FlakelabService.ListRuns()
      setHistoryRuns(list ?? [])
    } catch (err) {
      setLogs((prev) => [
        ...prev,
        {
          timestamp: new Date().toTimeString().slice(0, 8),
          level: 'error',
          stage: 'history',
          message: String(err),
        },
      ])
    } finally {
      setHistoryLoading(false)
    }
  }, [])

  useEffect(() => {
    FlakelabService.GetSettings()
      .then((s) => {
        setSettings(s)
        setWorkDir(s.work_dir)
        setSandbox(s.sandbox === 'docker' ? 'docker' : 'local')
        setPythonBin(s.python_bin)
        setContainerPython(s.container_python_bin)
        setDockerImage(s.docker_image)
        setPluginDir(s.plugin_dir)
        setBudget(s.budget)
        setTrials(s.trials)
        setHashSeed(s.hashseed)
      })
      .catch(() => {})

    refreshHistory()

    const offProgress = Events.On('flakelab:progress', (ev) => {
      const payload = ev.data as ProgressEventPayload
      if (payload) {
        setProgress(payload)
      }
    })
    const offLog = Events.On('flakelab:log', (ev) => {
      const payload = ev.data as LogEventPayload
      if (payload) {
        setLogs((prev) => [...prev.slice(-499), payload])
      }
    })
    return () => {
      offProgress()
      offLog()
    }
  }, [refreshHistory])

  const handleRunDiagnostic = async (e: React.FormEvent) => {
    e.preventDefault()
    setRunning(true)
    setRunError(null)
    setReplayResult(null)
    setDrawerOpen(true)
    setSidebarTab('new-run')
    setCenterTab('summary')

    try {
      const res = await FlakelabService.Run(
        new RunRequest({
          victim_nodeid: victim.trim(),
          work_dir: workDir.trim(),
          sandbox,
          python_bin: pythonBin.trim(),
          container_python_bin: containerPython.trim(),
          docker_image: dockerImage.trim(),
          plugin_dir: pluginDir.trim(),
          prefix_file: prefixFile.trim(),
          budget: Number(budget) || 0,
          trials: Number(trials) || 6,
          cpu_quota: settings.cpu_quota || 0.25,
          timeout: settings.timeout || '60s',
          hashseed: hashSeed.trim() || '0',
          db_path: settings.db_path,
        }),
      )
      setDetails(res)
      await refreshHistory()
    } catch (err) {
      setRunError(String(err))
    } finally {
      setRunning(false)
    }
  }

  const handleReplay = async (experimentID: string) => {
    setReplaying(true)
    setRunError(null)
    setDrawerOpen(true)
    try {
      const res = await FlakelabService.Replay(experimentID)
      setReplayResult(res)
    } catch (err) {
      setRunError(String(err))
    } finally {
      setReplaying(false)
    }
  }

  const handleLoadRun = async (runID: string) => {
    setRunError(null)
    try {
      const loaded = await FlakelabService.GetRunDetails(runID)
      setDetails(loaded)
      setReplayResult(null)
      setSidebarTab('new-run')
      setCenterTab('summary')
    } catch (err) {
      setRunError(String(err))
    }
  }

  const handleSaveSettings = async (next: Settings) => {
    const saved = await FlakelabService.UpdateSettings(next)
    setSettings(saved)
    setWorkDir(saved.work_dir)
    setPythonBin(saved.python_bin)
    setContainerPython(saved.container_python_bin)
    setDockerImage(saved.docker_image)
    setPluginDir(saved.plugin_dir)
    setHashSeed(saved.hashseed)
    await refreshHistory()
  }

  return (
    <div className="flex h-screen w-screen flex-col overflow-hidden bg-[#0f172a] text-slate-100">
      {/* Top Bar */}
      <header className="flex h-12 shrink-0 items-center justify-between border-b border-slate-800 bg-[#0b1120] px-4">
        <div className="flex items-center gap-2.5">
          <div className="flex h-7 w-7 items-center justify-center rounded-md border border-amber-500/30 bg-amber-500/10 text-amber-400">
            <FlaskConical className="h-4 w-4" />
          </div>
          <span className="font-mono text-sm font-semibold tracking-tight text-slate-100">
            flakelab
          </span>
          <span className="rounded border border-slate-800 bg-slate-900 px-2 py-0.5 text-[11px] text-slate-400">
            Developer Workbench
          </span>
        </div>

        <div className="flex items-center gap-3">
          {progress && running && (
            <div className="flex items-center gap-2 rounded-full border border-sky-500/30 bg-sky-500/10 px-3 py-1 font-mono text-[11px] text-sky-300">
              <Activity className="h-3.5 w-3.5 animate-pulse" />
              <span>
                {progress.stage}
                {progress.total_trials > 0
                  ? ` (${progress.completed_trials}/${progress.total_trials})`
                  : ''}
              </span>
            </div>
          )}
          <span className="font-mono text-[11px] text-slate-500">
            db: {settings.db_path || 'flakelab.db'}
          </span>
        </div>
      </header>

      {/* Split Pane Body */}
      <div className="flex min-h-0 flex-1">
        {/* Left Sidebar: Navigation + Run Controls */}
        <aside className="flex w-80 shrink-0 flex-col border-r border-slate-800 bg-[#111827] lg:w-96">
          {/* Sidebar Navigation Tabs */}
          <nav className="grid grid-cols-3 border-b border-slate-800 bg-[#0f172a] p-1.5 gap-1">
            <NavButton
              active={sidebarTab === 'new-run'}
              onClick={() => setSidebarTab('new-run')}
              icon={<FlaskConical className="h-3.5 w-3.5" />}
              label="New Run"
            />
            <NavButton
              active={sidebarTab === 'history'}
              onClick={() => {
                setSidebarTab('history')
                refreshHistory()
              }}
              icon={<History className="h-3.5 w-3.5" />}
              label="History"
            />
            <NavButton
              active={sidebarTab === 'settings'}
              onClick={() => setSidebarTab('settings')}
              icon={<SettingsIcon className="h-3.5 w-3.5" />}
              label="Settings"
            />
          </nav>

          {/* Run Controls Form */}
          <form
            onSubmit={handleRunDiagnostic}
            className="flex flex-1 flex-col justify-between overflow-y-auto p-4"
          >
            <div className="space-y-3.5">
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-300">
                  Victim NodeID
                </label>
                <input
                  type="text"
                  required
                  value={victim}
                  onChange={(e) => setVictim(e.target.value)}
                  placeholder="test_env_leak.py::test_victim_env_clean"
                  className="w-full rounded-md border border-slate-700 bg-[#0f172a] px-2.5 py-1.5 font-mono text-xs text-slate-100 placeholder:text-slate-500 focus:border-sky-500 focus:outline-none"
                />
              </div>

              <div>
                <label className="mb-1 block text-xs font-medium text-slate-300">
                  Workdir
                </label>
                <input
                  type="text"
                  value={workDir}
                  onChange={(e) => setWorkDir(e.target.value)}
                  placeholder="testbed"
                  className="w-full rounded-md border border-slate-700 bg-[#0f172a] px-2.5 py-1.5 font-mono text-xs text-slate-100 placeholder:text-slate-500 focus:border-sky-500 focus:outline-none"
                />
              </div>

              <div>
                <label className="mb-1 block text-xs font-medium text-slate-300">
                  Sandbox Backend
                </label>
                <div className="grid grid-cols-2 gap-1.5 rounded-md border border-slate-700 bg-[#0f172a] p-1">
                  <button
                    type="button"
                    onClick={() => setSandbox('local')}
                    className={`flex items-center justify-center gap-1.5 rounded py-1.5 text-xs font-medium transition ${
                      sandbox === 'local'
                        ? 'bg-slate-800 text-emerald-300 shadow-sm'
                        : 'text-slate-400 hover:text-slate-200'
                    }`}
                  >
                    <Laptop className="h-3.5 w-3.5" />
                    local
                  </button>
                  <button
                    type="button"
                    onClick={() => setSandbox('docker')}
                    className={`flex items-center justify-center gap-1.5 rounded py-1.5 text-xs font-medium transition ${
                      sandbox === 'docker'
                        ? 'bg-slate-800 text-sky-300 shadow-sm'
                        : 'text-slate-400 hover:text-slate-200'
                    }`}
                  >
                    <Container className="h-3.5 w-3.5" />
                    docker
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-3 gap-2">
                <div className="col-span-1">
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Python
                  </label>
                  <input
                    type="text"
                    value={pythonBin}
                    onChange={(e) => setPythonBin(e.target.value)}
                    className="w-full rounded-md border border-slate-700 bg-[#0f172a] px-2 py-1.5 font-mono text-xs text-slate-100 focus:border-sky-500 focus:outline-none"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Budget
                  </label>
                  <input
                    type="number"
                    min={0}
                    value={budget}
                    onChange={(e) => setBudget(Number(e.target.value))}
                    className="w-full rounded-md border border-slate-700 bg-[#0f172a] px-2 py-1.5 font-mono text-xs text-slate-100 focus:border-sky-500 focus:outline-none"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-300">
                    Trials
                  </label>
                  <input
                    type="number"
                    min={1}
                    value={trials}
                    onChange={(e) => setTrials(Number(e.target.value))}
                    className="w-full rounded-md border border-slate-700 bg-[#0f172a] px-2 py-1.5 font-mono text-xs text-slate-100 focus:border-sky-500 focus:outline-none"
                  />
                </div>
              </div>

              {/* Collapsible Advanced Options Accordion */}
              <div className="rounded-md border border-slate-800 bg-[#0f172a]/70">
                <button
                  type="button"
                  onClick={() => setAdvancedOpen(!advancedOpen)}
                  className="flex w-full items-center justify-between px-3 py-2 text-xs font-medium text-slate-300 hover:text-white"
                >
                  <span className="flex items-center gap-1.5">
                    <SlidersHorizontal className="h-3.5 w-3.5 text-slate-400" />
                    Advanced Options
                  </span>
                  {advancedOpen ? (
                    <ChevronDown className="h-3.5 w-3.5 text-slate-400" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5 text-slate-400" />
                  )}
                </button>

                {advancedOpen && (
                  <div className="space-y-2.5 border-t border-slate-800 p-3">
                    <div>
                      <label className="mb-1 block font-mono text-[11px] text-slate-400">
                        --container-python (Docker)
                      </label>
                      <input
                        type="text"
                        value={containerPython}
                        onChange={(e) => setContainerPython(e.target.value)}
                        className="w-full rounded border border-slate-700 bg-[#0f172a] px-2 py-1 font-mono text-xs text-slate-100 focus:border-sky-500 focus:outline-none"
                      />
                    </div>
                    <div>
                      <label className="mb-1 block font-mono text-[11px] text-slate-400">
                        --image (Docker)
                      </label>
                      <input
                        type="text"
                        value={dockerImage}
                        onChange={(e) => setDockerImage(e.target.value)}
                        className="w-full rounded border border-slate-700 bg-[#0f172a] px-2 py-1 font-mono text-xs text-slate-100 focus:border-sky-500 focus:outline-none"
                      />
                    </div>
                    <div>
                      <label className="mb-1 block font-mono text-[11px] text-slate-400">
                        --plugin-dir (optional override)
                      </label>
                      <input
                        type="text"
                        value={pluginDir}
                        onChange={(e) => setPluginDir(e.target.value)}
                        placeholder="auto-detected"
                        className="w-full rounded border border-slate-700 bg-[#0f172a] px-2 py-1 font-mono text-xs text-slate-100 placeholder:text-slate-600 focus:border-sky-500 focus:outline-none"
                      />
                    </div>
                    <div>
                      <label className="mb-1 block font-mono text-[11px] text-slate-400">
                        --prefix-file (optional)
                      </label>
                      <input
                        type="text"
                        value={prefixFile}
                        onChange={(e) => setPrefixFile(e.target.value)}
                        placeholder="auto-collect preceding tests"
                        className="w-full rounded border border-slate-700 bg-[#0f172a] px-2 py-1 font-mono text-xs text-slate-100 placeholder:text-slate-600 focus:border-sky-500 focus:outline-none"
                      />
                    </div>
                    <div>
                      <label className="mb-1 block font-mono text-[11px] text-slate-400">
                        --hashseed
                      </label>
                      <input
                        type="text"
                        value={hashSeed}
                        onChange={(e) => setHashSeed(e.target.value)}
                        className="w-full rounded border border-slate-700 bg-[#0f172a] px-2 py-1 font-mono text-xs text-slate-100 focus:border-sky-500 focus:outline-none"
                      />
                    </div>
                  </div>
                )}
              </div>
            </div>

            <button
              type="submit"
              disabled={running}
              className="mt-4 flex w-full items-center justify-center gap-2 rounded-md bg-amber-500 px-4 py-2 text-xs font-semibold text-slate-950 transition hover:bg-amber-400 disabled:cursor-not-allowed disabled:opacity-50"
            >
              <Play className="h-3.5 w-3.5 fill-current" />
              {running ? 'Running Diagnostic...' : 'Run Diagnostic'}
            </button>
          </form>
        </aside>

        {/* Main Center Panel */}
        <main className="flex min-w-0 flex-1 flex-col overflow-y-auto p-5">
          {runError && (
            <div className="mb-4 rounded-lg border border-red-500/40 bg-red-950/30 p-3 font-mono text-xs text-red-200">
              {runError}
            </div>
          )}

          {sidebarTab === 'history' ? (
            <HistoryView
              runs={historyRuns}
              loading={historyLoading}
              onRefresh={refreshHistory}
              onLoadRun={handleLoadRun}
              onReplayExperiment={async (expID) => {
                setSidebarTab('new-run')
                await handleReplay(expID)
              }}
            />
          ) : sidebarTab === 'settings' ? (
            <SettingsView settings={settings} onSave={handleSaveSettings} />
          ) : !details ? (
            <div className="flex flex-1 flex-col items-center justify-center rounded-lg border border-dashed border-slate-800 bg-[#1e293b]/40 p-10 text-center">
              <FlaskConical className="h-10 w-10 text-slate-600" />
              <h2 className="mt-3 text-sm font-semibold text-slate-200">
                Ready to Diagnose Flaky Tests
              </h2>
              <p className="mt-1 max-w-md text-xs text-slate-400">
                Configure a victim nodeid and sandbox in the left sidebar and click{' '}
                <span className="font-semibold text-amber-300">Run Diagnostic</span>,
                or open <span className="font-semibold text-slate-200">History</span> to
                inspect and replay saved SQLite experiments.
              </p>
            </div>
          ) : (
            <div className="space-y-4">
              {/* Center Sub-Tabs */}
              <div className="flex items-center justify-between border-b border-slate-800 pb-2">
                <div className="flex gap-2">
                  <button
                    type="button"
                    onClick={() => setCenterTab('summary')}
                    className={`rounded-md px-3 py-1.5 text-xs font-medium transition ${
                      centerTab === 'summary'
                        ? 'bg-[#1e293b] text-slate-100 border border-slate-700'
                        : 'text-slate-400 hover:text-slate-200'
                    }`}
                  >
                    Summary
                  </button>
                  <button
                    type="button"
                    onClick={() => setCenterTab('logs')}
                    className={`rounded-md px-3 py-1.5 text-xs font-medium transition ${
                      centerTab === 'logs'
                        ? 'bg-[#1e293b] text-slate-100 border border-slate-700'
                        : 'text-slate-400 hover:text-slate-200'
                    }`}
                  >
                    Logs &amp; Artifacts ({details.experiments?.length ?? 0})
                  </button>
                </div>

                <div className="font-mono text-[11px] text-slate-400">
                  workdir: {details.work_dir}
                </div>
              </div>

              {centerTab === 'summary' ? (
                <div className="space-y-4">
                  <VerdictBanner details={details} />
                  <ConfidenceBars stages={details.result?.stages ?? []} />
                  <ReplayCard
                    details={details}
                    replayResult={replayResult}
                    replaying={replaying}
                    onReplay={handleReplay}
                  />
                </div>
              ) : (
                <LogsArtifactsTab experiments={details.experiments ?? []} />
              )}
            </div>
          )}
        </main>
      </div>

      {/* Bottom Drawer: Live Logs */}
      <BottomLogDrawer
        open={drawerOpen}
        onToggle={() => setDrawerOpen(!drawerOpen)}
        logs={logs}
        progress={progress}
        onClear={() => setLogs([])}
      />
    </div>
  )
}

function NavButton({
  active,
  onClick,
  icon,
  label,
}: {
  active: boolean
  onClick: () => void
  icon: React.ReactNode
  label: string
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={`flex items-center justify-center gap-1.5 rounded py-1.5 text-xs font-medium transition ${
        active
          ? 'bg-[#1e293b] text-slate-100 border border-slate-700'
          : 'text-slate-400 hover:text-slate-200'
      }`}
    >
      {icon}
      <span>{label}</span>
    </button>
  )
}

export default App
