package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"time"
)

// Place is a named point.
type Place struct {
	Name     string
	Lat, Lng float64
}

var places = []Place{
	{"Pier 80 yard", 37.7489, -122.3830},
	{"Bayview quarry", 37.7299, -122.3920},
	{"Dogpatch site", 37.7606, -122.3893},
	{"Mission depot", 37.7599, -122.4148},
	{"Sunset jobsite", 37.7534, -122.4949},
	{"Daly City transfer", 37.6879, -122.4702},
	{"South City landfill", 37.6547, -122.4077},
	{"Presidio works", 37.7989, -122.4662},
}

const (
	truckKmh      = 40.0
	pingInterval  = 30 * time.Second // simulated
	minLegPings   = 4
	maxLegPings   = 10
	earthRadiusKm = 6371.0
)

// distanceKm is the great-circle distance.
func distanceKm(a, b Place) float64 {
	rad := func(d float64) float64 { return d * math.Pi / 180 }
	dLat, dLng := rad(b.Lat-a.Lat), rad(b.Lng-a.Lng)
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(rad(a.Lat))*math.Cos(rad(b.Lat))*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * earthRadiusKm * math.Asin(math.Min(1, math.Sqrt(h)))
}

// interpolate returns the point a fraction f of the way from a to b.
func interpolate(a, b Place, f float64) Place {
	f = math.Max(0, math.Min(1, f))
	return Place{Lat: a.Lat + (b.Lat-a.Lat)*f, Lng: a.Lng + (b.Lng-a.Lng)*f}
}

// legPoints are the positions reported on the way from a to b, ending at b.
func legPoints(a, b Place) []Place {
	hours := distanceKm(a, b) / truckKmh
	n := int(math.Ceil(hours * float64(time.Hour) / float64(pingInterval)))
	n = max(minLegPings, min(maxLegPings, n))
	out := make([]Place, n)
	for i := range out {
		out[i] = interpolate(a, b, float64(i+1)/float64(n))
	}
	return out
}

// PingBuffer holds pings while there is no signal and releases them, oldest
// first, when it returns.
type PingBuffer struct{ held []Ping }

// Add returns what can be sent now.
func (b *PingBuffer) Add(p Ping, lost bool) []Ping {
	b.held = append(b.held, p)
	if lost {
		return nil
	}
	return b.Flush()
}

// Flush returns everything still held.
func (b *PingBuffer) Flush() []Ping {
	out := b.held
	b.held = nil
	return out
}

// photoJPEG draws a small valid picture whose colour depends on n.
func photoJPEG(n int) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			img.Set(x, y, color.RGBA{R: uint8(n * 37), G: uint8(x * 4), B: uint8(y * 5), A: 255})
		}
	}
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75})
	return buf.Bytes(), err
}
