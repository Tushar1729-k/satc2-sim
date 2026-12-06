import { useState, useEffect, useRef } from 'react'
import * as THREE from 'three'
import { LAND_POLYGONS } from './land_polygons'
import { ADMIN1_LINES } from './admin1_lines'

const EARTH_RADIUS = 1
const SAT_SCALE = EARTH_RADIUS / 6371

function latLonToVec3(latDeg, lonDeg, altKm) {
  const r = EARTH_RADIUS + altKm * SAT_SCALE
  const lat = (latDeg * Math.PI) / 180
  const lon = (lonDeg * Math.PI) / 180
  return new THREE.Vector3(
    r * Math.cos(lat) * Math.cos(lon),
    r * Math.sin(lat),
    -r * Math.cos(lat) * Math.sin(lon)
  )
}

function getSunPosition() {
  const now = new Date()
  const start = new Date(now.getFullYear(), 0, 0)
  const dayOfYear = Math.floor((now - start) / 86400000)
  const decDeg = -23.44 * Math.cos((2 * Math.PI / 365) * (dayOfYear + 10))
  const hours = now.getUTCHours() + now.getUTCMinutes() / 60 + now.getUTCSeconds() / 3600
  const sunLonDeg = -(hours - 12) * 15
  const lat = (decDeg * Math.PI) / 180
  const lon = (sunLonDeg * Math.PI) / 180
  const r = 10
  return new THREE.Vector3(
    r * Math.cos(lat) * Math.cos(lon),
    r * Math.sin(lat),
    -r * Math.cos(lat) * Math.sin(lon)
  )
}

function lonLatToPixel(lon, lat, w, h) {
  return [((lon + 180) / 360) * w, ((90 - lat) / 180) * h]
}

function drawPolygon(ctx, ring, w, h) {
  const [sx, sy] = lonLatToPixel(ring[0][0], ring[0][1], w, h)
  ctx.moveTo(sx, sy)
  for (let i = 1; i < ring.length; i++) {
    const [x, y] = lonLatToPixel(ring[i][0], ring[i][1], w, h)
    ctx.lineTo(x, y)
  }
  ctx.closePath()
}

function drawLine(ctx, coords, w, h) {
  const [sx, sy] = lonLatToPixel(coords[0][0], coords[0][1], w, h)
  ctx.moveTo(sx, sy)
  for (let i = 1; i < coords.length; i++) {
    const [x, y] = lonLatToPixel(coords[i][0], coords[i][1], w, h)
    ctx.lineTo(x, y)
  }
}

function createEarth(onReady) {
  const geo = new THREE.SphereGeometry(EARTH_RADIUS, 64, 64)
  const W = 2048, H = 1024

  const mat = new THREE.MeshStandardMaterial({
    roughness: 0.85,
    metalness: 0.05,
    emissive: new THREE.Color(0x112244),
    emissiveIntensity: 0.8,
  })
  const mesh = new THREE.Mesh(geo, mat)

  const img = new Image()
  img.crossOrigin = 'anonymous'
  img.onload = () => {
    const canvas = document.createElement('canvas')
    canvas.width = W
    canvas.height = H
    const ctx = canvas.getContext('2d')

    // Draw NASA Blue Marble texture, darkened
    ctx.drawImage(img, 0, 0, W, H)
    ctx.fillStyle = 'rgba(0, 8, 20, 0.55)'
    ctx.fillRect(0, 0, W, H)

    // Fine grid overlay
    ctx.strokeStyle = 'rgba(0, 229, 255, 0.05)'
    ctx.lineWidth = 0.5
    for (let lat = -80; lat <= 80; lat += 10) {
      const y = ((90 - lat) / 180) * H
      ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(W, y); ctx.stroke()
    }
    for (let lon = -180; lon <= 180; lon += 15) {
      const x = ((lon + 180) / 360) * W
      ctx.beginPath(); ctx.moveTo(x, 0); ctx.lineTo(x, H); ctx.stroke()
    }

    // Major grid (equator, tropics, prime meridian)
    ctx.strokeStyle = 'rgba(0, 229, 255, 0.1)'
    ctx.lineWidth = 1
    ;[0, 23.44, -23.44].forEach(lat => {
      const y = ((90 - lat) / 180) * H
      ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(W, y); ctx.stroke()
    })
    ctx.beginPath(); ctx.moveTo(W / 2, 0); ctx.lineTo(W / 2, H); ctx.stroke()

    // Coastline glow
    ctx.strokeStyle = 'rgba(0, 229, 255, 0.08)'
    ctx.lineWidth = 4
    LAND_POLYGONS.forEach(ring => {
      ctx.beginPath()
      drawPolygon(ctx, ring, W, H)
      ctx.stroke()
    })

    // Coastline stroke
    ctx.strokeStyle = 'rgba(0, 229, 255, 0.25)'
    ctx.lineWidth = 1
    LAND_POLYGONS.forEach(ring => {
      ctx.beginPath()
      drawPolygon(ctx, ring, W, H)
      ctx.stroke()
    })

    // State/province boundaries
    ctx.strokeStyle = 'rgba(0, 229, 255, 0.15)'
    ctx.lineWidth = 0.6
    ADMIN1_LINES.forEach(line => {
      ctx.beginPath()
      drawLine(ctx, line, W, H)
      ctx.stroke()
    })

    const texture = new THREE.CanvasTexture(canvas)
    mat.map = texture
    mat.needsUpdate = true
    if (onReady) onReady()
  }
  img.src = '/earth_texture.jpg'

  return mesh
}

function createSunSprite() {
  const canvas = document.createElement('canvas')
  canvas.width = 64
  canvas.height = 64
  const ctx = canvas.getContext('2d')
  const grad = ctx.createRadialGradient(32, 32, 0, 32, 32, 32)
  grad.addColorStop(0, 'rgba(255, 250, 220, 1)')
  grad.addColorStop(0.15, 'rgba(255, 240, 180, 0.8)')
  grad.addColorStop(0.4, 'rgba(255, 200, 100, 0.3)')
  grad.addColorStop(1, 'rgba(255, 200, 100, 0)')
  ctx.fillStyle = grad
  ctx.fillRect(0, 0, 64, 64)

  const texture = new THREE.CanvasTexture(canvas)
  const mat = new THREE.SpriteMaterial({ map: texture, transparent: true, blending: THREE.AdditiveBlending })
  const sprite = new THREE.Sprite(mat)
  sprite.scale.set(0.4, 0.4, 1)
  return sprite
}

function createAtmosphereGlow() {
  const geo = new THREE.SphereGeometry(EARTH_RADIUS * 1.025, 64, 64)
  const mat = new THREE.ShaderMaterial({
    vertexShader: `
      varying vec3 vNormal;
      varying vec3 vPosition;
      void main() {
        vNormal = normalize(normalMatrix * normal);
        vPosition = (modelViewMatrix * vec4(position, 1.0)).xyz;
        gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
      }
    `,
    fragmentShader: `
      varying vec3 vNormal;
      varying vec3 vPosition;
      void main() {
        vec3 viewDir = normalize(-vPosition);
        float rim = 1.0 - abs(dot(viewDir, vNormal));
        float intensity = pow(rim, 3.0);
        vec3 color = mix(vec3(0.0, 0.4, 0.8), vec3(0.0, 0.9, 1.0), rim);
        gl_FragColor = vec4(color, intensity * 0.5);
      }
    `,
    transparent: true,
    side: THREE.BackSide,
    depthWrite: false,
    blending: THREE.AdditiveBlending,
  })
  return new THREE.Mesh(geo, mat)
}

function createSatellite() {
  const group = new THREE.Group()

  const body = new THREE.Mesh(
    new THREE.BoxGeometry(0.015, 0.008, 0.008),
    new THREE.MeshBasicMaterial({ color: 0xffffff })
  )
  group.add(body)

  const panelMat = new THREE.MeshBasicMaterial({ color: 0x3b82f6 })
  const leftPanel = new THREE.Mesh(new THREE.BoxGeometry(0.025, 0.001, 0.012), panelMat)
  leftPanel.position.set(-0.02, 0, 0)
  group.add(leftPanel)

  const rightPanel = new THREE.Mesh(new THREE.BoxGeometry(0.025, 0.001, 0.012), panelMat)
  rightPanel.position.set(0.02, 0, 0)
  group.add(rightPanel)

  const glow = new THREE.Mesh(
    new THREE.SphereGeometry(0.008, 8, 8),
    new THREE.MeshBasicMaterial({ color: 0x00e5ff, transparent: true, opacity: 0.5 })
  )
  group.add(glow)

  return group
}

function createOrbitTrail(color = 0x00e5ff, opacity = 0.3) {
  const MAX_POINTS = 300
  const geo = new THREE.BufferGeometry()
  const positions = new Float32Array(MAX_POINTS * 3)
  geo.setAttribute('position', new THREE.BufferAttribute(positions, 3))
  geo.setDrawRange(0, 0)

  const mat = new THREE.LineBasicMaterial({ color, transparent: true, opacity })

  const line = new THREE.Line(geo, mat)
  line.userData = { positions, count: 0, maxPoints: MAX_POINTS }
  return line
}

function createTextSprite(text, { color = '#00e5ff', fontSize = 48, fontWeight = '600' } = {}) {
  const canvas = document.createElement('canvas')
  const ctx = canvas.getContext('2d')
  ctx.font = `${fontWeight} ${fontSize}px JetBrains Mono, monospace`
  const metrics = ctx.measureText(text)
  const w = Math.ceil(metrics.width) + 16
  const h = fontSize + 16
  canvas.width = w
  canvas.height = h
  ctx.font = `${fontWeight} ${fontSize}px JetBrains Mono, monospace`
  ctx.fillStyle = color
  ctx.textBaseline = 'middle'
  ctx.fillText(text, 8, h / 2)

  const texture = new THREE.CanvasTexture(canvas)
  texture.minFilter = THREE.LinearFilter
  const mat = new THREE.SpriteMaterial({ map: texture, transparent: true, depthTest: false })
  const sprite = new THREE.Sprite(mat)
  const aspect = w / h
  sprite.scale.set(0.12 * aspect, 0.12, 1)
  sprite.userData.labelText = text
  return sprite
}

const DEFAULT_STATIONS = [
  { name: 'Schriever', lat: 38.8, lon: -104.5 },
  { name: 'Guam', lat: 13.4, lon: 144.8 },
  { name: 'Thule', lat: 76.5, lon: -68.7 },
]

function createGroundStations(stations) {
  const list = stations || DEFAULT_STATIONS

  const group = new THREE.Group()
  list.forEach(s => {
    const pos = latLonToVec3(s.lat, s.lon, 0)
    const dot = new THREE.Mesh(
      new THREE.SphereGeometry(0.006, 8, 8),
      new THREE.MeshBasicMaterial({ color: 0xf59e0b })
    )
    dot.position.copy(pos)
    group.add(dot)

    const ring = new THREE.Mesh(
      new THREE.RingGeometry(0.008, 0.012, 16),
      new THREE.MeshBasicMaterial({ color: 0xf59e0b, transparent: true, opacity: 0.3, side: THREE.DoubleSide })
    )
    ring.position.copy(pos)
    ring.lookAt(0, 0, 0)
    group.add(ring)

    const label = createTextSprite(s.name, { color: '#f59e0b', fontSize: 36 })
    const up = pos.clone().normalize()
    label.position.copy(pos).add(up.multiplyScalar(0.04))
    group.add(label)
  })
  return group
}

function createPassLine() {
  const geo = new THREE.BufferGeometry()
  const positions = new Float32Array(2 * 3)
  geo.setAttribute('position', new THREE.BufferAttribute(positions, 3))
  const mat = new THREE.LineBasicMaterial({
    color: 0x10b981,
    transparent: true,
    opacity: 0.6,
  })
  const line = new THREE.Line(geo, mat)
  line.visible = false
  return line
}

export default function Globe({ telemetry, passes }) {
  const containerRef = useRef(null)
  const sceneRef = useRef(null)
  const [cameraMode, setCameraMode] = useState('free')
  const cameraModeRef = useRef('free')

  useEffect(() => { cameraModeRef.current = cameraMode }, [cameraMode])

  useEffect(() => {
    const container = containerRef.current
    if (!container) return

    const width = container.clientWidth
    const height = container.clientHeight

    const scene = new THREE.Scene()
    const camera = new THREE.PerspectiveCamera(45, width / height, 0.01, 100)
    camera.position.set(0, 0.8, 2.8)
    camera.lookAt(0, 0, 0)

    const renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true })
    renderer.setSize(width, height)
    renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
    renderer.setClearColor(0x000000, 0)
    renderer.toneMapping = THREE.ACESFilmicToneMapping
    renderer.toneMappingExposure = 2.0
    container.appendChild(renderer.domElement)

    // Lighting — sun + dim ambient for dark side
    const ambientLight = new THREE.AmbientLight(0x6688cc, 4.0)
    scene.add(ambientLight)

    const sunLight = new THREE.DirectionalLight(0xfff5e0, 6.0)
    sunLight.position.copy(getSunPosition())
    scene.add(sunLight)

    const earth = createEarth()
    scene.add(earth)
    scene.add(createAtmosphereGlow())

    const satellite = createSatellite()
    scene.add(satellite)

    const satLabel = createTextSprite('SAT-001', { color: '#00e5ff', fontSize: 36, fontWeight: '700' })
    satLabel.visible = false
    scene.add(satLabel)

    const orbitTrail = createOrbitTrail(0x00e5ff, 0.4)
    scene.add(orbitTrail)

    const gsGroup = createGroundStations()
    scene.add(gsGroup)

    const passLine = createPassLine()
    scene.add(passLine)

    // Sun direction sprite
    const sunSprite = createSunSprite()
    sunSprite.position.copy(getSunPosition()).normalize().multiplyScalar(3.5)
    scene.add(sunSprite)

    // Starfield
    const starGeo = new THREE.BufferGeometry()
    const starPositions = new Float32Array(800 * 3)
    for (let i = 0; i < 800; i++) {
      const theta = Math.random() * Math.PI * 2
      const phi = Math.acos(2 * Math.random() - 1)
      const r = 8 + Math.random() * 4
      starPositions[i * 3] = r * Math.sin(phi) * Math.cos(theta)
      starPositions[i * 3 + 1] = r * Math.sin(phi) * Math.sin(theta)
      starPositions[i * 3 + 2] = r * Math.cos(phi)
    }
    starGeo.setAttribute('position', new THREE.BufferAttribute(starPositions, 3))
    scene.add(new THREE.Points(starGeo, new THREE.PointsMaterial({
      color: 0xffffff, size: 0.012, transparent: true, opacity: 0.5,
    })))

    sceneRef.current = { scene, camera, renderer, earth, satellite, satLabel, orbitTrail, passLine, gsGroup, sunLight, sunSprite }

    // Mouse drag rotation
    let isDragging = false
    let prevMouse = { x: 0, y: 0 }
    let rotY = 0
    let rotX = 0.3

    const onDown = (e) => { isDragging = true; prevMouse = { x: e.clientX, y: e.clientY } }
    const onUp = () => { isDragging = false }
    const onMove = (e) => {
      if (!isDragging) return
      rotY += (e.clientX - prevMouse.x) * 0.005
      rotX = Math.max(-1.2, Math.min(1.2, rotX + (e.clientY - prevMouse.y) * 0.005))
      prevMouse = { x: e.clientX, y: e.clientY }
    }
    const onWheel = (e) => {
      e.preventDefault()
      const z = camera.position.length()
      camera.position.normalize().multiplyScalar(Math.max(1.5, Math.min(5, z + e.deltaY * 0.002)))
    }

    container.addEventListener('mousedown', onDown)
    window.addEventListener('mouseup', onUp)
    window.addEventListener('mousemove', onMove)
    container.addEventListener('wheel', onWheel, { passive: false })

    let animId
    const animate = () => {
      animId = requestAnimationFrame(animate)

      // Update sun position each frame
      const sunPos = getSunPosition()
      sunLight.position.copy(sunPos)
      sunSprite.position.copy(sunPos).normalize().multiplyScalar(3.5)

      // Track mode: smoothly follow satellite
      if (cameraModeRef.current === 'track' && satellite.position.length() > 0.01) {
        const sp = satellite.position
        const targetY = Math.atan2(sp.x, sp.z)
        const targetX = Math.asin(Math.max(-1, Math.min(1, sp.y / sp.length())))
        rotY += (targetY - rotY) * 0.03
        rotX += (targetX - rotX) * 0.03
      }
      // No auto-rotate in free mode

      const dist = camera.position.length()
      camera.position.set(
        dist * Math.cos(rotX) * Math.sin(rotY),
        dist * Math.sin(rotX),
        dist * Math.cos(rotX) * Math.cos(rotY)
      )
      camera.lookAt(0, 0, 0)

      renderer.render(scene, camera)
    }
    animate()

    const onResize = () => {
      const w = container.clientWidth
      const h = container.clientHeight
      camera.aspect = w / h
      camera.updateProjectionMatrix()
      renderer.setSize(w, h)
    }
    window.addEventListener('resize', onResize)

    return () => {
      cancelAnimationFrame(animId)
      container.removeEventListener('mousedown', onDown)
      window.removeEventListener('mouseup', onUp)
      window.removeEventListener('mousemove', onMove)
      container.removeEventListener('wheel', onWheel)
      window.removeEventListener('resize', onResize)
      renderer.dispose()
      container.removeChild(renderer.domElement)
    }
  }, [])

  // Update satellite position from telemetry
  useEffect(() => {
    if (!sceneRef.current || !telemetry) return

    const { satellite, satLabel, orbitTrail } = sceneRef.current
    const geo = telemetry.geo_position
    if (!geo) return

    const pos = latLonToVec3(geo.latitude_deg, geo.longitude_deg, geo.altitude_km)
    satellite.position.copy(pos)
    satellite.lookAt(0, 0, 0)

    const up = pos.clone().normalize()
    satLabel.position.copy(pos).add(up.multiplyScalar(0.03))
    satLabel.visible = true

    const trail = orbitTrail.userData
    const posAttr = orbitTrail.geometry.getAttribute('position')
    const idx = trail.count % trail.maxPoints
    posAttr.array[idx * 3] = pos.x
    posAttr.array[idx * 3 + 1] = pos.y
    posAttr.array[idx * 3 + 2] = pos.z
    trail.count++
    posAttr.needsUpdate = true
    orbitTrail.geometry.setDrawRange(0, Math.min(trail.count, trail.maxPoints))
  }, [telemetry])

  // Update pass line when in an active pass
  useEffect(() => {
    if (!sceneRef.current || !passes || !telemetry) return

    const { passLine, satellite } = sceneRef.current
    if (!telemetry.geo_position) return

    if (passes.in_pass && passes.active_station) {
      const station = DEFAULT_STATIONS.find(s => passes.active_station.includes(s.name))
      if (station) {
        const gsPos = latLonToVec3(station.lat, station.lon, 0)
        const satPos = satellite.position
        const posAttr = passLine.geometry.getAttribute('position')
        posAttr.array[0] = gsPos.x
        posAttr.array[1] = gsPos.y
        posAttr.array[2] = gsPos.z
        posAttr.array[3] = satPos.x
        posAttr.array[4] = satPos.y
        posAttr.array[5] = satPos.z
        posAttr.needsUpdate = true
        passLine.visible = true
      }
    } else {
      passLine.visible = false
    }
  }, [passes, telemetry])

  return (
    <>
      <div ref={containerRef} className="globe-container" />
      <button
        className="globe-mode-btn"
        onClick={() => setCameraMode(m => m === 'free' ? 'track' : 'free')}
      >
        {cameraMode === 'track' ? 'TRACK' : 'FREE'}
      </button>
    </>
  )
}
