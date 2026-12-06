package main

import (
	"encoding/json"
	"fmt"
	"log"

	Lattice "github.com/anduril/lattice-sdk-go/v5"

	pb "satc2-sim/proto"
)

func ParseTaskRequest(taskJSON []byte) (commandType string, params map[string]any, err error) {
	var task Lattice.Task
	if err := json.Unmarshal(taskJSON, &task); err != nil {
		return "", nil, fmt.Errorf("unmarshal task: %w", err)
	}

	displayName := ""
	if task.DisplayName != nil {
		displayName = *task.DisplayName
	}

	params = make(map[string]any)

	if task.Specification != nil {
		var specData map[string]any
		specBytes, _ := json.Marshal(task.Specification)
		if err := json.Unmarshal(specBytes, &specData); err == nil {
			for k, v := range specData {
				params[k] = v
			}
		}
	}

	switch displayName {
	case "Capture Image":
		commandType = "capture_image"
	case "Set Power Mode":
		commandType = "set_power_mode"
	case "Adjust Trajectory":
		commandType = "adjust_trajectory"
	default:
		commandType = displayName
	}

	return commandType, params, nil
}

func HandleLatticeTask(sat *Satellite, taskReq *pb.LatticeTaskRequest) *pb.LatticeTaskStatus {
	status := &pb.LatticeTaskStatus{
		TaskId: taskReq.TaskId,
	}

	if taskReq.Action == "cancel" {
		status.Status = "CANCELLED"
		status.Message = "task cancelled"
		return status
	}

	cmdType, params, err := ParseTaskRequest(taskReq.TaskJson)
	if err != nil {
		status.Status = "FAILED"
		status.Message = fmt.Sprintf("failed to parse task: %v", err)
		return status
	}

	log.Printf("[%s] executing task %s: type=%s", sat.ID, taskReq.TaskId, cmdType)

	switch cmdType {
	case "capture_image":
		cameraID := getStringParam(params, "camera_id", "CAM-MAIN")
		resX := getIntParam(params, "resolution_x", 1920)
		resY := getIntParam(params, "resolution_y", 1080)

		cmd := &pb.Command{
			CommandId:   taskReq.TaskId,
			SatelliteId: sat.ID,
			Payload: &pb.Command_CaptureImage{
				CaptureImage: &pb.CaptureImageCommand{
					CameraId:    cameraID,
					ResolutionX: int32(resX),
					ResolutionY: int32(resY),
				},
			},
		}
		resp := sat.HandleCommand(cmd)
		if resp.Success {
			status.Status = "DONE"
			status.Message = "image captured"
		} else {
			status.Status = "FAILED"
			status.Message = resp.ErrorMessage
		}

	case "set_power_mode":
		mode := getStringParam(params, "power_mode", "NORMAL")
		var pbMode pb.PowerMode
		switch mode {
		case "LOW_POWER":
			pbMode = pb.PowerMode_POWER_LOW_POWER
		case "SAFE":
			pbMode = pb.PowerMode_POWER_SAFE
		default:
			pbMode = pb.PowerMode_POWER_NORMAL
		}

		cmd := &pb.Command{
			CommandId:   taskReq.TaskId,
			SatelliteId: sat.ID,
			Payload: &pb.Command_SetPowerMode{
				SetPowerMode: &pb.SetPowerModeCommand{Mode: pbMode},
			},
		}
		resp := sat.HandleCommand(cmd)
		if resp.Success {
			status.Status = "DONE"
			status.Message = fmt.Sprintf("power mode set to %s", mode)
		} else {
			status.Status = "FAILED"
			status.Message = resp.ErrorMessage
		}

	case "adjust_trajectory":
		dx := getFloat64Param(params, "delta_x", 0)
		dy := getFloat64Param(params, "delta_y", 0)
		dz := getFloat64Param(params, "delta_z", 0)

		cmd := &pb.Command{
			CommandId:   taskReq.TaskId,
			SatelliteId: sat.ID,
			Payload: &pb.Command_AdjustTrajectory{
				AdjustTrajectory: &pb.AdjustTrajectoryCommand{
					Delta: &pb.ThreeDCoordinate{X: dx, Y: dy, Z: dz},
				},
			},
		}
		resp := sat.HandleCommand(cmd)
		if resp.Success {
			status.Status = "DONE"
			status.Message = "trajectory adjusted"
		} else {
			status.Status = "FAILED"
			status.Message = resp.ErrorMessage
		}

	default:
		status.Status = "FAILED"
		status.Message = fmt.Sprintf("unknown task type: %s", cmdType)
	}

	return status
}

func getStringParam(params map[string]any, key, def string) string {
	if v, ok := params[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return def
}

func getIntParam(params map[string]any, key string, def int) int {
	if v, ok := params[key]; ok {
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		}
	}
	return def
}

func getFloat64Param(params map[string]any, key string, def float64) float64 {
	if v, ok := params[key]; ok {
		if f, ok := v.(float64); ok {
			return f
		}
	}
	return def
}
