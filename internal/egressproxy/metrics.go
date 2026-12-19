package egressproxy

import "github.com/prometheus/client_golang/prometheus"

// The names of the egress proxy's metrics.
const (
	callsMetricName          = "polder_egress_proxy_calls_total"
	openTunnelsMetricName    = "polder_egress_proxy_open_tunnels"
	tunnelDurationMetricName = "polder_egress_proxy_tunnel_duration_seconds"
	tunnelBytesMetricName    = "polder_egress_proxy_tunnel_bytes_total"
)

// The two directions of a tunnel, as the label "direction" gives them.
const (
	fromAppDirection  = "from_app"
	fromHostDirection = "from_host"
)

// proxyMetrics holds the metrics that a Proxy counts in.
type proxyMetrics struct {
	// calls counts the calls that are over, by the status code of the answer.
	calls *prometheus.CounterVec
	// openTunnels is the number of tunnels that are open.
	openTunnels prometheus.Gauge
	// tunnelDuration holds the duration of each call that got a tunnel.
	tunnelDuration prometheus.Histogram
	// tunnelBytes counts the bytes that the tunnels passed, by direction.
	tunnelBytes *prometheus.CounterVec
}

// newProxyMetrics returns the metrics of a Proxy, and adds them to
// metricsRegisterer.
func newProxyMetrics(metricsRegisterer prometheus.Registerer) proxyMetrics {

	// Security: the two labels hold values that the egress proxy chooses: a
	// status code, and one of the two directions. No label holds the host,
	// which the app chooses. Each new value of a label is one more series that
	// the egress proxy keeps in memory, so an app could otherwise make it run
	// out of memory.
	calls := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: callsMetricName,
		Help: "The number of calls that the egress proxy answered, by status code.",
	}, []string{"code"})

	openTunnels := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: openTunnelsMetricName,
		Help: "The number of tunnels that are open.",
	})

	tunnelDuration := prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: tunnelDurationMetricName,
		Help: "The duration of a call that got a tunnel, in seconds.",
		// The buckets go from a tenth of a second to six hours.
		Buckets: []float64{0.1, 1, 10, 60, 600, 3600, 21600},
	})

	tunnelBytes := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: tunnelBytesMetricName,
		Help: "The number of bytes that the tunnels passed, by direction.",
	}, []string{"direction"})

	metricsRegisterer.MustRegister(calls, openTunnels, tunnelDuration, tunnelBytes)

	return proxyMetrics{
		calls:          calls,
		openTunnels:    openTunnels,
		tunnelDuration: tunnelDuration,
		tunnelBytes:    tunnelBytes,
	}
}
