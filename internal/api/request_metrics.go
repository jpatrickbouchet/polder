package api

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// requestDurationMetricName is the name of the metric that holds the duration of the
// requests.
const requestDurationMetricName = "http_request_duration_seconds"

// newRequestDurationMiddleware returns the middleware that measures the time that next
// takes to answer each request. It adds one metric to metricsRegisterer, a histogram
// with two labels: the method of the request and the status code of the answer.
func newRequestDurationMiddleware(
	metricsRegisterer prometheus.Registerer,
	next http.Handler,
) http.Handler {
	// Security: no label holds a text that a caller chose, such as the path. The
	// middleware of the library turns a method that it does not know into "unknown".
	// Each new value of a label is one more series that polder-server keeps in memory, so
	// a caller could otherwise make polder-server run out of memory.
	labelNames := []string{"method", "code"}
	requestDuration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: requestDurationMetricName,
		Help: "The time that polder-server took to answer an HTTP request, in seconds.",
	}, labelNames)
	metricsRegisterer.MustRegister(requestDuration)
	return promhttp.InstrumentHandlerDuration(requestDuration, next)
}
