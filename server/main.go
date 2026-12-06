package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"google.golang.org/grpc"
	"nhooyr.io/websocket"

	pb "satc2-sim/proto"
)

type groundStation struct {
	pb.UnimplementedSatC2ServiceServer

	mu            sync.Mutex
	wsClients     map[*websocket.Conn]bool
	latestReport  *pb.TelemetryReport
	pendingCmds   []*pb.Command
	cmdCond       *sync.Cond
	cmdResponseCh map[string]chan *pb.CommandResponse
}

func newGroundStation() *groundStation {
	gs := &groundStation{
		wsClients:     make(map[*websocket.Conn]bool),
		cmdResponseCh: make(map[string]chan *pb.CommandResponse),
	}
	gs.cmdCond = sync.NewCond(&gs.mu)
	return gs
}

// --- Telemetry JSON for WebSocket broadcast ---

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

// --- gRPC: SatelliteLink (bidirectional) ---

func (g *groundStation) SatelliteLink(stream pb.SatC2Service_SatelliteLinkServer) error {
	satID := ""

	// Goroutine to send pending commands down to satellite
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

	// Receive telemetry from satellite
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

// --- gRPC: StreamTelemetry (for browser gRPC clients, not currently used) ---

func (g *groundStation) StreamTelemetry(req *pb.TelemetryRequest, stream pb.SatC2Service_StreamTelemetryServer) error {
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

// --- gRPC: SendCommand (HTTP → satellite) ---

func (g *groundStation) SendCommand(ctx context.Context, cmd *pb.Command) (*pb.CommandResponse, error) {
	log.Printf("command %s → satellite %s (queued for satellite link)", cmd.CommandId, cmd.SatelliteId)

	g.mu.Lock()
	g.pendingCmds = append(g.pendingCmds, cmd)
	g.cmdCond.Signal()
	g.mu.Unlock()

	// For now, return immediate ack. The satellite processes asynchronously.
	return &pb.CommandResponse{
		CommandId: cmd.CommandId,
		Success:   true,
	}, nil
}

// --- WebSocket ---

func (g *groundStation) broadcast(data []byte) {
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

func (g *groundStation) handleWebSocket(w http.ResponseWriter, r *http.Request) {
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

// --- HTTP command endpoint ---

func (g *groundStation) handleCommand(w http.ResponseWriter, r *http.Request) {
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

	cmdID := fmt.Sprintf("CMD-%d", time.Now().UnixMilli())
	pbCmd := &pb.Command{
		CommandId:   cmdID,
		SatelliteId: cmd.SatelliteID,
	}

	switch cmd.Type {
	case "capture_image":
		pbCmd.Payload = &pb.Command_CaptureImage{
			CaptureImage: &pb.CaptureImageCommand{
				CameraId:    cmd.CameraID,
				ResolutionX: cmd.ResX,
				ResolutionY: cmd.ResY,
			},
		}
	case "set_power_mode":
		var mode pb.PowerMode
		switch cmd.PowerMode {
		case "NORMAL":
			mode = pb.PowerMode_POWER_NORMAL
		case "LOW_POWER":
			mode = pb.PowerMode_POWER_LOW_POWER
		case "SAFE":
			mode = pb.PowerMode_POWER_SAFE
		}
		pbCmd.Payload = &pb.Command_SetPowerMode{
			SetPowerMode: &pb.SetPowerModeCommand{Mode: mode},
		}
	case "adjust_trajectory":
		pbCmd.Payload = &pb.Command_AdjustTrajectory{
			AdjustTrajectory: &pb.AdjustTrajectoryCommand{
				Delta: &pb.ThreeDCoordinate{X: cmd.DeltaX, Y: cmd.DeltaY, Z: cmd.DeltaZ},
			},
		}
	}

	log.Printf("UI command %s: type=%s satellite=%s", cmdID, cmd.Type, cmd.SatelliteID)

	// Queue for satellite link
	g.mu.Lock()
	g.pendingCmds = append(g.pendingCmds, pbCmd)
	g.cmdCond.Signal()
	g.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"command_id": cmdID,
		"success":    true,
	})
}

func main() {
	gs := newGroundStation()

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

	// HTTP server for UI
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", gs.handleWebSocket)
	mux.HandleFunc("/api/command", gs.handleCommand)

	fmt.Println("HTTP server listening on :8080")
	fmt.Println("Waiting for satellite to connect via SatelliteLink...")
	if err := http.ListenAndServe(":8080", mux); err != nil {
		log.Fatalf("HTTP serve error: %v", err)
	}
}
