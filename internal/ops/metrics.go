package ops

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

type Metrics struct {
	Registry         *prometheus.Registry
	Sessions         *prometheus.GaugeVec
	Connections      *prometheus.CounterVec
	SessionDuration  prometheus.Histogram
	Messages         *prometheus.CounterVec
	Delivery         prometheus.Histogram
	SessionsBehind   prometheus.Counter
	DependencyErrors *prometheus.CounterVec
}

func NewMetrics(version string) *Metrics {
	m := &Metrics{
		Registry: prometheus.NewRegistry(),
		Sessions: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "chat_sessions", Help: "Open sessions.",
		}, []string{"kind"}),
		Connections: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "chat_connections_total", Help: "SSH connections by result.",
		}, []string{"result"}),
		SessionDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "chat_session_duration_seconds", Help: "Length of ended sessions.",
			Buckets: []float64{1, 10, 60, 300, 900, 3600, 14400, 86400},
		}),
		Messages: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "chat_messages_total", Help: "Messages by result.",
		}, []string{"result"}),
		Delivery: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "chat_delivery_seconds", Help: "Time from send to the hub of each pod.",
			Buckets: []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 5},
		}),
		SessionsBehind: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "chat_sessions_behind_total", Help: "Times a session lost events and had to reload.",
		}),
		DependencyErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "chat_dependency_errors_total", Help: "Failed calls by dependency.",
		}, []string{"dependency"}),
	}
	build := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "chat_build_info", Help: "Running version.",
	}, []string{"version"})
	build.WithLabelValues(version).Set(1)
	m.Registry.MustRegister(
		m.Sessions, m.Connections, m.SessionDuration, m.Messages, m.Delivery,
		m.SessionsBehind, m.DependencyErrors, build,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return m
}
