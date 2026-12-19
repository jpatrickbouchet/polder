package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// readMetricsPage returns the page of metrics of metricsRegistry, as Prometheus reads it.
func readMetricsPage(t *testing.T, metricsRegistry *prometheus.Registry) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	promhttp.HandlerFor(metricsRegistry, promhttp.HandlerOpts{}).ServeHTTP(recorder, request)
	return recorder.Body.String()
}

func TestRequestDurationMetric(t *testing.T) {
	cases := []struct {
		name string
		// method and path are those of the request that the test sends.
		method string
		path   string
		body   string
		// wantSeries is the series that must count one request.
		wantSeries string
	}{
		{
			name:       "a publish that is accepted",
			method:     http.MethodPut,
			path:       "/apps/hello",
			body:       helloBody,
			wantSeries: requestDurationMetricName + `_count{code="202",method="put"} 1`,
		},
		{
			name:       "a path that polder-server does not answer",
			method:     http.MethodGet,
			path:       "/guide",
			wantSeries: requestDurationMetricName + `_count{code="404",method="get"} 1`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			metricsRegistry := prometheus.NewRegistry()
			handler := NewHandler(slog.New(slog.DiscardHandler), metricsRegistry,
				&fakeDeployer{}, testGatewayURL, testConsoleURL, testRegistryPushAddress, testAllowedHostNames)
			request := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			handler.ServeHTTP(httptest.NewRecorder(), request)

			metricsPage := readMetricsPage(t, metricsRegistry)
			if !strings.Contains(metricsPage, c.wantSeries) {
				t.Errorf("the page of metrics does not hold %q:\n%s", c.wantSeries, metricsPage)
			}
		})
	}
}

// Security: checks that a method and a path that a caller chose are in no label. Each new
// value of a label is one more series that polder-server keeps in memory, so a caller could
// otherwise make polder-server run out of memory.
func TestRequestDurationMetricOfAHostileRequest(t *testing.T) {
	metricsRegistry := prometheus.NewRegistry()
	handler := NewHandler(slog.New(slog.DiscardHandler), metricsRegistry,
		&fakeDeployer{}, testGatewayURL, testConsoleURL, testRegistryPushAddress, testAllowedHostNames)
	request := httptest.NewRequest("HOSTILEMETHOD", "/hostile-path", nil)
	handler.ServeHTTP(httptest.NewRecorder(), request)

	metricsPage := readMetricsPage(t, metricsRegistry)
	wantSeries := requestDurationMetricName + `_count{code="404",method="unknown"} 1`
	if !strings.Contains(metricsPage, wantSeries) {
		t.Errorf("the page of metrics does not hold %q:\n%s", wantSeries, metricsPage)
	}
	for _, hostileText := range []string{"HOSTILEMETHOD", "hostilemethod", "hostile-path"} {
		if strings.Contains(metricsPage, hostileText) {
			t.Errorf("the page of metrics holds %q", hostileText)
		}
	}
}
