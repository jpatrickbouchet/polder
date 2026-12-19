package api

import "github.com/prometheus/client_golang/prometheus"

// publishesMetricName is the name of the metric that counts the publishes.
const publishesMetricName = "polder_server_publishes_total"

// The four results of a publish, as the label "result" of the metric gives them: the app
// is published, the publish waits for a person's approval, polder-server refused the
// publish, or the cluster failed.
const (
	publishedResult = "published"
	waitingResult   = "waiting"
	refusedResult   = "refused"
	failedResult    = "failed"
)

// newPublishesCounter returns the counter of the publishes, by result, and adds it to
// metricsRegisterer.
func newPublishesCounter(metricsRegisterer prometheus.Registerer) *prometheus.CounterVec {
	publishesCounter := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: publishesMetricName,
		Help: "The number of publishes that polder-server received, by result.",
	}, []string{"result"})
	metricsRegisterer.MustRegister(publishesCounter)
	// Each result starts at 0, so that the page of metrics shows the four of them
	// before the first publish.
	for _, result := range []string{publishedResult, waitingResult, refusedResult, failedResult} {
		publishesCounter.WithLabelValues(result)
	}
	return publishesCounter
}
