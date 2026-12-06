package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pb "satc2-sim/proto"
)

const satelliteID = "SAT-001"

func main() {
	conn, err := grpc.Dial("localhost:50051", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("failed to connect: %v", err)
	}
	defer conn.Close()

	client := pb.NewSatC2ServiceClient(conn)

	// Start receiving telemetry in a goroutine
	go receiveTelemetry(client)

	// Send a test command after 5 seconds
	time.Sleep(5 * time.Second)
	sendTestCommand(client)

	// Keep running
	select {}
}

func receiveTelemetry(client pb.SatC2ServiceClient) {
	stream, err := client.StreamTelemetry(context.Background(), &pb.TelemetryRequest{
		SatelliteId: satelliteID,
	})
	if err != nil {
		log.Fatalf("failed to open telemetry stream: %v", err)
	}

	for {
		report, err := stream.Recv()
		if err == io.EOF {
			log.Println("telemetry stream ended")
			return
		}
		if err != nil {
			log.Fatalf("telemetry recv error: %v", err)
		}

		fmt.Printf("[%s] battery=%.1f%% temp_cpu=%.1f°C orbit=(%.0f, %.0f, %.0f)\n",
			report.SatelliteId,
			report.Battery.ChargePercent,
			report.Temperature.CpuCelsius,
			report.OrbitPosition.X,
			report.OrbitPosition.Y,
			report.OrbitPosition.Z,
		)
	}
}

func sendTestCommand(client pb.SatC2ServiceClient) {
	resp, err := client.SendCommand(context.Background(), &pb.Command{
		CommandId:   "CMD-001",
		SatelliteId: satelliteID,
		Payload: &pb.Command_CaptureImage{
			CaptureImage: &pb.CaptureImageCommand{
				CameraId:    "CAM-MAIN",
				ResolutionX: 1920,
				ResolutionY: 1080,
			},
		},
	})
	if err != nil {
		log.Fatalf("command failed: %v", err)
	}

	fmt.Printf("command %s: success=%v\n", resp.CommandId, resp.Success)
}
