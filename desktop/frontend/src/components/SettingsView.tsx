import { useEffect, useState } from 'react'
import { Check, Save } from 'lucide-react'
import type { Settings } from '../../bindings/github.com/RajavarshanM2007/flakelab/desktop/models'

interface SettingsViewProps {
  settings: Settings
  onSave: (next: Settings) => Promise<void>
}

export function SettingsView({ settings, onSave }: SettingsViewProps) {
  const [form, setForm] = useState<Settings>(settings)
  const [saved, setSaved] = useState(false)

  useEffect(() => {
    setForm(settings)
  }, [settings])

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    await onSave(form)
    setSaved(true)
    setTimeout(() => setSaved(false), 2000)
  }

  return (
    <form
      onSubmit={handleSubmit}
      className="rounded-lg border border-slate-800 bg-[#1e293b] p-5"
    >
      <div className="mb-4 flex items-center justify-between border-b border-slate-800 pb-3">
        <div>
          <h2 className="text-sm font-semibold text-slate-100">
            Workbench Default Settings
          </h2>
          <p className="mt-0.5 text-xs text-slate-400">
            Configure SQLite store path, default executables, and Docker defaults.
          </p>
        </div>
        <button
          type="submit"
          className="inline-flex items-center gap-1.5 rounded-md bg-sky-600 px-3 py-1.5 text-xs font-semibold text-white transition hover:bg-sky-500"
        >
          {saved ? <Check className="h-3.5 w-3.5" /> : <Save className="h-3.5 w-3.5" />}
          {saved ? 'Saved' : 'Save Defaults'}
        </button>
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field
          label="SQLite DB Path (--db)"
          value={form.db_path}
          onChange={(v) => setForm({ ...form, db_path: v })}
          mono
        />
        <Field
          label="Default Workdir (--workdir)"
          value={form.work_dir}
          onChange={(v) => setForm({ ...form, work_dir: v })}
          mono
        />
        <Field
          label="Host Python (--python)"
          value={form.python_bin}
          onChange={(v) => setForm({ ...form, python_bin: v })}
          mono
        />
        <Field
          label="Container Python (--container-python)"
          value={form.container_python_bin}
          onChange={(v) => setForm({ ...form, container_python_bin: v })}
          mono
        />
        <Field
          label="Docker Image (--image)"
          value={form.docker_image}
          onChange={(v) => setForm({ ...form, docker_image: v })}
          mono
        />
        <Field
          label="Plugin Directory (--plugin-dir)"
          value={form.plugin_dir}
          onChange={(v) => setForm({ ...form, plugin_dir: v })}
          mono
        />
        <Field
          label="Default Timeout (--timeout)"
          value={form.timeout}
          onChange={(v) => setForm({ ...form, timeout: v })}
          mono
        />
        <Field
          label="Default PYTHONHASHSEED"
          value={form.hashseed}
          onChange={(v) => setForm({ ...form, hashseed: v })}
          mono
        />
      </div>
    </form>
  )
}

function Field({
  label,
  value,
  onChange,
  mono = false,
}: {
  label: string
  value: string
  onChange: (v: string) => void
  mono?: boolean
}) {
  return (
    <label className="block space-y-1">
      <span className="text-xs font-medium text-slate-300">{label}</span>
      <input
        type="text"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className={`w-full rounded-md border border-slate-700 bg-[#0f172a] px-2.5 py-1.5 text-xs text-slate-100 focus:border-sky-500 focus:outline-none ${
          mono ? 'font-mono' : ''
        }`}
      />
    </label>
  )
}
