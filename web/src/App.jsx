import { useState, useEffect, useRef, useCallback } from 'react'
import Globe from './Globe'
import './App.css'

function useTelemetry() {
  const [telemetry, setTelemetry] = useState(null)
  const [tasks, setTasks] = useState({})
  const [passes, setPasses] = useState(null)
  const [connected, setConnected] = useState(false)
  const wsRef = useRef(null)

  useEffect(() => {
    function connect() {
      const ws = new WebSocket(`ws://${window.location.host}/ws`)
      wsRef.current = ws

      ws.onopen = () => setConnected(true)
      ws.onclose = () => {
        setConnected(false)
        setTimeout(connect, 2000)
      }
      ws.onmessage = (e) => {
        try {
          const msg = JSON.parse(e.data)
          if (msg.type === 'task_status') {
            setTasks(prev => ({
              ...prev,
              [msg.task_id]: { ...prev[msg.task_id], ...msg },
            }))
          } else if (msg.type === 'pass_schedule') {
            setPasses(msg)
          } else {
            setTelemetry(msg)
          }
        } catch {}
      }
    }
    connect()
    return () => wsRef.current?.close()
  }, [])

  return { telemetry, tasks, passes, connected }
}

function getBarColor(value) {
  if (value > 80) return 'var(--accent-red)'
  if (value > 60) return 'var(--accent-amber)'
  return 'var(--accent-green)'
}

function getBatteryColor(pct) {
  if (pct < 20) return 'critical'
  if (pct < 40) return 'warning'
  return 'good'
}

function formatUptime(seconds) {
  const h = Math.floor(seconds / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  const s = seconds % 60
  return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

function MetricCard({ label, value, unit, colorClass, barValue, barColor }) {
  return (
    <div className="metric-card">
      <div className="metric-label">{label}</div>
      <div className={`metric-value ${colorClass || ''}`}>
        {value}<span className="metric-unit">{unit}</span>
      </div>
      {barValue !== undefined && (
        <div className="metric-bar">
          <div
            className="metric-bar-fill"
            style={{ width: `${Math.min(barValue, 100)}%`, background: barColor }}
          />
        </div>
      )}
    </div>
  )
}

function parseCommand(input) {
  const parts = input.trim().split(/\s+/)
  const cmd = parts[0]?.toLowerCase()
  const args = parts.slice(1)

  switch (cmd) {
    case 'capture': {
      const cam = args.find(a => a.startsWith('--cam='))?.split('=')[1] || 'CAM-MAIN'
      const res = args.find(a => a.startsWith('--res='))?.split('=')[1] || '1920x1080'
      const [rx, ry] = res.split('x').map(Number)
      return { type: 'capture_image', camera_id: cam, resolution_x: rx || 1920, resolution_y: ry || 1080 }
    }
    case 'power': {
      const mode = (args[0] || 'normal').toUpperCase()
      if (!['NORMAL', 'LOW_POWER', 'SAFE'].includes(mode)) return { error: `Unknown power mode: ${mode}. Use: normal, low_power, safe` }
      return { type: 'set_power_mode', power_mode: mode }
    }
    case 'trajectory':
    case 'burn': {
      const dx = parseFloat(args[0]) || 0
      const dy = parseFloat(args[1]) || 0
      const dz = parseFloat(args[2]) || 0
      if (dx === 0 && dy === 0 && dz === 0) return { error: 'Usage: trajectory <dx> <dy> <dz>  (km/s)' }
      return { type: 'adjust_trajectory', delta_x: dx, delta_y: dy, delta_z: dz }
    }
    case 'status': return { status: true }
    case 'help': return { help: true }
    case 'clear': return { clear: true }
    default:
      return { error: `Unknown command: ${cmd}. Type "help" for available commands.` }
  }
}

const HELP_TEXT = `Available commands:
  capture [--cam=ID] [--res=WxH]    Capture image
  power <normal|low_power|safe>     Set power mode
  trajectory <dx> <dy> <dz>         Delta-v burn (km/s)
  burn <dx> <dy> <dz>               Alias for trajectory
  status                            Show satellite state
  clear                             Clear terminal
  help                              Show this help`

const COMMANDS = ['capture', 'power', 'trajectory', 'burn', 'status', 'help', 'clear']

function Terminal({ onCommand, telemetryData }) {
  const [history, setHistory] = useState([{ type: 'system', text: 'SatC2 Ground Terminal v1.0 — Type "help" for commands.' }])
  const [input, setInput] = useState('')
  const [cmdHistory, setCmdHistory] = useState([])
  const [historyIdx, setHistoryIdx] = useState(-1)
  const [suggestion, setSuggestion] = useState('')
  const bottomRef = useRef(null)
  const inputRef = useRef(null)

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' })
  }, [history])

  useEffect(() => {
    inputRef.current?.focus()
  }, [])

  const addOutput = useCallback((entries) => {
    setHistory(prev => [...prev, ...entries])
  }, [])

  const handleSubmit = useCallback(async (e) => {
    e.preventDefault()
    const trimmed = input.trim()
    if (!trimmed) return

    setCmdHistory(prev => [trimmed, ...prev].slice(0, 50))
    setHistoryIdx(-1)
    setInput('')
    setSuggestion('')

    addOutput([{ type: 'input', text: trimmed }])

    const parsed = parseCommand(trimmed)

    if (parsed.error) {
      addOutput([{ type: 'error', text: parsed.error }])
      return
    }
    if (parsed.help) {
      addOutput([{ type: 'system', text: HELP_TEXT }])
      return
    }
    if (parsed.clear) {
      setHistory([])
      return
    }
    if (parsed.status) {
      if (!telemetryData) {
        addOutput([{ type: 'error', text: 'No telemetry data available.' }])
        return
      }
      const d = telemetryData
      const geo = d.geo_position || {}
      const bat = d.battery || {}
      const lines = [
        `Satellite: ${d.satellite_id}  Mode: ${d.power_mode}  ${d.in_eclipse ? 'ECLIPSE' : 'SUNLIT'}`,
        `Position:  lat=${geo.latitude_deg?.toFixed(2)}°  lon=${geo.longitude_deg?.toFixed(2)}°  alt=${geo.altitude_km?.toFixed(1)}km`,
        `Battery:   ${bat.charge_percent?.toFixed(1)}%  ${bat.voltage?.toFixed(2)}V`,
        `Thermal:   cpu=${d.temperature?.cpu_celsius?.toFixed(1)}°C  panel=${d.temperature?.solar_panel_celsius?.toFixed(1)}°C`,
        `Payload:   buffer ${d.payload?.image_buffer_used}/${d.payload?.image_buffer_capacity}`,
      ]
      addOutput(lines.map(text => ({ type: 'info', text })))
      return
    }

    addOutput([{ type: 'info', text: `Sending ${parsed.type}...` }])

    try {
      const res = await fetch('/api/command', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...parsed, satellite_id: 'SAT-001' }),
      })
      const result = await res.json()
      const lines = [{
        type: result.success ? 'success' : 'error',
        text: `${result.task_id || result.command_id}: ${result.status || (result.success ? 'ACK' : 'NACK')}`,
      }]
      if (result.queued) {
        lines.push({ type: 'info', text: `Queued — next pass via ${result.next_pass} in ${result.time_to_pass}` })
      }
      addOutput(lines)
    } catch (err) {
      addOutput([{ type: 'error', text: `Failed: ${err.message}` }])
    }
  }, [input, telemetryData, addOutput])

  const handleKeyDown = useCallback((e) => {
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      const newIdx = Math.min(historyIdx + 1, cmdHistory.length - 1)
      setHistoryIdx(newIdx)
      if (cmdHistory[newIdx]) setInput(cmdHistory[newIdx])
    } else if (e.key === 'ArrowDown') {
      e.preventDefault()
      const newIdx = historyIdx - 1
      if (newIdx < 0) {
        setHistoryIdx(-1)
        setInput('')
      } else {
        setHistoryIdx(newIdx)
        setInput(cmdHistory[newIdx])
      }
    } else if (e.key === 'Tab') {
      e.preventDefault()
      if (suggestion) {
        setInput(suggestion)
        setSuggestion('')
      }
    }
  }, [historyIdx, cmdHistory, suggestion])

  const handleChange = useCallback((e) => {
    const val = e.target.value
    setInput(val)
    setHistoryIdx(-1)
    if (val.length > 0) {
      const match = COMMANDS.find(c => c.startsWith(val.toLowerCase()))
      setSuggestion(match && match !== val.toLowerCase() ? match : '')
    } else {
      setSuggestion('')
    }
  }, [])

  return (
    <div className="terminal" onClick={() => inputRef.current?.focus()}>
      <div className="terminal-output">
        {history.map((entry, i) => (
          <div key={i} className={`terminal-line ${entry.type}`}>
            {entry.type === 'input' && <span className="terminal-prompt">{'>'} </span>}
            <span style={{ whiteSpace: 'pre-wrap' }}>{entry.text}</span>
          </div>
        ))}
        <div ref={bottomRef} />
      </div>
      <form className="terminal-input-row" onSubmit={handleSubmit}>
        <span className="terminal-prompt">{'>'}</span>
        <div className="terminal-input-wrapper">
          {suggestion && <span className="terminal-suggestion">{suggestion}</span>}
          <input
            ref={inputRef}
            className="terminal-input"
            value={input}
            onChange={handleChange}
            onKeyDown={handleKeyDown}
            spellCheck={false}
            autoComplete="off"
          />
        </div>
      </form>
    </div>
  )
}

function formatDuration(seconds) {
  if (seconds < 60) return `${Math.round(seconds)}s`
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ${Math.round(seconds % 60)}s`
  return `${Math.floor(seconds / 3600)}h ${Math.floor((seconds % 3600) / 60)}m`
}

function TaskPanel({ tasks }) {
  const taskList = Object.values(tasks).sort((a, b) => (b.task_id || '').localeCompare(a.task_id || ''))

  const statusColor = (status) => {
    switch (status) {
      case 'COMPLETED': return 'var(--accent-green)'
      case 'FAILED': return 'var(--accent-red)'
      case 'SENT': case 'IN_PROGRESS': return 'var(--accent-cyan)'
      case 'QUEUED': return 'var(--accent-amber)'
      default: return 'rgba(255,255,255,0.4)'
    }
  }

  if (taskList.length === 0) {
    return <div style={{ color: 'var(--text-dim)', fontStyle: 'italic', fontSize: 11 }}>No tasks yet. Send a command to create one.</div>
  }

  return (
    <div className="task-list">
      {taskList.map(t => (
        <div key={t.task_id} className="task-item">
          <div className="task-header">
            <span className="task-id">{t.task_id}</span>
            <span className="task-status" style={{ color: statusColor(t.status), borderColor: statusColor(t.status) }}>
              {t.status}
            </span>
          </div>
          {t.action && <div className="task-action">{t.action}</div>}
          {t.message && <div className="task-message">{t.message}</div>}
        </div>
      ))}
    </div>
  )
}

function PassTimeline({ passes }) {
  if (!passes || !passes.passes || passes.passes.length === 0) {
    return (
      <div style={{ fontSize: 11 }}>
        <div style={{ color: 'var(--text-dim)', fontStyle: 'italic', marginBottom: 8 }}>
          Waiting for pass data...
        </div>
        {passes && (
          <div className="pass-state">
            <span className={`pass-indicator ${passes.in_pass ? 'active' : 'waiting'}`}>
              {passes.in_pass ? 'IN PASS' : 'NO PASS'}
            </span>
            {passes.next_station && (
              <span style={{ color: 'var(--text-dim)', fontSize: 10 }}>
                Next: {passes.next_station} in {formatDuration(passes.time_to_next_seconds || 0)}
              </span>
            )}
          </div>
        )}
      </div>
    )
  }

  const now = Date.now()

  return (
    <div className="pass-timeline">
      <div className="pass-state">
        <span className={`pass-indicator ${passes.in_pass ? 'active' : 'waiting'}`}>
          {passes.in_pass ? 'IN PASS' : 'NO PASS'}
        </span>
        {passes.active_station && (
          <span style={{ color: 'var(--accent-green)', fontSize: 10, fontWeight: 600 }}>
            {passes.active_station}
          </span>
        )}
        {!passes.in_pass && passes.next_station && (
          <span style={{ color: 'var(--text-dim)', fontSize: 10 }}>
            Next: {passes.next_station} in {formatDuration(passes.time_to_next_seconds || 0)}
          </span>
        )}
      </div>
      <div className="pass-list">
        {passes.passes.slice(0, 8).map((p, i) => {
          const start = new Date(p.start)
          const end = new Date(p.end)
          const isActive = now >= start.getTime() && now <= end.getTime()
          const isPast = now > end.getTime()
          return (
            <div key={i} className={`pass-item ${isActive ? 'active' : ''} ${isPast ? 'past' : ''}`}>
              <div className="pass-station">{p.station_name}</div>
              <div className="pass-times">
                {start.toLocaleTimeString('en-US', { hour12: false, hour: '2-digit', minute: '2-digit' })}
                {' - '}
                {end.toLocaleTimeString('en-US', { hour12: false, hour: '2-digit', minute: '2-digit' })}
              </div>
              <div className="pass-elev">
                {p.max_elevation_deg?.toFixed(1)}°
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}

function App() {
  const { telemetry: data, tasks, passes, connected } = useTelemetry()
  const [events, setEvents] = useState([])
  const [toast, setToast] = useState(null)
  const [rightTab, setRightTab] = useState('events')
  const eventLogRef = useRef(null)
  useEffect(() => {
    if (!data) return
    setEvents(prev => {
      const entry = {
        time: new Date().toLocaleTimeString('en-US', { hour12: false }),
        type: 'telemetry',
        msg: `bat=${data.battery.charge_percent.toFixed(0)}% cpu_t=${data.temperature.cpu_celsius.toFixed(0)}°C lat=${data.geo_position?.latitude_deg?.toFixed(1) ?? '?'}° ${data.power_mode || ''}`,
      }
      return [entry, ...prev].slice(0, 100)
    })
  }, [data])

  const sendCommand = useCallback(async (type, details) => {
    const body = { type, satellite_id: 'SAT-001', ...details }
    try {
      const res = await fetch('/api/command', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      })
      const result = await res.json()

      setEvents(prev => [{
        time: new Date().toLocaleTimeString('en-US', { hour12: false }),
        type: 'command',
        msg: `${type} → ${result.success ? 'ACK' : 'NACK'} (${result.command_id})`,
      }, ...prev].slice(0, 100))

      setToast(`Command ${result.command_id}: ${result.success ? 'SUCCESS' : 'FAILED'}`)
      setTimeout(() => setToast(null), 3000)
    } catch (err) {
      setToast(`Command failed: ${err.message}`)
      setTimeout(() => setToast(null), 3000)
    }
  }, [])

  const battery = data?.battery || { charge_percent: 0, voltage: 0, current_amps: 0 }
  const temp = data?.temperature || { solar_panel_celsius: 0, battery_celsius: 0, cpu_celsius: 0 }
  const system = data?.system || { cpu_usage_percent: 0, mem_usage_percent: 0, uptime_seconds: 0 }
  const geo = data?.geo_position || { latitude_deg: 0, longitude_deg: 0, altitude_km: 0 }
  const powerMode = data?.power_mode || 'NORMAL'
  const inEclipse = data?.in_eclipse || false
  const payload = data?.payload || { image_buffer_used: 0, image_buffer_capacity: 64 }

  return (
    <div className="app">
      <header className="topbar">
        <div className="topbar-left">
          <span className="topbar-logo">Lattice</span>
          <div className="topbar-divider" />
          <span className="topbar-title">Ground Station C2</span>
          {data && <span className="sat-id">{data.satellite_id}</span>}
          {data && <span className={`topbar-badge mode-${powerMode.toLowerCase().replace('_', '-')}`}>{powerMode}</span>}
          {data && <span className={`topbar-badge ${inEclipse ? 'eclipse' : 'sunlit'}`}>{inEclipse ? 'ECLIPSE' : 'SUNLIT'}</span>}
        </div>
        <div className="connection-status">
          <span className={`status-dot ${connected ? 'connected' : ''}`} />
          <span style={{ color: connected ? 'var(--accent-green)' : 'var(--accent-red)' }}>
            {connected ? 'LINK ACTIVE' : 'NO LINK'}
          </span>
        </div>
      </header>

      <div className="main-grid">
        {/* Left: Satellite Status */}
        <div className="panel left-panel">
          <div className="panel-header">
            <span className="panel-label">Satellite Status</span>
            <span className={`panel-badge ${powerMode === 'SAFE' ? 'badge-critical' : powerMode === 'LOW_POWER' ? 'badge-warning' : ''}`}>{powerMode}</span>
          </div>
          <div className="panel-body">
            <div className="section-label">Power</div>
            <div className="metric-grid">
              <MetricCard
                label="Battery"
                value={battery.charge_percent.toFixed(1)}
                unit="%"
                colorClass={getBatteryColor(battery.charge_percent)}
                barValue={battery.charge_percent}
                barColor={battery.charge_percent < 20 ? 'var(--accent-red)' : battery.charge_percent < 40 ? 'var(--accent-amber)' : 'var(--accent-green)'}
              />
              <MetricCard
                label="Voltage"
                value={battery.voltage.toFixed(2)}
                unit="V"
              />
            </div>

            <div className="section-label">Navigation</div>
            <div className="metric-grid">
              <MetricCard label="Lat" value={geo.latitude_deg.toFixed(2)} unit="°" />
              <MetricCard label="Lon" value={geo.longitude_deg.toFixed(2)} unit="°" />
              <MetricCard label="Alt" value={geo.altitude_km.toFixed(1)} unit="km" />
              <MetricCard
                label="Img Buf"
                value={`${payload.image_buffer_used}/${payload.image_buffer_capacity}`}
                unit=""
                barValue={(payload.image_buffer_used / payload.image_buffer_capacity) * 100}
                barColor={payload.image_buffer_used > payload.image_buffer_capacity * 0.8 ? 'var(--accent-red)' : 'var(--accent-green)'}
              />
            </div>

            <div className="section-label">Thermal</div>
            <div className="metric-grid">
              <MetricCard
                label="CPU"
                value={temp.cpu_celsius.toFixed(1)}
                unit="°C"
                colorClass={temp.cpu_celsius > 70 ? 'critical' : temp.cpu_celsius > 55 ? 'warning' : ''}
                barValue={temp.cpu_celsius}
                barColor={getBarColor(temp.cpu_celsius)}
              />
              <MetricCard
                label="Battery"
                value={temp.battery_celsius.toFixed(1)}
                unit="°C"
                colorClass={temp.battery_celsius > 40 ? 'warning' : ''}
              />
              <MetricCard label="Panel" value={temp.solar_panel_celsius.toFixed(1)} unit="°C" colorClass={temp.solar_panel_celsius > 100 ? 'warning' : ''} />
              <MetricCard
                label="Uptime"
                value={formatUptime(system.uptime_seconds)}
                unit=""
              />
            </div>
          </div>
        </div>

        {/* Center: 3D Globe */}
        <div className="globe-panel">
          <Globe telemetry={data} passes={passes} />
          <div className="globe-overlay">
            <span className={`globe-badge ${inEclipse ? 'eclipse' : 'sunlit'}`}>
              {inEclipse ? 'ECLIPSE' : 'SUNLIT'}
            </span>
          </div>
        </div>

        {/* Right: Tabbed Panel (Events / Tasks / Passes) */}
        <div className="panel right-panel">
          <div className="panel-header">
            <div className="tab-bar">
              <button className={`tab-btn ${rightTab === 'events' ? 'active' : ''}`} onClick={() => setRightTab('events')}>Events</button>
              <button className={`tab-btn ${rightTab === 'tasks' ? 'active' : ''}`} onClick={() => setRightTab('tasks')}>Tasks</button>
              <button className={`tab-btn ${rightTab === 'passes' ? 'active' : ''}`} onClick={() => setRightTab('passes')}>Passes</button>
            </div>
            {rightTab === 'events' && (
              <span style={{ fontSize: 10, color: 'var(--text-dim)', fontFamily: "'JetBrains Mono', monospace" }}>
                {events.length}
              </span>
            )}
          </div>
          <div className="panel-body" ref={eventLogRef}>
            {rightTab === 'events' && (
              <div className="event-log">
                {events.map((e, i) => (
                  <div key={i} className="event-entry">
                    <span className="event-time">{e.time}</span>
                    <span className={`event-type ${e.type}`}>{e.type.toUpperCase()}</span>
                    <span className="event-msg">{e.msg}</span>
                  </div>
                ))}
                {events.length === 0 && (
                  <div style={{ color: 'var(--text-dim)', fontStyle: 'italic' }}>
                    Waiting for telemetry...
                  </div>
                )}
              </div>
            )}
            {rightTab === 'tasks' && <TaskPanel tasks={tasks} />}
            {rightTab === 'passes' && <PassTimeline passes={passes} />}
          </div>
        </div>

        {/* Bottom: Terminal (full width) */}
        <div className="panel terminal-panel">
          <div className="panel-header">
            <span className="panel-label">Ground Terminal</span>
          </div>
          <div className="panel-body" style={{ padding: 0 }}>
            <Terminal onCommand={sendCommand} telemetryData={data} />
          </div>
        </div>
      </div>

      {toast && <div className="toast">{toast}</div>}
    </div>
  )
}

export default App
