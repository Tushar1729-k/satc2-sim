package main

import "math"

const (
	earthMu     = 3.986004418e14 // gravitational parameter (m^3/s^2)
	earthRadius = 6371000.0      // meters
	deg2rad     = math.Pi / 180.0
	rad2deg     = 180.0 / math.Pi
)

// OrbitalElements defines a Keplerian orbit.
type OrbitalElements struct {
	SemiMajorAxis float64 // meters (earthRadius + altitude)
	Eccentricity  float64 // 0 for circular LEO
	Inclination   float64 // radians
	RAAN          float64 // Right Ascension of Ascending Node, radians
	ArgPeriapsis  float64 // Argument of periapsis, radians
	TrueAnomaly0  float64 // initial true anomaly, radians
}

// GeoPosition is a lat/lon/alt representation.
type GeoPosition struct {
	LatDeg  float64
	LonDeg  float64
	AltKm   float64
}

// ECIPosition is Earth-Centered Inertial x/y/z in km.
type ECIPosition struct {
	X, Y, Z float64
}

// OrbitPropagator tracks satellite position over time.
type OrbitPropagator struct {
	Elements      OrbitalElements
	Period        float64 // orbital period in seconds
	MeanMotion    float64 // rad/s
	Epoch         float64 // simulation start time (seconds)
	ElapsedSec    float64 // seconds since epoch
}

func NewOrbitPropagator(elements OrbitalElements) *OrbitPropagator {
	a := elements.SemiMajorAxis
	period := 2 * math.Pi * math.Sqrt(a*a*a/earthMu)
	n := 2 * math.Pi / period
	return &OrbitPropagator{
		Elements:   elements,
		Period:     period,
		MeanMotion: n,
	}
}

// DefaultLEOElements returns orbital elements for a typical LEO satellite
// at the given altitude (km) and inclination (degrees).
func DefaultLEOElements(altitudeKm, inclinationDeg float64) OrbitalElements {
	return OrbitalElements{
		SemiMajorAxis: earthRadius + altitudeKm*1000,
		Eccentricity:  0.0,
		Inclination:   inclinationDeg * deg2rad,
		RAAN:          0,
		ArgPeriapsis:  0,
		TrueAnomaly0:  0,
	}
}

// Tick advances the simulation by dt seconds and returns updated position.
func (op *OrbitPropagator) Tick(dt float64) (ECIPosition, GeoPosition) {
	op.ElapsedSec += dt

	meanAnomaly := op.Elements.TrueAnomaly0 + op.MeanMotion*op.ElapsedSec
	// For circular orbits (e≈0), true anomaly ≈ mean anomaly.
	// For non-zero eccentricity, solve Kepler's equation.
	trueAnomaly := op.solveKepler(meanAnomaly)

	eci := op.trueAnomalyToECI(trueAnomaly)
	geo := eciToGeo(eci, op.ElapsedSec)
	return eci, geo
}

// solveKepler solves Kepler's equation M = E - e*sin(E) for eccentric anomaly,
// then converts to true anomaly. For circular orbits this is essentially a no-op.
func (op *OrbitPropagator) solveKepler(M float64) float64 {
	e := op.Elements.Eccentricity
	if e < 1e-8 {
		return M
	}

	// Newton-Raphson iteration
	E := M
	for i := 0; i < 20; i++ {
		dE := (E - e*math.Sin(E) - M) / (1 - e*math.Cos(E))
		E -= dE
		if math.Abs(dE) < 1e-12 {
			break
		}
	}

	// Eccentric anomaly to true anomaly
	nu := 2 * math.Atan2(
		math.Sqrt(1+e)*math.Sin(E/2),
		math.Sqrt(1-e)*math.Cos(E/2),
	)
	return nu
}

// trueAnomalyToECI converts orbital elements + true anomaly to ECI coordinates (km).
func (op *OrbitPropagator) trueAnomalyToECI(nu float64) ECIPosition {
	el := op.Elements
	e := el.Eccentricity
	a := el.SemiMajorAxis

	// Distance from center of Earth
	r := a * (1 - e*e) / (1 + e*math.Cos(nu))

	// Position in orbital plane
	xOrbital := r * math.Cos(nu)
	yOrbital := r * math.Sin(nu)

	// Rotation angles
	cosO := math.Cos(el.RAAN)
	sinO := math.Sin(el.RAAN)
	cosI := math.Cos(el.Inclination)
	sinI := math.Sin(el.Inclination)
	cosW := math.Cos(el.ArgPeriapsis)
	sinW := math.Sin(el.ArgPeriapsis)

	// Transform to ECI (meters → km)
	x := (cosO*cosW-sinO*sinW*cosI)*xOrbital + (-cosO*sinW-sinO*cosW*cosI)*yOrbital
	y := (sinO*cosW+cosO*sinW*cosI)*xOrbital + (-sinO*sinW+cosO*cosW*cosI)*yOrbital
	z := (sinW*sinI)*xOrbital + (cosW*sinI)*yOrbital

	return ECIPosition{
		X: x / 1000,
		Y: y / 1000,
		Z: z / 1000,
	}
}

// eciToGeo converts ECI (km) to geodetic lat/lon/alt, accounting for Earth rotation.
func eciToGeo(eci ECIPosition, elapsedSec float64) GeoPosition {
	xm := eci.X * 1000
	ym := eci.Y * 1000
	zm := eci.Z * 1000

	// Earth rotation: ~360 deg per sidereal day (86164.1 s)
	gmst := math.Mod(elapsedSec*(2*math.Pi/86164.1), 2*math.Pi)

	// Rotate ECI to ECEF
	xECEF := xm*math.Cos(gmst) + ym*math.Sin(gmst)
	yECEF := -xm*math.Sin(gmst) + ym*math.Cos(gmst)
	zECEF := zm

	r := math.Sqrt(xECEF*xECEF + yECEF*yECEF + zECEF*zECEF)
	lat := math.Asin(zECEF/r) * rad2deg
	lon := math.Atan2(yECEF, xECEF) * rad2deg
	alt := (r - earthRadius) / 1000 // km

	return GeoPosition{
		LatDeg: lat,
		LonDeg: lon,
		AltKm:  alt,
	}
}

// InEclipse returns true if the satellite is in Earth's shadow (simplified cylindrical model).
func (op *OrbitPropagator) InEclipse(eci ECIPosition) bool {
	// Simplified: satellite is in eclipse when it's on the anti-sun side
	// and within Earth's shadow cylinder.
	// Assume sun is along +X axis (simplification).
	// In eclipse if x < 0 and sqrt(y^2 + z^2) < earthRadius_km
	earthRadiusKm := earthRadius / 1000
	if eci.X < 0 {
		perpDist := math.Sqrt(eci.Y*eci.Y + eci.Z*eci.Z)
		return perpDist < earthRadiusKm
	}
	return false
}

// ApplyDeltaV modifies orbital elements to simulate a maneuver.
// dx/dy/dz are velocity deltas in km/s (simplified: we adjust semi-major axis).
func (op *OrbitPropagator) ApplyDeltaV(dxKms, dyKms, dzKms float64) {
	// Simplified: change altitude proportional to delta-v magnitude
	dvMag := math.Sqrt(dxKms*dxKms+dyKms*dyKms+dzKms*dzKms) * 1000 // m/s
	// Vis-viva: v = sqrt(mu * (2/r - 1/a))
	// A prograde burn increases semi-major axis
	currentV := math.Sqrt(earthMu / op.Elements.SemiMajorAxis) // circular orbit speed
	newV := currentV + dvMag
	newA := earthMu / (newV * newV) // simplified from vis-viva for circular orbit
	// v^2 = mu/a → a = mu/v^2
	op.Elements.SemiMajorAxis = newA
	op.Period = 2 * math.Pi * math.Sqrt(newA*newA*newA/earthMu)
	op.MeanMotion = 2 * math.Pi / op.Period
}
