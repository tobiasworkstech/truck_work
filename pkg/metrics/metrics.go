package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Registry struct {
	Reg            *prometheus.Registry
	httpRequests   *prometheus.CounterVec
	httpDurationMs *prometheus.HistogramVec
	natsPublished  *prometheus.CounterVec
}

func New(service string) *Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector())
	reg.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	httpRequests := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace:   "truckwork",
		Subsystem:   "http",
		Name:        "requests_total",
		Help:        "HTTP requests handled by the service.",
		ConstLabels: prometheus.Labels{"service": service},
	}, []string{"method", "route", "status"})

	httpDurationMs := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace:   "truckwork",
		Subsystem:   "http",
		Name:        "request_duration_ms",
		Help:        "HTTP request latency in milliseconds.",
		Buckets:     []float64{1, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000},
		ConstLabels: prometheus.Labels{"service": service},
	}, []string{"method", "route", "status"})

	natsPublished := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace:   "truckwork",
		Subsystem:   "nats",
		Name:        "published_total",
		Help:        "Events published to NATS.",
		ConstLabels: prometheus.Labels{"service": service},
	}, []string{"subject", "result"})

	reg.MustRegister(httpRequests, httpDurationMs, natsPublished)

	return &Registry{
		Reg:            reg,
		httpRequests:   httpRequests,
		httpDurationMs: httpDurationMs,
		natsPublished:  natsPublished,
	}
}

func (r *Registry) Handler() http.Handler {
	return promhttp.HandlerFor(r.Reg, promhttp.HandlerOpts{Registry: r.Reg})
}

func (r *Registry) ObservePublish(subject string, err error) {
	result := "ok"
	if err != nil {
		result = "error"
	}
	r.natsPublished.WithLabelValues(subject, result).Inc()
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (r *Registry) Middleware(route string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, req)
			status := strconv.Itoa(rec.status)
			r.httpRequests.WithLabelValues(req.Method, route, status).Inc()
			r.httpDurationMs.WithLabelValues(req.Method, route, status).Observe(float64(time.Since(start).Milliseconds()))
		})
	}
}
