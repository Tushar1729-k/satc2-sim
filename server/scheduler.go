package main

import (
	"encoding/json"
	"sync"
	"time"
)

type PassState struct {
	InPass      bool          `json:"in_pass"`
	ActiveStation string      `json:"active_station,omitempty"`
	NextStation   string      `json:"next_station,omitempty"`
	TimeToNext    time.Duration `json:"time_to_next,omitempty"`
}

type ScheduledPass struct {
	PassWindow
	Scheduled bool   `json:"scheduled"`
	SatID     string `json:"satellite_id"`
}

type Scheduler struct {
	mu       sync.Mutex
	stations *StationRegistry

	// Cache of computed passes per satellite
	satPasses map[string][]PassWindow
	satPos    map[string][3]float64 // [lat, lon, altKm]
}

func NewScheduler(stations *StationRegistry) *Scheduler {
	return &Scheduler{
		stations:  stations,
		satPasses: make(map[string][]PassWindow),
		satPos:    make(map[string][3]float64),
	}
}

func (s *Scheduler) UpdateSatellitePosition(satID string, latDeg, lonDeg, altKm float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.satPos[satID] = [3]float64{latDeg, lonDeg, altKm}

	// Recompute pass windows for all stations (use 550km default orbital period ~5580s)
	orbitalPeriod := 5580.0 // ~93 minutes for 550km LEO
	var allPasses []PassWindow

	for _, station := range s.stations.Stations {
		passes := ComputePassWindows(latDeg, lonDeg, altKm, orbitalPeriod, station, 6*time.Hour)
		allPasses = append(allPasses, passes...)
	}

	s.satPasses[satID] = allPasses
}

func (s *Scheduler) GetCurrentPassState(satID string) PassState {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	pos, hasPos := s.satPos[satID]

	// Check if currently in a pass window for any station
	if hasPos {
		for _, station := range s.stations.Stations {
			elev := ComputeElevation(station.LatDeg, station.LonDeg, pos[0], pos[1], pos[2])
			if elev >= station.MinElevDeg {
				return PassState{
					InPass:        true,
					ActiveStation: station.Name,
				}
			}
		}
	}

	// Find next upcoming pass
	passes := s.satPasses[satID]
	var nextPass *PassWindow
	for i := range passes {
		if passes[i].Start.After(now) {
			if nextPass == nil || passes[i].Start.Before(nextPass.Start) {
				nextPass = &passes[i]
			}
		}
	}

	if nextPass != nil {
		return PassState{
			InPass:      false,
			NextStation: nextPass.StationName,
			TimeToNext:  nextPass.Start.Sub(now),
		}
	}

	return PassState{
		InPass:      false,
		NextStation: "unknown",
		TimeToNext:  30 * time.Minute, // default fallback
	}
}

func (s *Scheduler) GetPassScheduleJSON(satID string) []byte {
	s.mu.Lock()
	passes := s.satPasses[satID]
	state := s.GetCurrentPassStateUnlocked(satID)
	s.mu.Unlock()

	msg := map[string]any{
		"type":       "pass_schedule",
		"satellite":  satID,
		"passes":     passes,
		"in_pass":    state.InPass,
	}
	if state.ActiveStation != "" {
		msg["active_station"] = state.ActiveStation
	}
	if state.NextStation != "" {
		msg["next_station"] = state.NextStation
		msg["time_to_next_seconds"] = int(state.TimeToNext.Seconds())
	}

	data, _ := json.Marshal(msg)
	return data
}

func (s *Scheduler) GetCurrentPassStateUnlocked(satID string) PassState {
	now := time.Now().UTC()
	pos, hasPos := s.satPos[satID]

	if hasPos {
		for _, station := range s.stations.Stations {
			elev := ComputeElevation(station.LatDeg, station.LonDeg, pos[0], pos[1], pos[2])
			if elev >= station.MinElevDeg {
				return PassState{
					InPass:        true,
					ActiveStation: station.Name,
				}
			}
		}
	}

	passes := s.satPasses[satID]
	var nextPass *PassWindow
	for i := range passes {
		if passes[i].Start.After(now) {
			if nextPass == nil || passes[i].Start.Before(nextPass.Start) {
				nextPass = &passes[i]
			}
		}
	}

	if nextPass != nil {
		return PassState{
			InPass:      false,
			NextStation: nextPass.StationName,
			TimeToNext:  nextPass.Start.Sub(now),
		}
	}

	return PassState{
		InPass:      false,
		NextStation: "unknown",
		TimeToNext:  30 * time.Minute,
	}
}
