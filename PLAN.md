# LSC2 Simulator — Build Plan

A solo-built satellite ground station C2 platform that models what
Anduril's Lattice for Space C2 (LSC2) team builds in production —
at a small, learnable scale.

## What is this?

Satellite Command and Control is the ground software platform that:
1. **Schedules** when to talk to each satellite (pass windows)
2. **Sends commands up** during those windows ("point camera here", "change orbit", "switch to low-power")
3. **Receives telemetry down** ("battery at 72%", "currently over Pacific", "image captured")
4. **Stores and displays** that data for operators
5. **Plans missions** and manages files

This simulator models all five, using the same tech stack as the real thing:
Go, gRPC/Protobuf, containers.

## What makes space C2 hard (vs. controlling a drone)

| Constraint | Why it matters | How we model it |
|---|---|---|
| **Pass windows** | LEO satellite is overhead for ~10 min every ~90 min. You can't talk whenever you want. | Simulated orbital mechanics → computed pass windows. Commands queue and drain during passes. |
| **Latency & bandwidth** | Signal round-trip + limited downlink bandwidth. Can't stream HD video in real time. | Simulated propagation delay. Rate-limited telemetry bursts during pass. |
| **Multiple ground stations** | A constellation of ground antennas, each with different visibility. Must broker which antenna talks to which sat. | 2-3 simulated ground stations with geographic positions. Antenna scheduler picks the best one per pass. |
| **Protocol stack** | Real sats use CCSDS framing, virtual channels, CFDP for file transfer. | Simplified protocol layer: frame → decode → route. Not CCSDS-compliant, but structurally similar. |

---

## Architecture

```
┌─────────────────────────────────────────────────────────────────┐
│                        React Web UI                             │
│  (Operator dashboard - 3D orbit view, telemetry, commands)      │
└──────────────────────────┬──────────────────────────────────────┘
                           │ WebSocket + REST
┌──────────────────────────▼──────────────────────────────────────┐
│                    Ground Station Server (Go)                   │
│                                                                 │
│  ┌──────────┐ ┌───────────┐ ┌──────────┐ ┌──────────────────┐   │
│  │ Telemetry│ │  Command  │ │ Antenna  │ │  Mission Planner │   │
│  │  Ingest  │ │  Router   │ │ Scheduler│ │  (pass windows)  │   │
│  └────▲─────┘ └─────┬─────┘ └────┬─────┘ └────────-┬────────┘   │
│       │             │            │                 │            │
│       │      gRPC   │            │                 │            │
└───────┼─────────────┼────────────┼─────────────────┼────────────┘
        │             │            │                 │
        │             ▼            ▼                 │
┌───────┴─────────────────────────────────────────────────────────┐
│                   Satellite Simulator (Go)                      │
│                                                                 │
│  ┌──────────┐ ┌───────────┐ ┌──────────┐ ┌──────────────────┐   │
│  │ Telemetry│ │  Command  │ │  Orbit   │ │    Subsystem     │   │
│  │ Generator│ │  Handler  │ │Propagator│ │   Simulation     │   │
│  └──────────┘ └───────────┘ └──────────┘ └──────────────────┘   │
└─────────────────────────────────────────────────────────────────┘
```

---

## Build Phases

### Phase 1: Foundation (DONE ✓)
What we already have:

- [x] Go module with gRPC/Protobuf
- [x] Proto definitions: TelemetryReport, Command (oneof), CommandResponse
- [x] Ground station server (gRPC + HTTP/WebSocket)
- [x] Satellite client (connects, receives telemetry, sends commands)
- [x] React web app scaffold (Vite, connected via WebSocket)
- [x] Basic telemetry streaming and command sending working end-to-end

### Phase 2: Realistic Satellite Simulation (DONE ✓)
**Goal:** The satellite should behave like a real one, not a random number generator.

- [x] **Orbit propagator** — Simple Keplerian orbit model. Given orbital elements (altitude, inclination, RAAN), compute satellite position over time. Output: lat/lon/alt every tick.
  - File: `satellite/orbit.go`
  - Use simplified two-body problem (no perturbations)
  - Satellite position changes every tick based on orbital period (~90 min for LEO)

- [x] **Subsystem state machine** — Battery, thermal, and payload systems with realistic state transitions.
  - File: `satellite/subsystems.go`
  - Battery: charges in sunlight, drains in eclipse. Charge rate depends on solar panel angle.
  - Thermal: heats in sunlight, cools in eclipse. CPU generates heat under load.
  - Payload (camera): can capture images, has a cooldown, stores to onboard buffer.
  - Power modes: NORMAL → LOW_POWER → SAFE. Each disables subsystems progressively.

- [x] **Command execution** — Commands actually change satellite state.
  - `CaptureImage` → stores image metadata in buffer, drains battery, generates heat
  - `SetPowerMode` → enables/disables subsystems, changes power draw
  - `AdjustTrajectory` → modifies orbital elements (delta-v maneuver)

- [x] **Bidirectional SatelliteLink gRPC stream** — Satellite pushes telemetry to ground, ground pushes commands to satellite. Replaces random data generation with realistic simulation data.

### Phase 3: Pass Windows & Antenna Scheduling
**Goal:** You can only talk to the satellite when it's overhead.

- [ ] **Pass window calculator** — Given satellite orbit and ground station position, compute visibility windows.
  - File: `server/passes.go`
  - Inputs: satellite orbital elements, ground station lat/lon, minimum elevation angle
  - Output: list of `PassWindow{start, end, maxElevation, groundStation}`
  - Use simple geometric horizon check (no terrain)

- [ ] **Ground station registry** — Define 2-3 ground stations at real locations.
  - Colorado Springs (Schriever SFB): 38.8°N, 104.5°W
  - Guam: 13.4°N, 144.8°E
  - Thule, Greenland: 76.5°N, 68.7°W
  - Each station has: location, antenna capabilities, current status

- [ ] **Antenna scheduler** — Assign satellites to ground stations for each pass.
  - File: `server/scheduler.go`
  - For each upcoming pass, pick the ground station with best elevation
  - Handle conflicts: two sats visible from same station at same time
  - Queue commands for next available pass if satellite is not currently visible

- [ ] **Command queuing** — Commands submitted outside a pass window queue up and drain during next pass.
  - Add `QUEUED`, `SENT`, `ACKNOWLEDGED` states to commands
  - UI shows command queue with estimated send time (next pass)

### Phase 4: Protocol Layer
**Goal:** Model the structure of real space-to-ground communication.

- [ ] **Frame layer** — Wrap telemetry/commands in frames with headers and checksums.
  - File: `proto/frames.go`
  - Frame structure: `[sync_word | version | length | channel_id | payload | crc16]`
  - Virtual channels: separate telemetry, commands, and file transfer
  - This models what CCSDS TC/TM framing does (without being CCSDS-compliant)

- [ ] **Simulated link** — Add bandwidth limits and propagation delay.
  - Uplink: 2 kbps (command channel) — commands are small
  - Downlink: 1 Mbps (telemetry + file transfer)
  - Propagation delay: based on satellite altitude (~2ms for LEO, but simulate 500ms for drama)
  - Telemetry arrives in bursts during pass, not as a constant stream

- [ ] **File transfer** — Satellite stores captured images, downloads them during passes.
  - Simplified CFDP-like protocol: segment file into chunks, send during pass, reassemble on ground
  - Handle incomplete transfers (pass ends mid-transfer, resume next pass)

### Phase 5: Operator Dashboard (React UI)
**Goal:** A proper C2 interface that an operator would actually use.

- [x] **3D orbit visualization** — Show satellite position on a globe or 2D ground track.
  - Three.js globe with procedural Earth (continents, lat/lon grid, atmosphere)
  - Satellite model (body + solar panels) tracks live position from telemetry
  - Orbit trail builds up over time
  - Ground station markers (Schriever, Guam, Thule) — ready for Phase 3
  - Mouse drag rotation, scroll zoom, starfield background

- [x] **Telemetry dashboard** — Real-time panels showing satellite health.
  - Satellite Status panel: battery, voltage, lat/lon/alt, thermal, uptime
  - Power mode and eclipse/sunlit badges in topbar
  - Image buffer usage indicator

- [x] **Command interface** — Send commands and see their lifecycle.
  - Shell-style operator terminal with command parser (capture, power, burn, status)
  - Tab completion, arrow-key command history
  - Quick command buttons as alternate tab
  - `status` command shows full satellite state snapshot

- [ ] **Pass timeline** — Visual timeline of upcoming pass windows.
  - Horizontal timeline showing when each ground station can see the satellite
  - Current time marker
  - Scheduled command sends overlaid on passes

- [x] **Event log** — Scrolling feed of all system events.
  - Telemetry received, commands sent/acknowledged, pass start/end, anomalies

### Phase 6: Multi-Satellite (Stretch)
- [ ] Run multiple satellite instances (SAT-001, SAT-002, SAT-003)
- [ ] Constellation view: see all sats on the globe simultaneously
- [ ] Ground station contention: scheduler must balance antenna time across sats
- [ ] Cross-satellite tasking: "get imagery of this location from whichever sat flies over first"

---

## Tech Stack

| Layer | Technology | Why |
|---|---|---|
| Satellite sim | Go | Matches JD. Fast, good for concurrent systems. |
| Ground server | Go + gRPC/Protobuf | Matches JD exactly. Proto API contracts. |
| Web UI | React + Three.js | 3D orbit viz. React for dashboard components. |
| Transport | WebSocket | Browser ↔ server real-time telemetry. |
| Build | Nix (stretch) | JD mentions Nix-based hermetic builds. |
| Deploy | Docker + k8s (stretch) | JD requires container/k8s experience. |

---

## Key JD Concepts Demonstrated

| JD Requirement | Where it shows up |
|---|---|
| "Command and telemetry" | Core telemetry streaming + command sending |
| "Mission and plan management" | Pass window planning, command scheduling |
| "Ground-station and antenna brokering" | Multi-station antenna scheduler |
| "Space-to-ground protocol stacks" | Frame layer with virtual channels |
| "File transfer" | Segmented image download during passes |
| "SITL simulation" | The entire satellite simulator IS a SITL |
| "Orbit propagation, maneuver planning" | Keplerian orbit model + trajectory commands |
| "gRPC/Protobuf services in Go" | Entire backend |
| "Proto API contracts" | satc2.proto with versioned messages |
| "Time systems" | UTC timestamps, orbital epoch handling |

---

## Immediate Next Steps

1. ~~**Phase 2 first** — Make the satellite realistic.~~ ✓ Done.
2. **Phase 3 next** — Pass windows are the core constraint that makes space C2 interesting.
   Without them, this is just "dashboard that shows numbers." Ground stations are already
   on the globe — wire up pass window calculation and command queuing.
3. ~~**Phase 5 in parallel** — Evolve the UI as new backend features land.~~ ✓ 3D globe,
   telemetry dashboard, operator terminal, and event log are live. Pass timeline remains.
4. **Virtual filesystem terminal** — Extend the operator terminal with Unix-style `ls`, `cd`,
   `cat` commands over a virtual satellite filesystem. Planned for next iteration.
