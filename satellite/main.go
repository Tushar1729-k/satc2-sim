package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "satc2-sim/proto"
)

const (
	satelliteID = "SAT-001"
	tickRate    = 2 * time.Second
	// Simulation runs at 10x real time: 1 real second = 10 sim seconds.
	timeAccel = 10.0
)

// Satellite ties together the orbit propagator, subsystems, and gRPC connection.
type Satellite struct {
	ID         string
	Orbit      *OrbitPropagator
	Subsystems *Subsystems

	mu         sync.Mutex
	lastECI    ECIPosition
	lastGeo    GeoPosition
	inEclipse  bool
}

func NewSatellite(id string, altKm, incDeg float64) *Satellite {
	elements := DefaultLEOElements(altKm, incDeg)
	return &Satellite{
		ID:         id,
		Orbit:      NewOrbitPropagator(elements),
		Subsystems: NewSubsystems(),
	}
}

// Tick advances the simulation by one step.
func (sat *Satellite) Tick() {
	dt := tickRate.Seconds() * timeAccel

	eci, geo := sat.Orbit.Tick(dt)
	eclipse := sat.Orbit.InEclipse(eci)

	sat.mu.Lock()
	sat.lastECI = eci
	sat.lastGeo = geo
	sat.inEclipse = eclipse
	sat.mu.Unlock()

	sat.Subsystems.Tick(dt, eclipse)
}

// BuildTelemetry creates a protobuf TelemetryReport from current state.
func (sat *Satellite) BuildTelemetry() *pb.TelemetryReport {
	sat.mu.Lock()
	eci := sat.lastECI
	geo := sat.lastGeo
	eclipse := sat.inEclipse
	sat.mu.Unlock()

	snap := sat.Subsystems.Snapshot()

	var protoMode pb.PowerMode
	switch snap.PowerMode {
	case PowerNormal:
		protoMode = pb.PowerMode_POWER_NORMAL
	case PowerLowPower:
		protoMode = pb.PowerMode_POWER_LOW_POWER
	case PowerSafe:
		protoMode = pb.PowerMode_POWER_SAFE
	}

	return &pb.TelemetryReport{
		SatelliteId: sat.ID,
		Battery: &pb.Battery{
			ChargePercent: float32(snap.BatteryChargePct),
			Voltage:       snap.BatteryVoltage,
			CurrentAmps:   (100 - snap.BatteryChargePct) * 0.05, // derived
		},
		Temperature: &pb.Temperature{
			SolarPanelCelsius: float32(snap.SolarPanelTemp),
			BatteryCelsius:    float32(snap.BatteryTemp),
			CpuCelsius:        float32(snap.CPUTemp),
		},
		OrbitPosition: &pb.ThreeDCoordinate{
			X: eci.X,
			Y: eci.Y,
			Z: eci.Z,
		},
		GeoPosition: &pb.GeoPosition{
			LatitudeDeg:  geo.LatDeg,
			LongitudeDeg: geo.LonDeg,
			AltitudeKm:   geo.AltKm,
		},
		Pointing: &pb.ThreeDCoordinate{
			X: 0, Y: 0, Z: -1, // nadir pointing
		},
		System: &pb.SystemStats{
			CpuUsagePercent: float32(snap.CPUUsagePct),
			MemUsagePercent: float32(snap.MemUsagePct),
			UptimeSeconds:   snap.UptimeSec,
		},
		PowerMode: protoMode,
		InEclipse: eclipse,
		Payload: &pb.PayloadStatus{
			ImageBufferUsed:     int32(snap.ImageBufferUsed),
			ImageBufferCapacity: int32(snap.ImageBufferCap),
		},
		Timestamp: timestamppb.Now(),
	}
}

// HandleCommand processes a command and mutates satellite state.
func (sat *Satellite) HandleCommand(cmd *pb.Command) *pb.CommandResponse {
	resp := &pb.CommandResponse{CommandId: cmd.CommandId, Success: true}

	switch p := cmd.Payload.(type) {
	case *pb.Command_CaptureImage:
		img, err := sat.Subsystems.CaptureImage(
			p.CaptureImage.CameraId,
			p.CaptureImage.ResolutionX,
			p.CaptureImage.ResolutionY,
		)
		if err != nil {
			resp.Success = false
			resp.ErrorMessage = err.Error()
			log.Printf("[%s] capture_image FAILED: %v", sat.ID, err)
		} else {
			log.Printf("[%s] captured image: camera=%s size=%dKB buffer=%d/%d",
				sat.ID, img.CameraID, img.SizeKB,
				len(sat.Subsystems.ImageBuffer), sat.Subsystems.BufferCapacity)
		}

	case *pb.Command_SetPowerMode:
		var mode PowerMode
		switch p.SetPowerMode.Mode {
		case pb.PowerMode_POWER_NORMAL:
			mode = PowerNormal
		case pb.PowerMode_POWER_LOW_POWER:
			mode = PowerLowPower
		case pb.PowerMode_POWER_SAFE:
			mode = PowerSafe
		}
		if err := sat.Subsystems.SetPowerMode(mode); err != nil {
			resp.Success = false
			resp.ErrorMessage = err.Error()
			log.Printf("[%s] set_power_mode FAILED: %v", sat.ID, err)
		} else {
			log.Printf("[%s] power mode → %s", sat.ID, mode)
		}

	case *pb.Command_AdjustTrajectory:
		d := p.AdjustTrajectory.Delta
		sat.Orbit.ApplyDeltaV(d.X, d.Y, d.Z)
		log.Printf("[%s] trajectory adjusted: Δv=(%.3f, %.3f, %.3f) km/s → new period=%.1fs",
			sat.ID, d.X, d.Y, d.Z, sat.Orbit.Period)

	default:
		resp.Success = false
		resp.ErrorMessage = "unknown command type"
	}

	return resp
}

func main() {
	sat := NewSatellite(satelliteID, 550, 51.6) // ISS-like orbit

	groundAddr := "localhost:50051"
	if env := os.Getenv("GROUND_SERVER"); env != "" {
		groundAddr = env
	}

	conn, err := grpc.Dial(groundAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("failed to connect: %v", err)
	}
	defer conn.Close()

	client := pb.NewSatC2ServiceClient(conn)

	log.Printf("[%s] satellite simulator started (alt=550km, inc=51.6°, period=%.0fs, accel=%gx)",
		sat.ID, sat.Orbit.Period, timeAccel)

	// Open bidirectional LatticeLink
	stream, err := client.LatticeLink(context.Background())
	if err != nil {
		log.Fatalf("failed to open LatticeLink: %v", err)
	}

	// Receive tasks from ground in background
	go receiveTasks(stream, sat, client)

	// Main simulation loop: tick + push entity updates
	ticker := time.NewTicker(tickRate)
	defer ticker.Stop()
	for range ticker.C {
		sat.Tick()

		entity := BuildLatticeEntity(sat)
		entityJSON, err := SerializeEntity(entity)
		if err != nil {
			log.Printf("[%s] failed to serialize entity: %v", sat.ID, err)
			continue
		}

		update := &pb.LatticeEntityUpdate{
			EntityId:   sat.ID,
			EntityJson: entityJSON,
			Timestamp:  timestamppb.Now(),
		}
		if err := stream.Send(update); err != nil {
			log.Fatalf("failed to send entity update: %v", err)
		}

		snap := sat.Subsystems.Snapshot()
		sat.mu.Lock()
		geo := sat.lastGeo
		eclipse := sat.inEclipse
		sat.mu.Unlock()

		eclipseStr := "☀"
		if eclipse {
			eclipseStr = "🌑"
		}
		fmt.Printf("[%s] %s lat=%+6.1f lon=%+7.1f alt=%.0fkm | bat=%.0f%% cpu_t=%.0f°C mode=%s | buf=%d/%d\n",
			sat.ID, eclipseStr,
			geo.LatDeg, geo.LonDeg, geo.AltKm,
			snap.BatteryChargePct, snap.CPUTemp, snap.PowerMode,
			snap.ImageBufferUsed, snap.ImageBufferCap,
		)
	}
}

func receiveTasks(stream pb.SatC2Service_LatticeLinkClient, sat *Satellite, client pb.SatC2ServiceClient) {
	for {
		taskReq, err := stream.Recv()
		if err == io.EOF {
			log.Println("task stream ended")
			return
		}
		if err != nil {
			log.Fatalf("task recv error: %v", err)
		}

		log.Printf("[%s] ← received task %s (action=%s)", sat.ID, taskReq.TaskId, taskReq.Action)
		taskStatus := HandleLatticeTask(sat, taskReq)
		taskStatus.Timestamp = timestamppb.Now()

		resp, err := client.ReportTaskStatus(context.Background(), taskStatus)
		if err != nil {
			log.Printf("[%s] failed to report task status: %v", sat.ID, err)
		} else {
			log.Printf("[%s] task %s → %s (ack=%s)", sat.ID, taskReq.TaskId, taskStatus.Status, resp.Status)
		}
	}
}
