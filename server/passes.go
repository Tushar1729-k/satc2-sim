package main

import (
	"math"
	"time"
)

const (
	earthRadiusKm = 6371.0
	deg2rad       = math.Pi / 180.0
	rad2deg       = 180.0 / math.Pi
)

type PassWindow struct {
	Start          time.Time `json:"start"`
	End            time.Time `json:"end"`
	MaxElevation   float64   `json:"max_elevation_deg"`
	GroundStation  string    `json:"ground_station_id"`
	StationName    string    `json:"station_name"`
}

// ComputeElevation calculates the elevation angle from a ground station to a satellite.
// Uses the central angle between the sub-satellite point and the ground station,
// plus the satellite altitude, to determine the look angle.
func ComputeElevation(stationLatDeg, stationLonDeg, satLatDeg, satLonDeg, satAltKm float64) float64 {
	lat1 := stationLatDeg * deg2rad
	lon1 := stationLonDeg * deg2rad
	lat2 := satLatDeg * deg2rad
	lon2 := satLonDeg * deg2rad

	// Central angle using haversine
	dlat := lat2 - lat1
	dlon := lon2 - lon1
	a := math.Sin(dlat/2)*math.Sin(dlat/2) +
		math.Cos(lat1)*math.Cos(lat2)*math.Sin(dlon/2)*math.Sin(dlon/2)
	centralAngle := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))

	// Elevation angle
	// el = atan((cos(gamma) - Re/(Re+h)) / sin(gamma))
	re := earthRadiusKm
	h := satAltKm
	ratio := re / (re + h)

	if centralAngle < 1e-10 {
		return 90.0 // directly overhead
	}

	el := math.Atan2(
		math.Cos(centralAngle)-ratio,
		math.Sin(centralAngle),
	)

	return el * rad2deg
}

// ComputePassWindows finds pass windows for a satellite over a ground station.
// It propagates a simplified circular orbit forward in time, checking elevation.
// This uses a linear approximation of the satellite's sub-satellite point motion.
func ComputePassWindows(
	satLatDeg, satLonDeg, satAltKm float64,
	orbitalPeriodSec float64,
	station GroundStation,
	duration time.Duration,
) []PassWindow {
	// For a LEO satellite at ~550km, ground track moves ~24° longitude per orbit
	// and the latitude oscillates between +/- inclination.
	// We use a simplified propagation: advance the satellite position by
	// small time steps and check elevation.

	var passes []PassWindow
	now := time.Now().UTC()
	end := now.Add(duration)
	step := 30 * time.Second

	inPass := false
	var currentPass PassWindow
	maxElev := 0.0

	// Simplified propagation: satellite moves in a rough great-circle path.
	// We approximate by advancing the longitude by ~360/period degrees per second
	// (accounting for Earth rotation) and oscillating latitude.
	incRad := 51.6 * deg2rad // assume ISS-like inclination
	angVel := 2 * math.Pi / orbitalPeriodSec
	earthRotRate := 2 * math.Pi / 86164.1 // rad/s

	// Use current position as reference
	refLat := satLatDeg * deg2rad
	refLon := satLonDeg * deg2rad
	_ = refLat

	for t := now; t.Before(end); t = t.Add(step) {
		dt := t.Sub(now).Seconds()

		// Orbital angle from reference
		theta := angVel * dt

		// Sub-satellite latitude oscillates with inclination
		lat := math.Asin(math.Sin(incRad) * math.Sin(theta+refLat))

		// Sub-satellite longitude advances (orbit minus Earth rotation)
		lon := refLon + (angVel-earthRotRate)*dt

		// Normalize longitude to [-180, 180]
		lonDeg := math.Mod(lon*rad2deg+180, 360) - 180
		latDeg := lat * rad2deg

		elev := ComputeElevation(station.LatDeg, station.LonDeg, latDeg, lonDeg, satAltKm)

		if elev >= station.MinElevDeg {
			if !inPass {
				inPass = true
				currentPass = PassWindow{
					Start:         t,
					GroundStation: station.ID,
					StationName:   station.Name,
				}
				maxElev = elev
			}
			if elev > maxElev {
				maxElev = elev
			}
		} else if inPass {
			currentPass.End = t
			currentPass.MaxElevation = maxElev
			passes = append(passes, currentPass)
			inPass = false
			maxElev = 0
		}
	}

	// Close any open pass
	if inPass {
		currentPass.End = end
		currentPass.MaxElevation = maxElev
		passes = append(passes, currentPass)
	}

	return passes
}
