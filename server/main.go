package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	Lattice "github.com/anduril/lattice-sdk-go/v5"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
	"nhooyr.io/websocket"

	pb "satc2-sim/proto"
)

type taskRecord struct {
	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	Action    string `json:"action"`
	Message   string `json:"message"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type groundServer struct {
	pb.UnimplementedSatC2ServiceServer

	mu        sync.Mutex
	wsClients map[*websocket.Conn]bool

	// Entity state keyed by entity ID
	entities map[string]*Lattice.Entity

	// Task lifecycle
	tasks        map[string]*taskRecord
	pendingTasks []*pb.LatticeTaskRequest
	taskCond     *sync.Cond

	// Legacy support
	latestReport  *pb.TelemetryReport
	pendingCmds   []*pb.Command
	cmdCond       *sync.Cond
	cmdResponseCh map[string]chan *pb.CommandResponse

	// Pass window state
	stations  *StationRegistry
	scheduler *Scheduler
}

func newGroundServer() *groundServer {
	gs := &groundServer{
		wsClients:     make(map[*websocket.Conn]bool),
		entities:      make(map[string]*Lattice.Entity),
		tasks:         make(map[string]*taskRecord),
		cmdResponseCh: make(map[string]chan *pb.CommandResponse),
	}
	gs.cmdCond = sync.NewCond(&gs.mu)
	gs.taskCond = sync.NewCond(&gs.mu)
	gs.stations = NewStationRegistry()
	gs.scheduler = NewScheduler(gs.stations)
	return gs
}

// --- Telemetry JSON for WebSocket broadcast (backward-compatible) ---

type telemetryJSON struct {
	SatelliteID string      `json:"satellite_id"`
	Battery     batteryJSON `json:"battery"`
	Temperature tempJSON    `json:"temperature"`
	Pointing    coordJSON   `json:"pointing"`
	Orbit       coordJSON   `json:"orbit_position"`
	System      sysstatJSON `json:"system"`
	Timestamp   string      `json:"timestamp"`
	Geo         geoJSON     `json:"geo_position"`
	PowerMode   string      `json:"power_mode"`
	InEclipse   bool        `json:"in_eclipse"`
	Payload     payloadJSON `json:"payload"`
}

type batteryJSON struct {
	ChargePercent float32 `json:"charge_percent"`
	Voltage       float64 `json:"voltage"`
	CurrentAmps   float64 `json:"current_amps"`
}

type tempJSON struct {
	SolarPanel float32 `json:"solar_panel_celsius"`
	Battery    float32 `json:"battery_celsius"`
	CPU        float32 `json:"cpu_celsius"`
}

type coordJSON struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

type sysstatJSON struct {
	CPUPercent float32 `json:"cpu_usage_percent"`
	MemPercent float32 `json:"mem_usage_percent"`
	Uptime     int64   `json:"uptime_seconds"`
}

type geoJSON struct {
	LatDeg float64 `json:"latitude_deg"`
	LonDeg float64 `json:"longitude_deg"`
	AltKm  float64 `json:"altitude_km"`
}

type payloadJSON struct {
	ImageBufferUsed int32 `json:"image_buffer_used"`
	ImageBufferCap  int32 `json:"image_buffer_capacity"`
}

func entityToJSON(entity *Lattice.Entity) telemetryJSON {
	t := telemetryJSON{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}

	if entity.EntityID != nil {
		t.SatelliteID = *entity.EntityID
	}

	// Extract power mode from Status.PlatformActivity
	if entity.Status != nil && entity.Status.PlatformActivity != nil {
		activity := *entity.Status.PlatformActivity
		// Strip " (ECLIPSE)" suffix if present
		activity = strings.TrimSuffix(activity, " (ECLIPSE)")
		t.PowerMode = activity
		t.InEclipse = strings.Contains(*entity.Status.PlatformActivity, "ECLIPSE")
	}

	// Extract position
	if entity.Location != nil && entity.Location.Position != nil {
		pos := entity.Location.Position
		if pos.LatitudeDegrees != nil {
			t.Geo.LatDeg = *pos.LatitudeDegrees
		}
		if pos.LongitudeDegrees != nil {
			t.Geo.LonDeg = *pos.LongitudeDegrees
		}
		if pos.AltitudeHaeMeters != nil {
			t.Geo.AltKm = *pos.AltitudeHaeMeters / 1000
		}
	}

	// Extract ECI from velocity (used as ECI proxy in our sim)
	if entity.Location != nil && entity.Location.VelocityEnu != nil {
		enu := entity.Location.VelocityEnu
		if enu.E != nil {
			t.Orbit.X = *enu.E
		}
		if enu.N != nil {
			t.Orbit.Y = *enu.N
		}
		if enu.U != nil {
			t.Orbit.Z = *enu.U
		}
	}

	// Extract battery from PowerState
	if entity.PowerState != nil {
		if bat, ok := entity.PowerState.SourceIDToState["battery"]; ok && bat.PowerLevel != nil {
			if bat.PowerLevel.PercentRemaining != nil {
				t.Battery.ChargePercent = float32(*bat.PowerLevel.PercentRemaining)
			}
			if bat.PowerLevel.Voltage != nil {
				t.Battery.Voltage = *bat.PowerLevel.Voltage
			}
			if bat.PowerLevel.CurrentAmps != nil {
				t.Battery.CurrentAmps = *bat.PowerLevel.CurrentAmps
			}
		}
	}

	// Extract thermal from Health.Components
	if entity.Health != nil {
		for _, comp := range entity.Health.Components {
			if comp.ID == nil || len(comp.Messages) == 0 || comp.Messages[0].Message == nil {
				continue
			}
			msg := *comp.Messages[0].Message
			var val float32
			switch *comp.ID {
			case "cpu":
				fmt.Sscanf(msg, "temp=%f", &val)
				t.Temperature.CPU = val
				// Also extract CPU usage
				var usage float32
				if n, _ := fmt.Sscanf(msg, "temp=%f°C usage=%f", &val, &usage); n == 2 {
					t.System.CPUPercent = usage
				}
			case "battery-thermal":
				fmt.Sscanf(msg, "temp=%f", &val)
				t.Temperature.Battery = val
			case "solar-panel":
				fmt.Sscanf(msg, "temp=%f", &val)
				t.Temperature.SolarPanel = val
			}
		}
	}

	// Extract sensor/payload info
	if entity.Sensors != nil {
		for _, sensor := range entity.Sensors.Sensors {
			if sensor.SensorDescription != nil {
				var used, cap int32
				if _, err := fmt.Sscanf(*sensor.SensorDescription, "buffer=%d/%d", &used, &cap); err == nil {
					t.Payload.ImageBufferUsed = used
					t.Payload.ImageBufferCap = cap
				}
			}
		}
	}

	t.Pointing = coordJSON{X: 0, Y: 0, Z: -1} // nadir pointing

	return t
}

// --- gRPC: LatticeLink (bidirectional) ---

func (g *groundServer) LatticeLink(stream pb.SatC2Service_LatticeLinkServer) error {
	satID := ""

	// Send pending tasks to satellite
	go func() {
		for {
			g.mu.Lock()
			for len(g.pendingTasks) == 0 {
				g.taskCond.Wait()
			}
			tasks := g.pendingTasks
			g.pendingTasks = nil
			g.mu.Unlock()

			for _, task := range tasks {
				if err := stream.Send(task); err != nil {
					log.Printf("error sending task to satellite: %v", err)
					return
				}
				log.Printf("→ sent task %s to satellite", task.TaskId)
			}
		}
	}()

	// Receive entity updates from satellite
	for {
		update, err := stream.Recv()
		if err == io.EOF {
			log.Printf("satellite %s disconnected (LatticeLink)", satID)
			return nil
		}
		if err != nil {
			log.Printf("LatticeLink recv error: %v", err)
			return err
		}

		satID = update.EntityId

		var entity Lattice.Entity
		if err := json.Unmarshal(update.EntityJson, &entity); err != nil {
			log.Printf("failed to unmarshal entity JSON: %v", err)
			continue
		}

		g.mu.Lock()
		g.entities[update.EntityId] = &entity
		g.mu.Unlock()

		// Convert to backward-compatible telemetry JSON for WebSocket
		tj := entityToJSON(&entity)
		data, _ := json.Marshal(tj)
		g.broadcast(data)

		// Recompute pass windows when satellite position updates
		if entity.Location != nil && entity.Location.Position != nil {
			pos := entity.Location.Position
			if pos.LatitudeDegrees != nil && pos.LongitudeDegrees != nil && pos.AltitudeHaeMeters != nil {
				g.scheduler.UpdateSatellitePosition(
					update.EntityId,
					*pos.LatitudeDegrees,
					*pos.LongitudeDegrees,
					*pos.AltitudeHaeMeters/1000,
				)
				passData := g.scheduler.GetPassScheduleJSON(update.EntityId)
				g.broadcast(passData)
			}
		}
	}
}

// --- gRPC: ReportTaskStatus ---

func (g *groundServer) ReportTaskStatus(_ context.Context, status *pb.LatticeTaskStatus) (*pb.LatticeTaskStatus, error) {
	log.Printf("task %s → %s: %s", status.TaskId, status.Status, status.Message)

	g.mu.Lock()
	if rec, ok := g.tasks[status.TaskId]; ok {
		rec.Status = status.Status
		rec.Message = status.Message
		rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	g.mu.Unlock()

	// Broadcast task status to WebSocket clients
	wsMsg, _ := json.Marshal(map[string]any{
		"type":    "task_status",
		"task_id": status.TaskId,
		"status":  status.Status,
		"message": status.Message,
	})
	g.broadcast(wsMsg)

	return status, nil
}

// --- gRPC: Legacy SatelliteLink (kept for backward compatibility) ---

func (g *groundServer) SatelliteLink(stream pb.SatC2Service_SatelliteLinkServer) error {
	satID := ""

	go func() {
		for {
			g.mu.Lock()
			for len(g.pendingCmds) == 0 {
				g.cmdCond.Wait()
			}
			cmds := g.pendingCmds
			g.pendingCmds = nil
			g.mu.Unlock()

			for _, cmd := range cmds {
				if err := stream.Send(cmd); err != nil {
					log.Printf("error sending command to satellite: %v", err)
					return
				}
				log.Printf("→ sent command %s to %s", cmd.CommandId, cmd.SatelliteId)
			}
		}
	}()

	for {
		report, err := stream.Recv()
		if err == io.EOF {
			log.Printf("satellite %s disconnected", satID)
			return nil
		}
		if err != nil {
			log.Printf("satellite link recv error: %v", err)
			return err
		}

		satID = report.SatelliteId
		g.mu.Lock()
		g.latestReport = report
		g.mu.Unlock()

		data, _ := json.Marshal(protoToJSON(report))
		g.broadcast(data)
	}
}

func protoToJSON(r *pb.TelemetryReport) telemetryJSON {
	t := telemetryJSON{
		SatelliteID: r.SatelliteId,
		Timestamp:   r.Timestamp.AsTime().UTC().Format(time.RFC3339),
		InEclipse:   r.InEclipse,
	}
	switch r.PowerMode {
	case pb.PowerMode_POWER_NORMAL:
		t.PowerMode = "NORMAL"
	case pb.PowerMode_POWER_LOW_POWER:
		t.PowerMode = "LOW_POWER"
	case pb.PowerMode_POWER_SAFE:
		t.PowerMode = "SAFE"
	}
	if r.Battery != nil {
		t.Battery = batteryJSON{r.Battery.ChargePercent, r.Battery.Voltage, r.Battery.CurrentAmps}
	}
	if r.Temperature != nil {
		t.Temperature = tempJSON{r.Temperature.SolarPanelCelsius, r.Temperature.BatteryCelsius, r.Temperature.CpuCelsius}
	}
	if r.Pointing != nil {
		t.Pointing = coordJSON{r.Pointing.X, r.Pointing.Y, r.Pointing.Z}
	}
	if r.OrbitPosition != nil {
		t.Orbit = coordJSON{r.OrbitPosition.X, r.OrbitPosition.Y, r.OrbitPosition.Z}
	}
	if r.System != nil {
		t.System = sysstatJSON{r.System.CpuUsagePercent, r.System.MemUsagePercent, r.System.UptimeSeconds}
	}
	if r.GeoPosition != nil {
		t.Geo = geoJSON{r.GeoPosition.LatitudeDeg, r.GeoPosition.LongitudeDeg, r.GeoPosition.AltitudeKm}
	}
	if r.Payload != nil {
		t.Payload = payloadJSON{r.Payload.ImageBufferUsed, r.Payload.ImageBufferCapacity}
	}
	return t
}

// --- gRPC: StreamTelemetry (legacy) ---

func (g *groundServer) StreamTelemetry(req *pb.TelemetryRequest, stream pb.SatC2Service_StreamTelemetryServer) error {
	log.Printf("telemetry subscriber connected for %s", req.SatelliteId)
	for {
		g.mu.Lock()
		report := g.latestReport
		g.mu.Unlock()

		if report != nil && report.SatelliteId == req.SatelliteId {
			if err := stream.Send(report); err != nil {
				return err
			}
		}
		time.Sleep(2 * time.Second)
	}
}

// --- gRPC: SendCommand (legacy) ---

func (g *groundServer) SendCommand(_ context.Context, cmd *pb.Command) (*pb.CommandResponse, error) {
	log.Printf("command %s → satellite %s (queued)", cmd.CommandId, cmd.SatelliteId)

	g.mu.Lock()
	g.pendingCmds = append(g.pendingCmds, cmd)
	g.cmdCond.Signal()
	g.mu.Unlock()

	return &pb.CommandResponse{
		CommandId: cmd.CommandId,
		Success:   true,
	}, nil
}

// --- WebSocket ---

func (g *groundServer) broadcast(data []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for conn := range g.wsClients {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := conn.Write(ctx, websocket.MessageText, data)
		cancel()
		if err != nil {
			conn.Close(websocket.StatusNormalClosure, "")
			delete(g.wsClients, conn)
		}
	}
}

func (g *groundServer) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		log.Printf("websocket accept error: %v", err)
		return
	}

	g.mu.Lock()
	g.wsClients[conn] = true
	g.mu.Unlock()
	log.Printf("browser connected via WebSocket (%d clients)", len(g.wsClients))

	for {
		_, _, err := conn.Read(context.Background())
		if err != nil {
			g.mu.Lock()
			delete(g.wsClients, conn)
			g.mu.Unlock()
			log.Printf("browser disconnected (%d clients)", len(g.wsClients))
			return
		}
	}
}

// --- HTTP command endpoint (now creates Lattice Tasks) ---

func (g *groundServer) handleCommand(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var cmd struct {
		Type        string  `json:"type"`
		SatelliteID string  `json:"satellite_id"`
		CameraID    string  `json:"camera_id,omitempty"`
		ResX        int32   `json:"resolution_x,omitempty"`
		ResY        int32   `json:"resolution_y,omitempty"`
		PowerMode   string  `json:"power_mode,omitempty"`
		DeltaX      float64 `json:"delta_x,omitempty"`
		DeltaY      float64 `json:"delta_y,omitempty"`
		DeltaZ      float64 `json:"delta_z,omitempty"`
	}

	if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	taskID := fmt.Sprintf("TASK-%d", time.Now().UnixMilli())
	now := time.Now().UTC()

	// Build Lattice Task
	var displayName string
	spec := make(map[string]any)

	switch cmd.Type {
	case "capture_image":
		displayName = "Capture Image"
		spec["camera_id"] = cmd.CameraID
		spec["resolution_x"] = cmd.ResX
		spec["resolution_y"] = cmd.ResY
	case "set_power_mode":
		displayName = "Set Power Mode"
		spec["power_mode"] = cmd.PowerMode
	case "adjust_trajectory":
		displayName = "Adjust Trajectory"
		spec["delta_x"] = cmd.DeltaX
		spec["delta_y"] = cmd.DeltaY
		spec["delta_z"] = cmd.DeltaZ
	}

	task := &Lattice.Task{
		DisplayName: Lattice.String(displayName),
		Description: Lattice.String(fmt.Sprintf("%s command for %s", displayName, cmd.SatelliteID)),
		Status: &Lattice.TaskStatus{
			Status: Lattice.TaskStatusStatusStatusCreated.Ptr(),
		},
		Version: &Lattice.TaskVersion{
			TaskID: Lattice.String(taskID),
		},
		CreateTime: Lattice.Time(now),
	}

	taskJSON, _ := json.Marshal(task)

	// Check pass window for delivery timing
	passInfo := g.scheduler.GetCurrentPassState(cmd.SatelliteID)

	taskReq := &pb.LatticeTaskRequest{
		TaskId:   taskID,
		Action:   "execute",
		TaskJson: taskJSON,
	}

	// Record task
	g.mu.Lock()
	g.tasks[taskID] = &taskRecord{
		TaskID:    taskID,
		Status:    "CREATED",
		Action:    cmd.Type,
		CreatedAt: now.Format(time.RFC3339),
		UpdatedAt: now.Format(time.RFC3339),
	}

	if passInfo.InPass {
		g.pendingTasks = append(g.pendingTasks, taskReq)
		g.taskCond.Signal()
		g.tasks[taskID].Status = "SENT"
	} else {
		g.tasks[taskID].Status = "QUEUED"
		g.tasks[taskID].Message = fmt.Sprintf("Next pass: %s in %s",
			passInfo.NextStation, passInfo.TimeToNext.Round(time.Second))
		// Queue for next pass
		go func() {
			if passInfo.TimeToNext > 0 {
				time.Sleep(passInfo.TimeToNext)
			}
			g.mu.Lock()
			g.pendingTasks = append(g.pendingTasks, taskReq)
			g.tasks[taskID].Status = "SENT"
			g.taskCond.Signal()
			g.mu.Unlock()
		}()
	}
	g.mu.Unlock()

	log.Printf("UI task %s: type=%s satellite=%s pass=%v", taskID, cmd.Type, cmd.SatelliteID, passInfo.InPass)

	// Broadcast task creation to WebSocket
	wsMsg, _ := json.Marshal(map[string]any{
		"type":    "task_status",
		"task_id": taskID,
		"status":  g.tasks[taskID].Status,
		"message": g.tasks[taskID].Message,
		"action":  cmd.Type,
	})
	g.broadcast(wsMsg)

	resp := map[string]any{
		"command_id": taskID,
		"task_id":    taskID,
		"success":    true,
		"status":     g.tasks[taskID].Status,
	}
	if !passInfo.InPass {
		resp["queued"] = true
		resp["next_pass"] = passInfo.NextStation
		resp["time_to_pass"] = passInfo.TimeToNext.Round(time.Second).String()
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// --- Publish ground station entities ---

func (g *groundServer) publishGroundStationEntities() {
	for _, gs := range g.stations.Stations {
		entity := buildGroundStationEntity(gs)
		g.mu.Lock()
		g.entities[gs.ID] = entity
		g.mu.Unlock()

		entityJSON, _ := json.Marshal(map[string]any{
			"type":   "entity",
			"entity": entity,
		})
		g.broadcast(entityJSON)
	}
}

func buildGroundStationEntity(gs GroundStation) *Lattice.Entity {
	now := time.Now().UTC()
	expiry := now.Add(5 * time.Minute)

	return &Lattice.Entity{
		EntityID:    Lattice.String(gs.ID),
		Description: Lattice.String(fmt.Sprintf("Ground station: %s", gs.Name)),
		IsLive:      Lattice.Bool(true),
		CreatedTime: Lattice.Time(now),
		ExpiryTime:  Lattice.Time(expiry),
		Aliases: &Lattice.Aliases{
			Name: Lattice.String(gs.Name),
		},
		Location: &Lattice.Location{
			Position: &Lattice.Position{
				LatitudeDegrees:   Lattice.Float64(gs.LatDeg),
				LongitudeDegrees:  Lattice.Float64(gs.LonDeg),
				AltitudeHaeMeters: Lattice.Float64(gs.AltMeters),
			},
		},
		Ontology: &Lattice.Ontology{
			PlatformType: Lattice.String("GROUND_STATION"),
		},
		MilView: &Lattice.MilView{
			Disposition: Lattice.MilViewDispositionDispositionFriendly.Ptr(),
			Environment: Lattice.MilViewEnvironmentEnvironmentLand.Ptr(),
		},
		Health: &Lattice.Health{
			ConnectionStatus: Lattice.HealthConnectionStatusConnectionStatusOnline.Ptr(),
		},
		Provenance: &Lattice.Provenance{
			IntegrationName:  Lattice.String("satc2-sim"),
			DataType:         Lattice.String("SIMULATED"),
			SourceUpdateTime: Lattice.Time(now),
		},
		Indicators: &Lattice.Indicators{
			Simulated: Lattice.Bool(true),
		},
	}
}

func main() {
	gs := newGroundServer()

	// gRPC server
	go func() {
		lis, err := net.Listen("tcp", ":50051")
		if err != nil {
			log.Fatalf("failed to listen on :50051: %v", err)
		}
		s := grpc.NewServer()
		pb.RegisterSatC2ServiceServer(s, gs)
		fmt.Println("gRPC server listening on :50051")
		if err := s.Serve(lis); err != nil {
			log.Fatalf("gRPC serve error: %v", err)
		}
	}()

	// Publish ground station entities on startup
	go func() {
		time.Sleep(500 * time.Millisecond)
		gs.publishGroundStationEntities()
		log.Println("published ground station entities")
	}()

	// HTTP server for UI
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", gs.handleWebSocket)
	mux.HandleFunc("/api/command", gs.handleCommand)
	mux.HandleFunc("/api/passes", func(w http.ResponseWriter, r *http.Request) {
		satID := r.URL.Query().Get("satellite_id")
		if satID == "" {
			satID = "SAT-001"
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(gs.scheduler.GetPassScheduleJSON(satID))
	})
	mux.HandleFunc("/api/tasks", func(w http.ResponseWriter, r *http.Request) {
		gs.mu.Lock()
		tasks := make([]*taskRecord, 0, len(gs.tasks))
		for _, t := range gs.tasks {
			tasks = append(tasks, t)
		}
		gs.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(tasks)
	})

	fmt.Println("HTTP server listening on :8080")
	fmt.Println("Waiting for satellite to connect via LatticeLink...")
	if err := http.ListenAndServe(":8080", mux); err != nil {
		log.Fatalf("HTTP serve error: %v", err)
	}
}

// Keep timestamppb import used
var _ = timestamppb.Now
