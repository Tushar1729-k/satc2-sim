import { useState, useEffect, useRef, useCallback } from 'react'
import './App.css'

function useTelemetry() {
  const [data, setData] = useState(null)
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
          setData(JSON.parse(e.data))
        } catch {}
      }
    }
    connect()
    return () => wsRef.current?.close()
  }, [])

  return { data, connected }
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

function CoordDisplay({ label, x, y, z }) {
  return (
    <div>
      <div className="metric-label" style={{ marginBottom: 8 }}>{label}</div>
      <div className="coord-grid">
        <div className="coord-item">
          <div className="coord-axis">X</div>
          <div className="coord-value">{x.toFixed(1)}</div>
        </div>
        <div className="coord-item">
          <div className="coord-axis">Y</div>
          <div className="coord-value">{y.toFixed(1)}</div>
        </div>
        <div className="coord-item">
          <div className="coord-axis">Z</div>
          <div className="coord-value">{z.toFixed(1)}</div>
        </div>
      </div>
    </div>
  )
}

function App() {
  const { data, connected } = useTelemetry()
  const [events, setEvents] = useState([])
  const [toast, setToast] = useState(null)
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
  const orbit = data?.orbit_position || { x: 0, y: 0, z: 0 }
  const pointing = data?.pointing || { x: 0, y: 0, z: 0 }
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
        {/* Battery & Power */}
        <div className="panel">
          <div className="panel-header">
            <span className="panel-label">Power System</span>
            <span className={`panel-badge ${powerMode === 'SAFE' ? 'badge-critical' : powerMode === 'LOW_POWER' ? 'badge-warning' : ''}`}>{powerMode}</span>
          </div>
          <div className="panel-body">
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
              <MetricCard
                label="Current"
                value={battery.current_amps.toFixed(2)}
                unit="A"
              />
              <MetricCard
                label="Solar Panel"
                value={temp.solar_panel_celsius.toFixed(1)}
                unit="°C"
                colorClass={temp.solar_panel_celsius > 100 ? 'warning' : ''}
              />
            </div>
          </div>
        </div>

        {/* Navigation & Thermal */}
        <div className="panel">
          <div className="panel-header">
            <span className="panel-label">Navigation & Thermal</span>
            <span className={`panel-badge ${inEclipse ? 'badge-critical' : ''}`}>{inEclipse ? 'ECLIPSE' : 'SUNLIT'}</span>
          </div>
          <div className="panel-body" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
            <div className="metric-grid">
              <MetricCard
                label="Latitude"
                value={geo.latitude_deg.toFixed(2)}
                unit="°"
              />
              <MetricCard
                label="Longitude"
                value={geo.longitude_deg.toFixed(2)}
                unit="°"
              />
              <MetricCard
                label="Altitude"
                value={geo.altitude_km.toFixed(1)}
                unit="km"
              />
              <MetricCard
                label="Img Buffer"
                value={`${payload.image_buffer_used}/${payload.image_buffer_capacity}`}
                unit=""
                barValue={(payload.image_buffer_used / payload.image_buffer_capacity) * 100}
                barColor={payload.image_buffer_used > payload.image_buffer_capacity * 0.8 ? 'var(--accent-red)' : 'var(--accent-green)'}
              />
            </div>
            <div className="metric-grid">
              <MetricCard
                label="CPU Temp"
                value={temp.cpu_celsius.toFixed(1)}
                unit="°C"
                colorClass={temp.cpu_celsius > 70 ? 'critical' : temp.cpu_celsius > 55 ? 'warning' : ''}
                barValue={temp.cpu_celsius}
                barColor={getBarColor(temp.cpu_celsius)}
              />
              <MetricCard
                label="Battery Temp"
                value={temp.battery_celsius.toFixed(1)}
                unit="°C"
                colorClass={temp.battery_celsius > 40 ? 'warning' : ''}
              />
            </div>
            <CoordDisplay label="ECI Position (km)" x={orbit.x} y={orbit.y} z={orbit.z} />
          </div>
        </div>

        {/* Commands */}
        <div className="panel command-panel">
          <div className="panel-header">
            <span className="panel-label">Commands</span>
          </div>
          <div className="panel-body">
            <div className="command-section">
              <div className="command-section-title">Payload</div>
              <button className="command-btn" onClick={() => sendCommand('capture_image', { camera_id: 'CAM-MAIN', resolution_x: 1920, resolution_y: 1080 })}>
                <div className="command-icon capture">📷</div>
                <div className="command-info">
                  <div className="command-name">Capture Image</div>
                  <div className="command-desc">CAM-MAIN · 1920x1080</div>
                </div>
              </button>
            </div>

            <div className="command-section">
              <div className="command-section-title">Power</div>
              <button className="command-btn" onClick={() => sendCommand('set_power_mode', { power_mode: 'NORMAL' })}>
                <div className="command-icon power">⚡</div>
                <div className="command-info">
                  <div className="command-name">Normal Mode</div>
                  <div className="command-desc">Full power operations</div>
                </div>
              </button>
              <button className="command-btn" onClick={() => sendCommand('set_power_mode', { power_mode: 'LOW_POWER' })}>
                <div className="command-icon power">🔋</div>
                <div className="command-info">
                  <div className="command-name">Low Power Mode</div>
                  <div className="command-desc">Reduce non-essential systems</div>
                </div>
              </button>
              <button className="command-btn" onClick={() => sendCommand('set_power_mode', { power_mode: 'SAFE' })}>
                <div className="command-icon power">🛡</div>
                <div className="command-info">
                  <div className="command-name">Safe Mode</div>
                  <div className="command-desc">Emergency minimal power</div>
                </div>
              </button>
            </div>

            <div className="command-section">
              <div className="command-section-title">Navigation</div>
              <button className="command-btn" onClick={() => sendCommand('adjust_trajectory', { delta_x: 0.5, delta_y: -0.3, delta_z: 0.1 })}>
                <div className="command-icon trajectory">🧭</div>
                <div className="command-info">
                  <div className="command-name">Adjust Trajectory</div>
                  <div className="command-desc">Δ(0.5, -0.3, 0.1) km</div>
                </div>
              </button>
            </div>
          </div>
        </div>

        {/* System + Event Log (bottom, spans 2 cols) */}
        <div className="panel system-panel">
          <div className="panel-header">
            <span className="panel-label">System & Event Log</span>
            <span style={{ fontSize: 11, color: 'var(--text-dim)', fontFamily: "'JetBrains Mono', monospace" }}>
              {events.length} events
            </span>
          </div>
          <div className="panel-body" style={{ display: 'flex', gap: 24 }}>
            <div style={{ flex: '0 0 240px' }}>
              <div className="metric-grid" style={{ gridTemplateColumns: '1fr' }}>
                <MetricCard
                  label="CPU Usage"
                  value={system.cpu_usage_percent.toFixed(1)}
                  unit="%"
                  barValue={system.cpu_usage_percent}
                  barColor={getBarColor(system.cpu_usage_percent)}
                />
                <MetricCard
                  label="Memory Usage"
                  value={system.mem_usage_percent.toFixed(1)}
                  unit="%"
                  barValue={system.mem_usage_percent}
                  barColor={getBarColor(system.mem_usage_percent)}
                />
                <MetricCard
                  label="Uptime"
                  value={formatUptime(system.uptime_seconds)}
                  unit=""
                />
              </div>
            </div>
            <div style={{ flex: 1, overflow: 'auto' }} ref={eventLogRef}>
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
            </div>
          </div>
        </div>
      </div>

      {toast && <div className="toast">{toast}</div>}
    </div>
  )
}

export default App
