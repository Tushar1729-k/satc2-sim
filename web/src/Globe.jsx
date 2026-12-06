import { useEffect, useRef } from 'react'
import * as THREE from 'three'

const EARTH_RADIUS = 1
const SAT_SCALE = EARTH_RADIUS / 6371 // 1 unit = 6371 km

function latLonToVec3(latDeg, lonDeg, altKm) {
  const r = EARTH_RADIUS + altKm * SAT_SCALE
  const lat = (latDeg * Math.PI) / 180
  const lon = (lonDeg * Math.PI) / 180
  return new THREE.Vector3(
    r * Math.cos(lat) * Math.cos(lon),
    r * Math.sin(lat),
    r * Math.cos(lat) * Math.sin(lon)
  )
}

function createEarth() {
  const geo = new THREE.SphereGeometry(EARTH_RADIUS, 64, 64)

  const canvas = document.createElement('canvas')
  canvas.width = 1024
  canvas.height = 512
  const ctx = canvas.getContext('2d')

  // Ocean
  ctx.fillStyle = '#0a1628'
  ctx.fillRect(0, 0, 1024, 512)

  // Grid lines (latitude/longitude)
  ctx.strokeStyle = 'rgba(0, 229, 255, 0.12)'
  ctx.lineWidth = 0.5
  for (let lat = -80; lat <= 80; lat += 20) {
    const y = 256 - (lat / 90) * 256
    ctx.beginPath()
    ctx.moveTo(0, y)
    ctx.lineTo(1024, y)
    ctx.stroke()
  }
  for (let lon = -180; lon <= 180; lon += 30) {
    const x = ((lon + 180) / 360) * 1024
    ctx.beginPath()
    ctx.moveTo(x, 0)
    ctx.lineTo(x, 512)
    ctx.stroke()
  }

  // Simplified continents (rough outlines as filled regions)
  ctx.fillStyle = 'rgba(16, 185, 129, 0.15)'
  ctx.strokeStyle = 'rgba(16, 185, 129, 0.35)'
  ctx.lineWidth = 1

  const continents = [
    // North America
    [[170,100],[200,80],[240,85],[260,100],[270,130],[260,170],[240,190],[220,200],[200,195],[180,170],[170,140]],
    // South America
    [[220,210],[240,200],[260,210],[270,240],[275,280],[270,320],[255,350],[240,360],[225,340],[215,290],[210,250]],
    // Europe
    [[490,90],[520,80],[540,90],[550,100],[540,120],[520,130],[500,125],[490,110]],
    // Africa
    [[490,140],[520,130],[550,140],[570,170],[575,220],[570,270],[555,310],[530,330],[510,320],[495,280],[485,230],[480,180]],
    // Asia
    [[540,70],[580,55],[640,50],[700,55],[740,65],[760,80],[770,100],[760,130],[740,140],[700,140],[660,130],[620,120],[580,110],[550,100]],
    // Australia
    [[700,260],[740,250],[770,260],[780,280],[770,300],[740,310],[710,300],[700,280]],
  ]

  continents.forEach(pts => {
    ctx.beginPath()
    ctx.moveTo(pts[0][0], pts[0][1])
    pts.slice(1).forEach(([x, y]) => ctx.lineTo(x, y))
    ctx.closePath()
    ctx.fill()
    ctx.stroke()
  })

  const texture = new THREE.CanvasTexture(canvas)
  const mat = new THREE.MeshBasicMaterial({ map: texture })
  return new THREE.Mesh(geo, mat)
}

function createAtmosphere() {
  const geo = new THREE.SphereGeometry(EARTH_RADIUS * 1.015, 64, 64)
  const mat = new THREE.MeshBasicMaterial({
    color: 0x00e5ff,
    transparent: true,
    opacity: 0.04,
    side: THREE.BackSide,
  })
  return new THREE.Mesh(geo, mat)
}

function createSatellite() {
  const group = new THREE.Group()

  // Main body
  const body = new THREE.Mesh(
    new THREE.BoxGeometry(0.015, 0.008, 0.008),
    new THREE.MeshBasicMaterial({ color: 0xffffff })
  )
  group.add(body)

  // Solar panels
  const panelMat = new THREE.MeshBasicMaterial({ color: 0x3b82f6 })
  const leftPanel = new THREE.Mesh(new THREE.BoxGeometry(0.025, 0.001, 0.012), panelMat)
  leftPanel.position.set(-0.02, 0, 0)
  group.add(leftPanel)

  const rightPanel = new THREE.Mesh(new THREE.BoxGeometry(0.025, 0.001, 0.012), panelMat)
  rightPanel.position.set(0.02, 0, 0)
  group.add(rightPanel)

  // Glow dot
  const glow = new THREE.Mesh(
    new THREE.SphereGeometry(0.008, 8, 8),
    new THREE.MeshBasicMaterial({ color: 0x00e5ff, transparent: true, opacity: 0.5 })
  )
  group.add(glow)

  return group
}

function createOrbitTrail() {
  const MAX_POINTS = 300
  const geo = new THREE.BufferGeometry()
  const positions = new Float32Array(MAX_POINTS * 3)
  geo.setAttribute('position', new THREE.BufferAttribute(positions, 3))
  geo.setDrawRange(0, 0)

  const mat = new THREE.LineBasicMaterial({
    color: 0x00e5ff,
    transparent: true,
    opacity: 0.3,
  })

  const line = new THREE.Line(geo, mat)
  line.userData = { positions, count: 0, maxPoints: MAX_POINTS }
  return line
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
    container.appendChild(renderer.domElement)

    const earth = createEarth()
    scene.add(earth)
    scene.add(createAtmosphere())

    const satellite = createSatellite()
    scene.add(satellite)

    const orbitTrail = createOrbitTrail()
    scene.add(orbitTrail)

    const gsGroup = createGroundStations()
    scene.add(gsGroup)

    const passLine = createPassLine()
    scene.add(passLine)

    // Starfield
    const starGeo = new THREE.BufferGeometry()
    const starPositions = new Float32Array(600 * 3)
    for (let i = 0; i < 600; i++) {
      const theta = Math.random() * Math.PI * 2
      const phi = Math.acos(2 * Math.random() - 1)
      const r = 8 + Math.random() * 4
      starPositions[i * 3] = r * Math.sin(phi) * Math.cos(theta)
      starPositions[i * 3 + 1] = r * Math.sin(phi) * Math.sin(theta)
      starPositions[i * 3 + 2] = r * Math.cos(phi)
    }
    starGeo.setAttribute('position', new THREE.BufferAttribute(starPositions, 3))
    scene.add(new THREE.Points(starGeo, new THREE.PointsMaterial({ color: 0xffffff, size: 0.015, transparent: true, opacity: 0.6 })))

    sceneRef.current = { scene, camera, renderer, earth, satellite, orbitTrail, passLine, gsGroup }

    // Mouse drag rotation
    let isDragging = false
    let prevMouse = { x: 0, y: 0 }
    let rotY = 0
    let rotX = 0.3

    const onDown = (e) => { isDragging = true; prevMouse = { x: e.clientX, y: e.clientY } }
    const onUp = () => { isDragging = false }
    const onMove = (e) => {
      if (!isDragging) return
      const dx = e.clientX - prevMouse.x
      const dy = e.clientY - prevMouse.y
      rotY += dx * 0.005
      rotX = Math.max(-1.2, Math.min(1.2, rotX + dy * 0.005))
      prevMouse = { x: e.clientX, y: e.clientY }
    }
    const onWheel = (e) => {
      e.preventDefault()
      const z = camera.position.length()
      const newZ = Math.max(1.5, Math.min(5, z + e.deltaY * 0.002))
      camera.position.normalize().multiplyScalar(newZ)
    }

    container.addEventListener('mousedown', onDown)
    window.addEventListener('mouseup', onUp)
    window.addEventListener('mousemove', onMove)
    container.addEventListener('wheel', onWheel, { passive: false })

    let animId
    const animate = () => {
      animId = requestAnimationFrame(animate)

      // Slow auto-rotation
      if (!isDragging) rotY += 0.001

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

    const { satellite, orbitTrail } = sceneRef.current
    const geo = telemetry.geo_position
    if (!geo) return

    const pos = latLonToVec3(geo.latitude_deg, geo.longitude_deg, geo.altitude_km)
    satellite.position.copy(pos)
    satellite.lookAt(0, 0, 0)

    // Add to orbit trail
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
    const geo = telemetry.geo_position
    if (!geo) return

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

  return <div ref={containerRef} className="globe-container" />
}
