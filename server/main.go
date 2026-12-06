package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net"
	"net/http"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"
	"nhooyr.io/websocket"

	pb "satc2-sim/proto"
)

type groundStation struct {
	pb.UnimplementedSatC2ServiceServer
	mu      sync.Mutex
	clients map[*websocket.Conn]bool
}

func newGroundStation() *groundStation {
	return &groundStation{
		clients: make(map[*websocket.Conn]bool),
	}
}

type telemetryJSON struct {
	SatelliteID string  `json:"satellite_id"`
	Battery     battery `json:"battery"`
	Temperature temp    `json:"temperature"`
	Pointing    coord   `json:"pointing"`
	Orbit       coord   `json:"orbit_position"`
	System      sysstat `json:"system"`
	Timestamp   string  `json:"timestamp"`
}

type battery struct {
	ChargePercent float32 `json:"charge_percent"`
	Voltage       float64 `json:"voltage"`
	CurrentAmps   float64 `json:"current_amps"`
}

type temp struct {
	SolarPanel float32 `json:"solar_panel_celsius"`
	Battery    float32 `json:"battery_celsius"`
	CPU        float32 `json:"cpu_celsius"`
}

type coord struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

type sysstat struct {
	CPUPercent float32 `json:"cpu_usage_percent"`
	MemPercent float32 `json:"mem_usage_percent"`
	Uptime     int64   `json:"uptime_seconds"`
}

func (g *groundStation) generateTelemetry() telemetryJSON {
	return telemetryJSON{
		SatelliteID: "SAT-001",
		Battery: battery{
			ChargePercent: rand.Float32() * 100,
			Voltage:       12.0 + rand.Float64()*2,
			CurrentAmps:   rand.Float64() * 5,
		},
		Temperature: temp{
			SolarPanel: 50 + rand.Float32()*80,
			Battery:    20 + rand.Float32()*30,
			CPU:        40 + rand.Float32()*40,
		},
		Pointing: coord{
			X: rand.Float64()*360 - 180,
			Y: rand.Float64()*180 - 90,
			Z: 0,
		},
		Orbit: coord{
			X: rand.Float64() * 7000,
			Y: rand.Float64() * 7000,
			Z: rand.Float64() * 7000,
		},
		System: sysstat{
			CPUPercent: rand.Float32() * 100,
			MemPercent: rand.Float32() * 100,
			Uptime:     int64(rand.Intn(86400)),
		},
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
}

func (g *groundStation) StreamTelemetry(req *pb.TelemetryRequest, stream pb.SatC2Service_StreamTelemetryServer) error {
	log.Printf("satellite %s connected via gRPC, streaming telemetry", req.SatelliteId)

	for {
		report := &pb.TelemetryReport{
			SatelliteId: req.SatelliteId,
			Battery: &pb.Battery{
				ChargePercent: rand.Float32() * 100,
				Voltage:       12.0 + rand.Float64()*2,
				CurrentAmps:   rand.Float64() * 5,
			},
			Temperature: &pb.Temperature{
				SolarPanelCelsius: 50 + rand.Float32()*80,
				BatteryCelsius:    20 + rand.Float32()*30,
				CpuCelsius:        40 + rand.Float32()*40,
			},
			Pointing: &pb.ThreeDCoordinate{
				X: rand.Float64()*360 - 180,
				Y: rand.Float64()*180 - 90,
				Z: 0,
			},
			OrbitPosition: &pb.ThreeDCoordinate{
				X: rand.Float64() * 7000,
				Y: rand.Float64() * 7000,
				Z: rand.Float64() * 7000,
			},
			System: &pb.SystemStats{
				CpuUsagePercent: rand.Float32() * 100,
				MemUsagePercent: rand.Float32() * 100,
				UptimeSeconds:   int64(rand.Intn(86400)),
			},
			Timestamp: timestamppb.Now(),
		}

		if err := stream.Send(report); err != nil {
			return err
		}
		time.Sleep(2 * time.Second)
	}
}

func (g *groundStation) SendCommand(ctx context.Context, cmd *pb.Command) (*pb.CommandResponse, error) {
	log.Printf("command %s to satellite %s", cmd.CommandId, cmd.SatelliteId)

	switch p := cmd.Payload.(type) {
	case *pb.Command_CaptureImage:
		log.Printf("  -> capture image: camera=%s res=%dx%d", p.CaptureImage.CameraId, p.CaptureImage.ResolutionX, p.CaptureImage.ResolutionY)
	case *pb.Command_SetPowerMode:
		log.Printf("  -> set power mode: %s", p.SetPowerMode.Mode)
	case *pb.Command_AdjustTrajectory:
		log.Printf("  -> adjust trajectory: delta=(%.2f, %.2f, %.2f)", p.AdjustTrajectory.Delta.X, p.AdjustTrajectory.Delta.Y, p.AdjustTrajectory.Delta.Z)
	}

	return &pb.CommandResponse{
		CommandId: cmd.CommandId,
		Success:   true,
	}, nil
}

func (g *groundStation) broadcast(data []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for conn := range g.clients {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := conn.Write(ctx, websocket.MessageText, data)
		cancel()
		if err != nil {
			conn.Close(websocket.StatusNormalClosure, "")
			delete(g.clients, conn)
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
	g.clients[conn] = true
	g.mu.Unlock()
	log.Printf("browser connected via WebSocket (%d clients)", len(g.clients))

	for {
		_, _, err := conn.Read(context.Background())
		if err != nil {
			g.mu.Lock()
			delete(g.clients, conn)
			g.mu.Unlock()
			log.Printf("browser disconnected (%d clients)", len(g.clients))
			return
		}
	}
}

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
	log.Printf("UI command %s: type=%s satellite=%s", cmdID, cmd.Type, cmd.SatelliteID)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"command_id": cmdID,
		"success":    true,
	})
}

func (g *groundStation) startTelemetryBroadcast() {
	for {
		t := g.generateTelemetry()
		data, _ := json.Marshal(t)
		g.broadcast(data)
		time.Sleep(2 * time.Second)
	}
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

	// Telemetry broadcast to WebSocket clients
	go gs.startTelemetryBroadcast()

	// HTTP server for UI
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", gs.handleWebSocket)
	mux.HandleFunc("/api/command", gs.handleCommand)

	fmt.Println("HTTP server listening on :8080")
	if err := http.ListenAndServe(":8080", mux); err != nil {
		log.Fatalf("HTTP serve error: %v", err)
	}
}
