package main

import (
	"fmt"
	"sync"
	"time"
)

// PowerMode mirrors the proto enum.
type PowerMode int

const (
	PowerNormal   PowerMode = 0
	PowerLowPower PowerMode = 1
	PowerSafe     PowerMode = 2
)

func (p PowerMode) String() string {
	switch p {
	case PowerNormal:
		return "NORMAL"
	case PowerLowPower:
		return "LOW_POWER"
	case PowerSafe:
		return "SAFE"
	default:
		return "UNKNOWN"
	}
}

// ImageCapture represents a captured image stored in the onboard buffer.
type ImageCapture struct {
	CameraID   string
	ResX, ResY int32
	CapturedAt time.Time
	SizeKB     int64
}

// Subsystems holds all satellite subsystem state.
type Subsystems struct {
	mu sync.Mutex

	// Power
	BatteryChargePct float64   // 0-100
	BatteryVoltage   float64   // volts
	SolarPanelAngle  float64   // degrees, affects charge rate
	PowerMode        PowerMode

	// Thermal (Celsius)
	SolarPanelTemp float64
	BatteryTemp    float64
	CPUTemp        float64

	// Payload
	ImageBuffer    []ImageCapture
	BufferCapacity int
	CameraCooldown time.Duration
	LastCapture    time.Time

	// System
	CPUUsagePct float64
	MemUsagePct float64
	UptimeSec   int64
}

func NewSubsystems() *Subsystems {
	return &Subsystems{
		BatteryChargePct: 85.0,
		BatteryVoltage:   14.0,
		SolarPanelAngle:  0,
		PowerMode:        PowerNormal,

		SolarPanelTemp: 60.0,
		BatteryTemp:    25.0,
		CPUTemp:        45.0,

		ImageBuffer:    make([]ImageCapture, 0, 64),
		BufferCapacity: 64,
		CameraCooldown: 30 * time.Second,

		CPUUsagePct: 15.0,
		MemUsagePct: 30.0,
	}
}

// Tick updates all subsystems based on time step and orbital state.
func (s *Subsystems) Tick(dt float64, inEclipse bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.UptimeSec += int64(dt)
	s.updatePower(dt, inEclipse)
	s.updateThermal(dt, inEclipse)
	s.updateSystem()
	s.checkPowerMode()
}

func (s *Subsystems) updatePower(dt float64, inEclipse bool) {
	var powerDraw float64
	switch s.PowerMode {
	case PowerNormal:
		powerDraw = 2.5 // %/min baseline
	case PowerLowPower:
		powerDraw = 1.2
	case PowerSafe:
		powerDraw = 0.5
	}

	// Drain battery
	s.BatteryChargePct -= powerDraw * (dt / 60.0)

	// Charge in sunlight
	if !inEclipse {
		chargeRate := 4.0 // %/min in full sunlight
		if s.PowerMode == PowerSafe {
			chargeRate = 5.0 // safe mode maximizes charge
		}
		s.BatteryChargePct += chargeRate * (dt / 60.0)
	}

	s.BatteryChargePct = clamp(s.BatteryChargePct, 0, 100)

	// Voltage tracks charge level
	s.BatteryVoltage = 11.0 + (s.BatteryChargePct/100.0)*3.0
}

func (s *Subsystems) updateThermal(dt float64, inEclipse bool) {
	dtMin := dt / 60.0

	if inEclipse {
		// Cool down in shadow
		s.SolarPanelTemp += (-8.0) * dtMin // panels cool fast
		s.BatteryTemp += (-1.5) * dtMin
		s.CPUTemp += (-0.8) * dtMin
	} else {
		// Heat up in sunlight
		s.SolarPanelTemp += 5.0 * dtMin
		s.BatteryTemp += 0.8 * dtMin
		s.CPUTemp += 0.5 * dtMin
	}

	// CPU generates heat proportional to usage
	s.CPUTemp += (s.CPUUsagePct / 100.0) * 1.5 * dtMin

	// Clamp to physical limits
	s.SolarPanelTemp = clamp(s.SolarPanelTemp, -100, 200)
	s.BatteryTemp = clamp(s.BatteryTemp, -20, 60)
	s.CPUTemp = clamp(s.CPUTemp, -10, 95)
}

func (s *Subsystems) updateSystem() {
	switch s.PowerMode {
	case PowerNormal:
		s.CPUUsagePct = clamp(s.CPUUsagePct+jitter(0.5), 10, 60)
		s.MemUsagePct = clamp(s.MemUsagePct+jitter(0.2), 20, 70)
	case PowerLowPower:
		s.CPUUsagePct = clamp(s.CPUUsagePct*0.95+jitter(0.3), 5, 30)
		s.MemUsagePct = clamp(s.MemUsagePct*0.98+jitter(0.1), 15, 40)
	case PowerSafe:
		s.CPUUsagePct = clamp(s.CPUUsagePct*0.9, 2, 10)
		s.MemUsagePct = clamp(s.MemUsagePct*0.95, 10, 25)
	}
}

func (s *Subsystems) checkPowerMode() {
	// Auto-transition to SAFE if battery critically low
	if s.BatteryChargePct < 10 && s.PowerMode != PowerSafe {
		s.PowerMode = PowerSafe
	}
	// Auto-transition to LOW_POWER if battery is low
	if s.BatteryChargePct < 25 && s.PowerMode == PowerNormal {
		s.PowerMode = PowerLowPower
	}
}

// CaptureImage attempts to take an image. Returns error if on cooldown, in safe mode, or buffer full.
func (s *Subsystems) CaptureImage(cameraID string, resX, resY int32) (*ImageCapture, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.PowerMode == PowerSafe {
		return nil, fmt.Errorf("camera disabled in SAFE mode")
	}

	if time.Since(s.LastCapture) < s.CameraCooldown {
		remaining := s.CameraCooldown - time.Since(s.LastCapture)
		return nil, fmt.Errorf("camera on cooldown (%.0fs remaining)", remaining.Seconds())
	}

	if len(s.ImageBuffer) >= s.BufferCapacity {
		return nil, fmt.Errorf("image buffer full (%d/%d)", len(s.ImageBuffer), s.BufferCapacity)
	}

	img := ImageCapture{
		CameraID:   cameraID,
		ResX:       resX,
		ResY:       resY,
		CapturedAt: time.Now(),
		SizeKB:     int64(resX) * int64(resY) * 3 / 1024, // raw RGB
	}
	s.ImageBuffer = append(s.ImageBuffer, img)
	s.LastCapture = time.Now()

	// Image capture costs power and generates heat
	s.BatteryChargePct -= 0.5
	s.CPUTemp += 2.0
	s.CPUUsagePct = clamp(s.CPUUsagePct+15, 0, 100)

	return &img, nil
}

// SetPowerMode changes the power mode. Returns error if trying to go from SAFE to NORMAL directly.
func (s *Subsystems) SetPowerMode(mode PowerMode) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.PowerMode == PowerSafe && mode == PowerNormal {
		if s.BatteryChargePct < 30 {
			return fmt.Errorf("battery too low (%.1f%%) to exit SAFE mode directly to NORMAL", s.BatteryChargePct)
		}
	}

	s.PowerMode = mode
	return nil
}

// Snapshot returns a copy of current subsystem state (thread-safe).
func (s *Subsystems) Snapshot() SubsystemSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SubsystemSnapshot{
		BatteryChargePct: s.BatteryChargePct,
		BatteryVoltage:   s.BatteryVoltage,
		PowerMode:        s.PowerMode,
		SolarPanelTemp:   s.SolarPanelTemp,
		BatteryTemp:      s.BatteryTemp,
		CPUTemp:          s.CPUTemp,
		CPUUsagePct:      s.CPUUsagePct,
		MemUsagePct:      s.MemUsagePct,
		UptimeSec:        s.UptimeSec,
		ImageBufferUsed:  len(s.ImageBuffer),
		ImageBufferCap:   s.BufferCapacity,
	}
}

type SubsystemSnapshot struct {
	BatteryChargePct float64
	BatteryVoltage   float64
	PowerMode        PowerMode
	SolarPanelTemp   float64
	BatteryTemp      float64
	CPUTemp          float64
	CPUUsagePct      float64
	MemUsagePct      float64
	UptimeSec        int64
	ImageBufferUsed  int
	ImageBufferCap   int
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// jitter returns a small random-ish perturbation based on uptime for determinism.
// Uses a simple hash of the current nanosecond time to avoid importing math/rand.
func jitter(scale float64) float64 {
	ns := time.Now().UnixNano()
	// Simple linear congruential step
	v := float64((ns*2862933555777941757+3037000493)%1000) / 1000.0 // 0..1
	return (v - 0.5) * 2.0 * scale
}
