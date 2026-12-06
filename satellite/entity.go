package main

import (
	"encoding/json"
	"fmt"
	"math"
	"time"

	Lattice "github.com/anduril/lattice-sdk-go/v5"
)

func BuildLatticeEntity(sat *Satellite) *Lattice.Entity {
	sat.mu.Lock()
	eci := sat.lastECI
	geo := sat.lastGeo
	eclipse := sat.inEclipse
	sat.mu.Unlock()

	snap := sat.Subsystems.Snapshot()
	now := time.Now().UTC()
	expiry := now.Add(30 * time.Second)

	var powerModeStr string
	switch snap.PowerMode {
	case PowerNormal:
		powerModeStr = "NORMAL"
	case PowerLowPower:
		powerModeStr = "LOW_POWER"
	case PowerSafe:
		powerModeStr = "SAFE"
	}

	var healthStatus Lattice.HealthHealthStatus
	if snap.BatteryChargePct < 10 {
		healthStatus = Lattice.HealthHealthStatusHealthStatusFail
	} else if snap.BatteryChargePct < 25 || snap.CPUTemp > 80 {
		healthStatus = Lattice.HealthHealthStatusHealthStatusWarn
	} else {
		healthStatus = Lattice.HealthHealthStatusHealthStatusHealthy
	}

	var batteryHealth Lattice.ComponentHealthHealth
	if snap.BatteryTemp > 50 {
		batteryHealth = Lattice.ComponentHealthHealthHealthStatusWarn
	} else {
		batteryHealth = Lattice.ComponentHealthHealthHealthStatusHealthy
	}

	var cpuHealth Lattice.ComponentHealthHealth
	if snap.CPUTemp > 80 {
		cpuHealth = Lattice.ComponentHealthHealthHealthStatusWarn
	} else {
		cpuHealth = Lattice.ComponentHealthHealthHealthStatusHealthy
	}

	var panelHealth Lattice.ComponentHealthHealth
	if snap.SolarPanelTemp > 150 {
		panelHealth = Lattice.ComponentHealthHealthHealthStatusWarn
	} else {
		panelHealth = Lattice.ComponentHealthHealthHealthStatusHealthy
	}

	sensorState := Lattice.SensorOperationalStateOperationalStateOperational
	if snap.PowerMode == PowerSafe {
		sensorState = Lattice.SensorOperationalStateOperationalStateOff
	}

	el := sat.Orbit.Elements

	entity := &Lattice.Entity{
		EntityID:    Lattice.String(sat.ID),
		Description: Lattice.String(fmt.Sprintf("LEO satellite simulator %s", sat.ID)),
		IsLive:      Lattice.Bool(true),
		CreatedTime: Lattice.Time(now),
		ExpiryTime:  Lattice.Time(expiry),
		Aliases: &Lattice.Aliases{
			Name: Lattice.String(sat.ID),
		},
		Status: &Lattice.Status{
			PlatformActivity: Lattice.String(powerModeStr),
		},
		Location: &Lattice.Location{
			Position: &Lattice.Position{
				LatitudeDegrees:   Lattice.Float64(geo.LatDeg),
				LongitudeDegrees:  Lattice.Float64(geo.LonDeg),
				AltitudeHaeMeters: Lattice.Float64(geo.AltKm * 1000),
			},
			VelocityEnu: &Lattice.Enu{
				E: Lattice.Float64(eci.X),
				N: Lattice.Float64(eci.Y),
				U: Lattice.Float64(eci.Z),
			},
		},
		Orbit: &Lattice.Orbit{
			OrbitMeanElements: &Lattice.OrbitMeanElements{
				MeanKeplerianElements: &Lattice.MeanKeplerianElements{
					Epoch:              Lattice.Time(now),
					SemiMajorAxisKm:    Lattice.Float64(el.SemiMajorAxis / 1000),
					Eccentricity:       Lattice.Float64(el.Eccentricity),
					InclinationDeg:     Lattice.Float64(el.Inclination * rad2deg),
					RaOfAscNodeDeg:     Lattice.Float64(el.RAAN * rad2deg),
					ArgOfPericenterDeg: Lattice.Float64(el.ArgPeriapsis * rad2deg),
					MeanAnomalyDeg:     Lattice.Float64(math.Mod(sat.Orbit.MeanMotion*sat.Orbit.ElapsedSec*rad2deg, 360)),
				},
			},
		},
		PowerState: &Lattice.PowerState{
			SourceIDToState: map[string]*Lattice.PowerSource{
				"battery": {
					PowerStatus: Lattice.PowerSourcePowerStatusPowerStatusOperating.Ptr(),
					PowerType:   Lattice.PowerSourcePowerTypePowerTypeBattery.Ptr(),
					PowerLevel: &Lattice.PowerLevel{
						PercentRemaining: Lattice.Float64(snap.BatteryChargePct),
						Voltage:          Lattice.Float64(snap.BatteryVoltage),
						CurrentAmps:      Lattice.Float64((100 - snap.BatteryChargePct) * 0.05),
					},
				},
			},
		},
		Health: &Lattice.Health{
			ConnectionStatus: Lattice.HealthConnectionStatusConnectionStatusOnline.Ptr(),
			HealthStatus:     &healthStatus,
			Components: []*Lattice.ComponentHealth{
				{
					ID:     Lattice.String("cpu"),
					Name:   Lattice.String("CPU"),
					Health: &cpuHealth,
					Messages: []*Lattice.ComponentMessage{
						{Message: Lattice.String(fmt.Sprintf("temp=%.1f°C usage=%.1f%%", snap.CPUTemp, snap.CPUUsagePct))},
					},
				},
				{
					ID:     Lattice.String("battery-thermal"),
					Name:   Lattice.String("Battery Thermal"),
					Health: &batteryHealth,
					Messages: []*Lattice.ComponentMessage{
						{Message: Lattice.String(fmt.Sprintf("temp=%.1f°C", snap.BatteryTemp))},
					},
				},
				{
					ID:     Lattice.String("solar-panel"),
					Name:   Lattice.String("Solar Panel"),
					Health: &panelHealth,
					Messages: []*Lattice.ComponentMessage{
						{Message: Lattice.String(fmt.Sprintf("temp=%.1f°C", snap.SolarPanelTemp))},
					},
				},
			},
		},
		Sensors: &Lattice.Sensors{
			Sensors: []*Lattice.Sensor{
				{
					SensorID:          Lattice.String("cam-main"),
					OperationalState:  &sensorState,
					SensorDescription: Lattice.String(fmt.Sprintf("buffer=%d/%d", snap.ImageBufferUsed, snap.ImageBufferCap)),
				},
			},
		},
		Provenance: &Lattice.Provenance{
			IntegrationName:  Lattice.String("satc2-sim"),
			DataType:         Lattice.String("SIMULATED"),
			SourceUpdateTime: Lattice.Time(now),
		},
		Ontology: &Lattice.Ontology{
			PlatformType: Lattice.String("SATELLITE"),
			SpecificType: Lattice.String("LEO-COMMS"),
		},
		MilView: &Lattice.MilView{
			Disposition: Lattice.MilViewDispositionDispositionFriendly.Ptr(),
			Environment: Lattice.MilViewEnvironmentEnvironmentSpace.Ptr(),
		},
		Indicators: &Lattice.Indicators{
			Simulated: Lattice.Bool(true),
			C2:        Lattice.Bool(true),
		},
	}

	_ = eclipse // eclipse state is captured in Status.PlatformActivity context
	if eclipse {
		entity.Status.PlatformActivity = Lattice.String(powerModeStr + " (ECLIPSE)")
	}

	return entity
}

func SerializeEntity(entity *Lattice.Entity) ([]byte, error) {
	return json.Marshal(entity)
}

func BuildGroundStationEntity(id, name string, latDeg, lonDeg, altMeters float64) *Lattice.Entity {
	now := time.Now().UTC()
	expiry := now.Add(5 * time.Minute)

	return &Lattice.Entity{
		EntityID:    Lattice.String(id),
		Description: Lattice.String(fmt.Sprintf("Ground station: %s", name)),
		IsLive:      Lattice.Bool(true),
		CreatedTime: Lattice.Time(now),
		ExpiryTime:  Lattice.Time(expiry),
		Aliases: &Lattice.Aliases{
			Name: Lattice.String(name),
		},
		Location: &Lattice.Location{
			Position: &Lattice.Position{
				LatitudeDegrees:   Lattice.Float64(latDeg),
				LongitudeDegrees:  Lattice.Float64(lonDeg),
				AltitudeHaeMeters: Lattice.Float64(altMeters),
			},
		},
		Ontology: &Lattice.Ontology{
			PlatformType: Lattice.String("GROUND_STATION"),
			SpecificType: Lattice.String("SATCOM-GROUND"),
		},
		MilView: &Lattice.MilView{
			Disposition: Lattice.MilViewDispositionDispositionFriendly.Ptr(),
			Environment: Lattice.MilViewEnvironmentEnvironmentLand.Ptr(),
		},
		Health: &Lattice.Health{
			ConnectionStatus: Lattice.HealthConnectionStatusConnectionStatusOnline.Ptr(),
			HealthStatus:     Lattice.HealthHealthStatusHealthStatusHealthy.Ptr(),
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
