package tickets

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Coordinate struct {
	Lat float64
	Lng float64
}

type RouteEstimate struct {
	DistanceMeters  float64
	DurationSeconds float64
	Source          string
	Profile         string
	ComputedAt      time.Time
}

type RoutingClient struct {
	osrmBaseURL string
	trackingURL string
	http        *http.Client
}

func NewRoutingClient(osrmBaseURL, trackingURL string) *RoutingClient {
	return &RoutingClient{
		osrmBaseURL: strings.TrimRight(osrmBaseURL, "/"),
		trackingURL: strings.TrimRight(trackingURL, "/"),
		http:        &http.Client{Timeout: 5 * time.Second},
	}
}

func (c *RoutingClient) EstimateForAssignedJob(
	ctx context.Context,
	driverID string,
	pickup Coordinate,
	dropoff Coordinate,
) (*RouteEstimate, error) {
	if c == nil || c.osrmBaseURL == "" {
		return nil, nil
	}

	points := []Coordinate{pickup, dropoff}
	if live, ok := c.liveDriverLocation(ctx, driverID); ok {
		points = []Coordinate{live, pickup, dropoff}
	}

	estimate, err := c.route(ctx, points)
	if err != nil {
		return nil, err
	}
	estimate.Source = "osrm"
	estimate.Profile = "driving"
	estimate.ComputedAt = time.Now().UTC()
	return estimate, nil
}

func (c *RoutingClient) liveDriverLocation(ctx context.Context, driverID string) (Coordinate, bool) {
	if c.trackingURL == "" {
		return Coordinate{}, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.trackingURL+"/live", nil)
	if err != nil {
		return Coordinate{}, false
	}
	res, err := c.http.Do(req)
	if err != nil {
		return Coordinate{}, false
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return Coordinate{}, false
	}

	var live []struct {
		DriverID  string  `json:"DriverID"`
		Latitude  float64 `json:"Latitude"`
		Longitude float64 `json:"Longitude"`
	}
	if err := json.NewDecoder(res.Body).Decode(&live); err != nil {
		return Coordinate{}, false
	}
	for _, loc := range live {
		if loc.DriverID == driverID {
			return Coordinate{Lat: loc.Latitude, Lng: loc.Longitude}, true
		}
	}
	return Coordinate{}, false
}

func (c *RoutingClient) route(ctx context.Context, points []Coordinate) (*RouteEstimate, error) {
	if len(points) < 2 {
		return nil, nil
	}
	parts := make([]string, 0, len(points))
	for _, point := range points {
		parts = append(parts, fmt.Sprintf("%.6f,%.6f", point.Lng, point.Lat))
	}
	u, err := url.Parse(c.osrmBaseURL + "/route/v1/driving/" + strings.Join(parts, ";"))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("overview", "false")
	q.Set("steps", "false")
	q.Set("alternatives", "false")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("osrm route status %d", res.StatusCode)
	}

	var body struct {
		Code   string `json:"code"`
		Routes []struct {
			Distance float64 `json:"distance"`
			Duration float64 `json:"duration"`
		} `json:"routes"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return nil, err
	}
	if body.Code != "Ok" || len(body.Routes) == 0 {
		if body.Message != "" {
			return nil, fmt.Errorf("osrm route %s: %s", body.Code, body.Message)
		}
		return nil, fmt.Errorf("osrm route %s", body.Code)
	}
	return &RouteEstimate{
		DistanceMeters:  body.Routes[0].Distance,
		DurationSeconds: body.Routes[0].Duration,
	}, nil
}
