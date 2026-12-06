# Phase 3: Lattice SDK Integration + Infrastructure

## Goal
Three deliverables in this phase:

1. **Lattice SDK data model** — Replace custom protobuf telemetry types with
   Anduril's official Lattice SDK types (`Lattice.Entity`, `Lattice.Task`),
   keeping **gRPC as the transport** between satellite and ground server.
2. **Pass windows & antenna scheduling** — The core constraint that makes space C2
   hard: you can only talk to a satellite when it's overhead. Command queuing,
   ground station brokering, visibility windows.
3. **Containerization & Kubernetes** — Dockerfile for each binary, k8s manifests
   to run the full stack. Matches JD requirement: "deploy and run services in
   secure government cloud on containers/Kubernetes."

This mirrors how the real Lattice platform works internally: Lattice SDK types are
the data contract, gRPC/Protobuf is the wire protocol. The public REST SDK is a
convenience layer for external integrations — internally, Anduril services speak gRPC.

---

## What is Lattice (the 30-second version)

Lattice is Anduril's C2 platform. Three core APIs:

| API | What it does | Our use |
|-----|-------------|---------|
| **Entities** | Represents anything of significance (satellite, ground station, track). Push data in with `PublishEntity`, subscribe with `StreamEntityComponents`. | Satellite publishes itself as an Entity every tick. Ground station subscribes. |
| **Tasks** | Sequential commands to agents. Create → deliver → execute → complete/cancel. | Ground station creates Tasks. Satellite listens as Agent. |
| **Objects** | Distributed binary storage. | Captured images stored here (stretch goal). |

The SDK (`github.com/anduril/lattice-sdk-go/v5`) provides Go types in package
`Lattice` — `Entity`, `Task`, `MeanKeplerianElements`, `PowerState`, `Health`, etc.
We use these types as our **data model** and serialize them over our **gRPC streams**.

---

## Architecture: Before vs After

### Before (current)
```
Satellite ──gRPC SatelliteLink──→ Ground Server ──WebSocket──→ Browser
  (custom pb.TelemetryReport)       (custom pb.Command)
```

### After (Lattice types over gRPC)
```
Satellite ──gRPC EntityStream──→ Ground Server ──WebSocket──→ Browser
  (Lattice Entity JSON over         (Lattice Task JSON
   gRPC bidirectional stream)        over return stream)

Data model: Lattice SDK types (Entity, Task, MeanKeplerianElements, etc.)
Transport:  gRPC bidirectional streaming (as JD requires)
Encoding:   JSON-serialized Lattice SDK structs inside gRPC bytes/string fields
```

**Key design decision:** The Lattice SDK types are pure Go structs with JSON
serialization (not protobuf-generated). We can't directly use them as gRPC message
types. Instead, we:
1. Build `Lattice.Entity` structs in Go
2. JSON-marshal them into a `bytes` field in our gRPC proto messages
3. The ground server deserializes and fans out to WebSocket

This is the same pattern real integrations use — the SDK types define the schema,
the transport is separate.

---

## Data Model Mapping

### Satellite → Lattice Entity

Our current `pb.TelemetryReport` maps to a `Lattice.Entity` as follows:

| Current field | Lattice Entity component | SDK type | Notes |
|---|---|---|---|
| `SatelliteId` | `EntityID` | `*string` | Stable GUID, e.g. `"sat-001"` |
| — | `Aliases.Name` | `*string` | Human name: `"SAT-001"` |
| `GeoPosition` (lat/lon/alt) | `Location.Position` | `*Position` | `LatitudeDeg`, `LongitudeDeg`, `AltitudeHaeMeters` |
| `OrbitPosition` (ECI x/y/z) | `Location.VelocityEnu` | `*Enu` | Or use `Kinematics` for ECEF |
| Orbital elements (a,e,i,Ω,ω,M) | `Orbit.OrbitMeanElements.MeanKeplerianElements` | `*MeanKeplerianElements` | `SemiMajorAxisKm`, `Eccentricity`, `InclinationDeg`, `RaOfAscNodeDeg`, `ArgOfPericenterDeg`, `MeanAnomalyDeg`, `Epoch` |
| `Battery` | `PowerState.SourceIdToState["battery"]` | `*PowerSource` | `PowerLevel` (percentage), `PowerStatus`, `PowerType` |
| `Temperature` (cpu, battery, panel) | `Health.Components[]` | `[]*ComponentHealth` | One per thermal zone: `"cpu"`, `"battery"`, `"solar-panel"` |
| `System` (cpu%, mem%, uptime) | `Health.Components[]` | `[]*ComponentHealth` | Additional component entries |
| `PowerMode` | `Status` | `*Status` | Human-readable: `"NORMAL"`, `"LOW_POWER"`, `"SAFE"` |
| `InEclipse` | `Indicators` | `*Indicators` | Eclipse state in status text |
| `Payload` (buffer used/cap) | `Sensors.Sensors[]` | `[]*SensorState` | Camera sensor with operational state |
| — | `Provenance` | `*Provenance` | `IntegrationName: "satc2-sim"`, `DataType: "SIMULATED"`, `SourceUpdateTime: <now>` |
| — | `Ontology` | `*Ontology` | `PlatformType: "SATELLITE"` |
| — | `MilView` | `*MilView` | `Disposition: FRIENDLY`, `Environment: SPACE` |
| — | `Indicators.Simulated` | `*bool` | `true` — marks this as sim data |

### Ground Stations → Lattice Entities

Each ground station (Schriever, Guam, Thule) is also published as an Entity:
- `EntityID`: `"gs-schriever"`, `"gs-guam"`, `"gs-thule"`
- `Location.Position`: lat/lon of each station
- `Ontology.PlatformType`: `"GROUND_STATION"`
- `MilView`: `Disposition: FRIENDLY`, `Environment: LAND`
- `Health.ConnectionStatus`: `CONNECTION_STATUS_ONLINE`

### Commands → Lattice Tasks

| Current command | Lattice Task | Notes |
|---|---|---|
| `CaptureImage` | Task with `DisplayName: "Capture Image"` | Camera params in JSON specification |
| `SetPowerMode` | Task with `DisplayName: "Set Power Mode"` | Mode in specification |
| `AdjustTrajectory` | Task with `DisplayName: "Adjust Trajectory"` | Delta-v vector in specification |

Task lifecycle: `CREATED → DELIVERED → EXECUTING → DONE/FAILED/CANCELLED`

The satellite receives tasks via the gRPC return stream, executes them,
and sends status updates back.

---

## Implementation Plan

### Step 1: Update Proto Definitions
**File: `proto/satc2.proto`** (modify)

- [x] Add new messages that carry Lattice SDK types as JSON payloads:
  ```protobuf
  // Entity published by satellite, carrying Lattice SDK Entity as JSON
  message LatticeEntityUpdate {
    string entity_id = 1;
    bytes  entity_json = 2;  // JSON-serialized Lattice.Entity
    google.protobuf.Timestamp timestamp = 3;
  }

  // Task sent from ground to satellite, carrying Lattice SDK Task as JSON
  message LatticeTaskRequest {
    string task_id = 1;
    string action = 2;       // "execute", "cancel", "complete"
    bytes  task_json = 3;    // JSON-serialized Lattice.Task
  }

  // Task status update from satellite back to ground
  message LatticeTaskStatus {
    string task_id = 1;
    string status = 2;       // "EXECUTING", "DONE", "FAILED"
    string message = 3;
  }
  ```
- [x] Add new bidirectional RPC using Lattice types:
  ```protobuf
  // Satellite streams entity updates, ground streams task requests
  rpc LatticeLink(stream LatticeEntityUpdate) returns (stream LatticeTaskRequest);
  // Satellite reports task status
  rpc ReportTaskStatus(LatticeTaskStatus) returns (LatticeTaskStatus);
  ```
- [x] Keep old `SatelliteLink` RPC temporarily for backward compatibility
  - Remove once migration is verified working
  - Current definition at `proto/satc2.proto:110`

### Step 2: Entity Adapter Layer
**File: `satellite/entity.go`** (new)

- [x] Create function `BuildLatticeEntity(sat *Satellite) *Lattice.Entity`
  - Maps all current `Satellite` state → SDK `Entity` struct
  - Fills: `EntityID`, `Location`, `Orbit`, `PowerState`, `Health`, `Sensors`,
    `Provenance`, `Ontology`, `MilView`, `Indicators`, `Aliases`, `Status`
  - Sets `IsLive: true`, `ExpiryTime: now + 30s`
  - Sets `Provenance.SourceUpdateTime` to current tick time
  - Replaces `BuildTelemetry()` at `satellite/main.go:63-120`
- [x] Create function `SerializeEntity(entity *Lattice.Entity) ([]byte, error)`
  - JSON-marshals the entity for the gRPC `entity_json` field
- [x] Create function `BuildGroundStationEntity(name, id string, lat, lon float64) *Lattice.Entity`
  - Static entity for each ground station

### Step 3: Task Adapter Layer
**File: `satellite/tasks.go`** (new)

- [x] Create function `ParseTaskRequest(taskJSON []byte) (commandType string, params map[string]any, error)`
  - Deserializes `Lattice.Task` from JSON
  - Extracts command type from `Task.DisplayName` or specification `@type`
  - Returns parsed parameters for the command handler
- [x] Create function `HandleLatticeTask(sat *Satellite, taskReq *pb.LatticeTaskRequest) *pb.LatticeTaskStatus`
  - Parses the task → determines command type → calls existing `HandleCommand` logic
  - Returns task status (EXECUTING → DONE/FAILED)
  - Reuses command execution logic from `satellite/main.go:123-173`

### Step 4: Satellite Uses LatticeLink
**File: `satellite/main.go`** (modify)

- [x] Switch from `SatelliteLink` to `LatticeLink` stream
  - Each tick: build `Lattice.Entity` → JSON-serialize → send as `LatticeEntityUpdate`
  - Replaces `stream.Send(report)` at `satellite/main.go:204-206`
- [x] Update `receiveCommands()` to receive `LatticeTaskRequest` instead of `pb.Command`
  - Parse task → execute → send `ReportTaskStatus` back
  - Replaces `receiveCommands()` at `satellite/main.go:228-247`
- [x] Keep existing gRPC dial pattern — just change which RPC is called
  - `satellite/main.go:178-193` stays mostly the same

### Step 5: Ground Server Handles LatticeLink
**File: `server/main.go`** (modify)

- [x] Implement `LatticeLink` handler on ground server
  - Receive goroutine: deserialize `LatticeEntityUpdate.entity_json` → `Lattice.Entity`
  - Store latest entity state in memory (by entity ID)
  - Convert to WebSocket JSON and broadcast
  - Replaces `SatelliteLink()` at `server/main.go:131-175`
- [x] Implement `ReportTaskStatus` handler
  - Updates task lifecycle state in memory
  - Broadcasts status update to WebSocket clients
- [x] Update command endpoint to create Lattice Tasks
  - `POST /api/command` → builds `Lattice.TaskCreation` → JSON-serializes →
    queues as `LatticeTaskRequest` on the return stream
  - Replaces `handleCommand()` at `server/main.go:256-328`
- [x] Publish ground station entities on startup
  - Schriever, Guam, Thule via `BuildGroundStationEntity()`
  - Sent to WebSocket clients as entity events

### Step 6: WebSocket JSON Update
**File: `server/main.go`** (modify)

- [x] Replace `protoToJSON()` with `entityToJSON(entity *Lattice.Entity) telemetryJSON`
  - Extract `Location.Position` → `geo_position`
  - Extract `PowerState.SourceIdToState["battery"]` → `battery`
  - Extract `Health.Components` → `temperature`
  - Extract `Orbit.OrbitMeanElements.MeanKeplerianElements` → orbital data
  - Extract `Status` → `power_mode`
  - Replaces `protoToJSON()` at `server/main.go:91-127`
- [x] Keep WebSocket JSON format **backward-compatible** with the React UI
  - Frontend needs zero changes initially
  - Same field names: `geo_position`, `battery`, `temperature`, `power_mode`, etc.
- [x] Add new WebSocket message type for task status updates
  - `{"type": "task_status", "task_id": "...", "status": "EXECUTING", ...}`

### Step 7: Task Lifecycle in UI
**File: `web/src/App.jsx`** (modify)

- [x] Add task status tracking to terminal commands
  - When user types `capture`, UI sends command → gets task ID back
  - Listen for `task_status` WebSocket messages
  - Show lifecycle in terminal: `CREATED → EXECUTING → DONE`
- [x] Add task ID and status to event log entries

### Step 8: Ground Station Entities on Globe
**File: `web/src/Globe.jsx`** (modify)

- [x] Ground stations come from entity stream, not hardcoded
  - Filter entities by ontology platform type
  - Currently hardcoded at `Globe.jsx:142-147`

---

## What We Keep

- **gRPC transport** — bidirectional streaming between satellite and ground (JD requirement)
- **Orbit propagator** (`satellite/orbit.go`) — feeds `MeanKeplerianElements`
- **Subsystem state machines** (`satellite/subsystems.go`) — feeds `Health`/`PowerState`
- **React UI** (`web/`) — backward-compatible WebSocket JSON
- **3D Globe** (`web/src/Globe.jsx`) — ground stations become entity-driven

## What Changes

- **Data model**: custom `pb.TelemetryReport` → `Lattice.Entity` (SDK types)
- **Command model**: custom `pb.Command` → `Lattice.Task` with lifecycle
- **Proto messages**: new `LatticeEntityUpdate`, `LatticeTaskRequest`, `LatticeTaskStatus`
- **gRPC RPC**: new `LatticeLink` (replaces `SatelliteLink`), new `ReportTaskStatus`
- **Ground stations**: promoted from UI decorations to first-class entities

## What Gets Removed (after migration verified)

- `pb.TelemetryReport` and all sub-messages (`Battery`, `Temperature`, etc.)
- `pb.Command` and all command messages
- `SatelliteLink` RPC
- `protoToJSON()` and its helper structs

---

## Why This Matters for the Anduril Role

| JD Requirement | How we demonstrate it |
|---|---|
| "gRPC/Protobuf services in Go" | Lattice SDK types serialized over gRPC bidirectional streams |
| "Proto API contracts" | New proto messages wrapping Lattice Entity/Task JSON |
| "Command and telemetry" | Entity publishing (telemetry) + Task lifecycle (commands) |
| "Orbit propagation" | `MeanKeplerianElements` following CCSDS 502.0-B-3 standard |
| "SITL simulation" | Satellite sim as a Lattice integration publishing entities |
| "Lattice SDK" | Direct use of `github.com/anduril/lattice-sdk-go/v5` types |

The key talking point in an interview: "The public SDK uses REST for convenience,
but internally Lattice services communicate via gRPC. My simulator models the
internal architecture — Lattice data types flowing over gRPC streams — not the
external SDK client pattern."

---

---

## Part B: Pass Windows & Antenna Scheduling

### Why this matters
Without pass windows, the sim is "dashboard that shows numbers." Pass windows
are the core constraint that makes space C2 interesting — and it's explicitly
called out in the JD: "ground-station and antenna brokering."

A LEO satellite at 550km is overhead a ground station for ~10 minutes every
~90 minutes. You can't talk whenever you want. Commands queue up and drain
during passes. This changes everything about how the UI and operator workflow
function.

### Step 9: Pass Window Calculator
**File: `server/passes.go`** (new)

- [x] Implement `ComputePassWindows(satOrbit, stationPos, minElevDeg, timeRange) []PassWindow`
  - Inputs: satellite orbital elements, ground station lat/lon, minimum elevation
    angle (default 5°), time window to compute over (next 24h)
  - Output: list of `PassWindow{Start, End, MaxElevation, GroundStationID}`
  - Algorithm: step through time at ~30s intervals, compute satellite position
    relative to ground station, check elevation angle above horizon
  - Elevation angle: `el = arctan((alt - R_earth) / slant_range)` (simplified)
    or use proper geodetic calculation with station lat/lon vs sub-satellite point
  - Accuracy target: within ~1 minute of real pass times (good enough for sim)

### Step 10: Ground Station Registry
**File: `server/stations.go`** (new)

- [x] Define ground station data structure:
  ```go
  type GroundStation struct {
      ID          string  // "gs-schriever"
      Name        string  // "Schriever SFB"
      LatDeg      float64
      LonDeg      float64
      AltMeters   float64
      MinElevDeg  float64 // minimum elevation for contact (default 5°)
      AntennaCount int    // how many sats it can talk to simultaneously
  }
  ```
- [x] Register three stations (same as globe markers):
  - Schriever SFB: 38.8°N, 104.5°W
  - Guam: 13.4°N, 144.8°E
  - Thule, Greenland: 76.5°N, 68.7°W
- [x] Each station published as a `Lattice.Entity` (from Step 2)
- [x] Expose pass schedule via WebSocket:
  - On satellite entity update, recompute upcoming passes
  - Send `{"type": "pass_schedule", "passes": [...]}` to browser

### Step 11: Antenna Scheduler
**File: `server/scheduler.go`** (new)

- [x] Implement `ScheduleAntenna(passes []PassWindow, stations []GroundStation) []ScheduledPass`
  - For each upcoming pass, pick the ground station with best max elevation
  - Handle conflicts: two sats visible from same station at same time
    (pick higher elevation, defer the other)
  - Output: which station talks to which sat during which window
- [x] Integrate with command queuing:
  - Commands submitted outside a pass window → state: `QUEUED`
  - When pass starts → drain queued commands → state: `SENT`
  - Satellite acknowledges → state: `ACKNOWLEDGED`
  - This maps to Lattice Task `DeliveryConstraints.DeliverAfter` (next pass start)

### Step 12: Command Queuing with Pass Awareness
**File: `server/main.go`** (modify)

- [x] Update `handleCommand()` to check if satellite is currently in a pass window
  - If yes: send immediately via gRPC stream
  - If no: queue with estimated send time (next pass start)
  - Return queue position and estimated send time to UI
- [x] Add pass-aware task delivery:
  - `LatticeTaskRequest` gets `delivery_window` field
  - Satellite receives tasks only during active passes

### Step 13: Pass Timeline in UI
**File: `web/src/App.jsx`** (modify)

- [x] Add pass timeline component (vertical list in Passes tab):
  - Shows next 6 hours of pass windows for each ground station
  - Current time marker (vertical line)
  - Color-coded: green = active pass, yellow = upcoming, gray = no contact
  - Scheduled command sends overlaid on passes
- [x] Update terminal to show pass-aware feedback:
  - `> capture` during pass → "Sent via Schriever (pass active)"
  - `> capture` outside pass → "Queued. Next pass: Guam in 23min"
- [x] Show "LINK ACTIVE" / "NO CONTACT" based on pass state
  - Currently always shows "LINK ACTIVE" — should reflect actual visibility

---

## Part C: Containerization & Kubernetes

### Why this matters
JD requires: "deploy and run services in secure government cloud on containers/Kubernetes."
This is table stakes for the role, and it's low effort to add.

### Step 14: Dockerfiles
**File: `Dockerfile.satellite`** (new)
**File: `Dockerfile.server`** (new)

- [x] Multi-stage builds for each binary:
  ```dockerfile
  # Build stage
  FROM golang:1.27-alpine AS builder
  WORKDIR /app
  COPY go.mod go.sum ./
  RUN go mod download
  COPY . .
  RUN CGO_ENABLED=0 go build -o /satellite ./satellite/

  # Runtime stage
  FROM alpine:3.21
  COPY --from=builder /satellite /satellite
  ENTRYPOINT ["/satellite"]
  ```
- [x] Separate Dockerfile for server binary (same pattern)
- [x] Dockerfile for web (nginx + Vite build)
- [x] `.dockerignore` to exclude `web/node_modules`, `.git`, etc.

### Step 15: Docker Compose (local dev)
**File: `docker-compose.yml`** (new)

- [x] Three services: satellite, server, web
  ```yaml
  services:
    server:
      build: { dockerfile: Dockerfile.server }
      ports: ["8080:8080", "50051:50051"]
    satellite:
      build: { dockerfile: Dockerfile.satellite }
      depends_on: [server]
      environment:
        GROUND_SERVER: "server:50051"
    web:
      build: { context: web }
      ports: ["5173:5173"]
      depends_on: [server]
  ```
- [x] Single `docker compose up` runs the full stack

### Step 16: Kubernetes Manifests
**File: `deploy/k8s/`** (new directory)

- [x] `deploy/k8s/server.yaml` — Deployment + Service for ground server
  - 1 replica, ports 8080 (HTTP) and 50051 (gRPC)
  - Resource limits, liveness/readiness probes
- [x] `deploy/k8s/satellite.yaml` — Deployment for satellite sim
  - 1 replica, connects to server service
  - Environment variable for ground server address
- [x] `deploy/k8s/web.yaml` — Deployment + Service for web UI
  - Or serve static build from server (production pattern)
- [x] `deploy/k8s/namespace.yaml` — Namespace definition
- [x] `deploy/k8s/kustomization.yaml` — Kustomize for environment overlays
- [x] README section on deploying to a local cluster (minikube / kind)

### Step 17: CI Pipeline
**File: `.github/workflows/ci.yml`** (new)

- [x] On push/PR:
  - `go build ./...`
  - `go test ./...`
  - `go vet ./...`
  - Docker build (verify images build successfully)
- [x] Optional: push images to GitHub Container Registry on main merge

---

## Execution Order

### Part A: Lattice SDK Integration
1. ~~Understand SDK~~ ✓ (Socratic session + source reading)
2. [x] Update `proto/satc2.proto` with new messages and RPC
3. [x] `satellite/entity.go` — the adapter is the foundation
4. [x] `satellite/tasks.go` — task parsing and execution
5. [x] Wire satellite `main.go` to use `LatticeLink`
6. [x] Wire server `main.go` to handle `LatticeLink` + task routing
7. [x] Update WebSocket JSON conversion (`entityToJSON`)
8. [x] UI task lifecycle display
9. [x] Ground stations as entities on globe
10. [x] Remove old proto messages and `SatelliteLink` RPC

### Part B: Pass Windows & Scheduling
11. [x] `server/passes.go` — pass window calculator
12. [x] `server/stations.go` — ground station registry
13. [x] `server/scheduler.go` — antenna scheduler
14. [x] Command queuing with pass awareness
15. [x] Pass timeline UI component

### Part C: Containerization
16. [x] Dockerfiles (satellite + server + web)
17. [x] `docker-compose.yml`
18. [x] Kubernetes manifests (`deploy/k8s/`)
19. [x] GitHub Actions CI pipeline

### JD Coverage After Phase 3

| JD Requirement | Status |
|---|---|
| Go backend services | ✅ |
| gRPC/Protobuf | ✅ |
| Proto API contracts | ✅ |
| Command and telemetry | ✅ |
| Lattice SDK | ✅ |
| Orbit propagation, satellite state | ✅ |
| SITL simulation | ✅ |
| Ground-station & antenna brokering | ✅ |
| Mission and plan management | ✅ (pass scheduling) |
| Containers / Kubernetes | ✅ |
| CI/CD | ✅ |
| ECI/ECEF/ENU coordinate frames | ✅ |
| Time systems (UTC) | ✅ (partial) |
| CCSDS / protocol stacks | ⬜ Phase 4 |
| File transfer (CFDP-like) | ⬜ Phase 4 |
| Nix-based builds | ⬜ Stretch |
| Observability / metrics | ⬜ Stretch |

---

## UI Improvements (Next Session)

### Globe Earth Rendering — HIGH PRIORITY

The current globe uses crude hand-drawn canvas polygons for continents. It looks
amateurish compared to real Lattice which uses realistic dark satellite imagery
with actual coastlines, country/region borders, and geographic labels.

**Current (bad):**
- Canvas-drawn blobs for continents (`Globe.jsx:53-66` — `createEarth()`)
- Flat green-tinted polygons with no detail
- No country borders, no coastlines, no labels
- No terminator line (day/night boundary)

**Target (match Lattice):**
- Dark satellite imagery texture (NASA Blue Marble night or similar)
- Visible coastlines with subtle border lines
- Geographic labels (ocean names, major landmasses) — optional
- Atmospheric glow at the horizon edge (terminator/limb)
- Proper day/night shading with sun position

**Implementation approach:**
- [x] Replace canvas-drawn continents with improved high-res procedural texture
  - 2048x1024 canvas (up from 1024x512) with refined continent polygons
  - Enhanced grid lines (fine 10° + major equator/tropics/prime meridian)
  - Coastline glow effect and darker ocean gradient
- [x] Add atmospheric limb glow (brighter edge halo like Lattice screenshot)
  - Custom Fresnel ShaderMaterial with additive blending on BackSide sphere
- [x] Add terminator line (day/night boundary)
  - Sun position computed from real UTC time (declination + hour angle)
  - DirectionalLight tracks sun, MeshStandardMaterial responds to lighting
  - Dark side visible via emissive + ambient; lit side bright from sun
- [x] Orbit tracks should be color-coded (red=hostile, cyan=friendly like Lattice)
- [x] Entity labels on the globe (station names, satellite ID near markers)

### Globe Interaction & Camera — HIGH PRIORITY

**Current (bad):**
- Earth auto-rotates constantly — annoying, can't study a region
- No way to track the satellite (camera doesn't follow it)
- No sun/lighting — no day/night on the earth surface

**Target:**
- [x] Remove auto-rotate as default. Two camera modes:
  1. **Track satellite** — camera smoothly lerps to keep satellite centered
  2. **Free look** — user drags to rotate, earth stays where you put it.
     Auto-rotate removed entirely.
- [x] Sun visualization and day/night shading:
  - Sun direction computed from UTC time (declination + hour angle)
  - `THREE.DirectionalLight` positioned at sun, updated each frame
  - Earth uses `MeshStandardMaterial` with ACES filmic tone mapping
  - Dark side dim via emissive + ambient light; lit side bright from sun
  - Terminator visible as the natural shadow edge
- [x] Camera mode toggle in the globe overlay (top-left):
  - `[TRACK]` / `[FREE]` button styled as Lattice badge
  - When tracking, smooth lerp camera to keep satellite centered
