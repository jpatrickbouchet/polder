package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

func TestPublishesMetric(t *testing.T) {
	cases := []struct {
		name     string
		deployer Deployer
		// request is the request that the test sends. A nil request sends nothing.
		request *http.Request
		// The four numbers that the page of metrics must give after the request.
		wantPublished int
		wantWaiting   int
		wantRefused   int
		wantFailed    int
	}{
		{
			name:     "no publish yet",
			deployer: &fakeDeployer{},
		},
		{
			name:          "a publish that is accepted",
			deployer:      &fakeDeployer{},
			request:       httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantPublished: 1,
		},
		{
			name:     "a name that is not valid, over HTTP",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/Bad_Name",
				strings.NewReader(helloBody)),
			wantRefused: 1,
		},
		{
			name:     "a name that is not valid, over MCP, where the answer is 200",
			deployer: &fakeDeployer{},
			request: newToolCallRequest(`{"name":"Not Valid","image_digest":"` +
				helloImageDigest + `","contract":` + helloContract + `}`),
			wantRefused: 1,
		},
		{
			name:        "a publish that waits for approval",
			deployer:    &fakeDeployer{appStatuses: notPublishedHelloAppStatuses},
			request:     httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantWaiting: 1,
		},
		{
			name:     "a body that is not JSON",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello",
				strings.NewReader("hello")),
			wantRefused: 1,
		},
		{
			name:     "a body that is too large",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello",
				strings.NewReader(strings.Repeat(" ", maxBodyBytes+1))),
			wantRefused: 1,
		},
		{
			name:     "a body with no image digest",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello",
				strings.NewReader(`{"contract": `+helloContract+`}`)),
			wantRefused: 1,
		},
		{
			name:     "a contract that the egress proxy refuses",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(
				`{"image_digest": "`+helloImageDigest+`", "contract": `+contractWithAPath+`}`)),
			wantRefused: 1,
		},
		{
			name:       "a publish that the cluster refuses",
			deployer:   &fakeDeployer{deployError: errors.New("the fake cluster is down")},
			request:    httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantFailed: 1,
		},
		{
			name:       "a publish whose list of PublishRequests the cluster does not give",
			deployer:   &fakeDeployer{publishRequestListError: errors.New("the fake cluster is down")},
			request:    httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantFailed: 1,
		},
		{
			name: "a publish whose PublishRequest the cluster does not delete",
			deployer: &fakeDeployer{
				publishRequests:           newHelloPublishRequests(helloAppSpec),
				publishRequestDeleteError: errors.New("the fake cluster is down"),
			},
			request:    httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantFailed: 1,
		},
		{
			name:     "a read of a status, which is not a publish",
			deployer: &fakeDeployer{},
			request:  httptest.NewRequest(http.MethodGet, "/apps/hello", nil),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			metricsRegistry := prometheus.NewRegistry()
			handler := NewHandler(slog.New(slog.DiscardHandler), metricsRegistry,
				c.deployer, testGatewayURL, testConsoleURL, testRegistryPushAddress, testAllowedHostNames)
			if c.request != nil {
				handler.ServeHTTP(httptest.NewRecorder(), c.request)
			}

			metricsPage := readMetricsPage(t, metricsRegistry)
			wantNumbers := map[string]int{
				publishedResult: c.wantPublished,
				waitingResult:   c.wantWaiting,
				refusedResult:   c.wantRefused,
				failedResult:    c.wantFailed,
			}
			for result, wantNumber := range wantNumbers {
				wantSeries := fmt.Sprintf("\n%s{result=%q} %d\n",
					publishesMetricName, result, wantNumber)
				if !strings.Contains(metricsPage, wantSeries) {
					t.Errorf("the page of metrics does not hold %q", wantSeries)
				}
			}
		})
	}
}
