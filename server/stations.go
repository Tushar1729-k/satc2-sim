package main

type GroundStation struct {
	ID           string
	Name         string
	LatDeg       float64
	LonDeg       float64
	AltMeters    float64
	MinElevDeg   float64
	AntennaCount int
}

type StationRegistry struct {
	Stations []GroundStation
}

func NewStationRegistry() *StationRegistry {
	return &StationRegistry{
		Stations: []GroundStation{
			{
				ID:           "gs-schriever",
				Name:         "Schriever SFB",
				LatDeg:       38.8,
				LonDeg:       -104.5,
				AltMeters:    1800,
				MinElevDeg:   5.0,
				AntennaCount: 2,
			},
			{
				ID:           "gs-guam",
				Name:         "Guam",
				LatDeg:       13.4,
				LonDeg:       144.8,
				AltMeters:    80,
				MinElevDeg:   5.0,
				AntennaCount: 1,
			},
			{
				ID:           "gs-thule",
				Name:         "Thule, Greenland",
				LatDeg:       76.5,
				LonDeg:       -68.7,
				AltMeters:    77,
				MinElevDeg:   5.0,
				AntennaCount: 1,
			},
		},
	}
}

func (r *StationRegistry) GetStation(id string) *GroundStation {
	for i := range r.Stations {
		if r.Stations[i].ID == id {
			return &r.Stations[i]
		}
	}
	return nil
}
