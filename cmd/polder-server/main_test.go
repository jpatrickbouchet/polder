package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// TestServeRequestsWritesAJSONLine starts a server and stops it at once. The server must
// have written one line, as a JSON object, that says which server listens and where.
func TestServeRequestsWritesAJSONLine(t *testing.T) {
	var logOutput bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logOutput, nil))
	ctx, cancel := context.WithCancel(context.Background())
	// The stop is asked before the start, so the server stops as soon as it listens.
	cancel()

	// Port 0 asks for any free port.
	err := serveRequests(ctx, logger, apiServerName, "127.0.0.1:0", http.NotFoundHandler())
	if err != nil {
		t.Fatalf("serveRequests returned an error: %v", err)
	}

	var line map[string]any
	if err := json.Unmarshal(logOutput.Bytes(), &line); err != nil {
		t.Fatalf("the output %q is not one JSON object: %v", logOutput.String(), err)
	}
	if line["msg"] != "polder-server listens" {
		t.Errorf("the line has the message %q", line["msg"])
	}
	if line["server"] != apiServerName {
		t.Errorf("the line has the server %q, want %q", line["server"], apiServerName)
	}
	listenAddress, _ := line["listen_address"].(string)
	if !strings.HasPrefix(listenAddress, "127.0.0.1:") || listenAddress == "127.0.0.1:0" {
		t.Errorf("the line has the listen address %q, want the port that was taken",
			listenAddress)
	}
}

func TestMetricsHandler(t *testing.T) {
	metricsRegistry := prometheus.NewRegistry()
	metricsRegistry.MustRegister(collectors.NewGoCollector())
	metricsHandler := newMetricsHandler(slog.New(slog.DiscardHandler), metricsRegistry)

	cases := []struct {
		name       string
		path       string
		wantCode   int
		wantInBody string
	}{
		{
			name:       "the metrics, with one of the Go runtime",
			path:       "/metrics",
			wantCode:   http.StatusOK,
			wantInBody: "\ngo_goroutines ",
		},
		{
			name:     "another path",
			path:     "/",
			wantCode: http.StatusNotFound,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, c.path, nil)
			metricsHandler.ServeHTTP(recorder, request)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}
			body, err := io.ReadAll(recorder.Body)
			if err != nil {
				t.Fatalf("reading the body: %v", err)
			}
			if !strings.Contains(string(body), c.wantInBody) {
				t.Errorf("the body does not hold %q", c.wantInBody)
			}
		})
	}
}

// Security: a request whose request line and headers pass maxHeaderBytes must get the
// status code 431 and must not reach the handler, which writes the method and the path
// in a log line. A caller could otherwise write lines of 1 MiB, which fill the node's
// disk and hide the lines that matter. The test fails when the server has no limit of
// its own. A refused request has twice the limit, because Go's server lets 4096 bytes
// more than its limit pass.
func TestHTTPServerRefusesALargeRequestHeader(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	server := httptest.NewUnstartedServer(nil)
	server.Config = newHTTPServer(slog.New(slog.DiscardHandler), okHandler)
	server.Start()
	defer server.Close()

	cases := []struct {
		name        string
		method      string
		path        string
		headerValue string
		wantCode    int
	}{
		{
			name:     "a path of half the limit reaches the handler",
			method:   http.MethodGet,
			path:     "/" + strings.Repeat("a", maxHeaderBytes/2),
			wantCode: http.StatusOK,
		},
		{
			name:     "a path of twice the limit",
			method:   http.MethodGet,
			path:     "/" + strings.Repeat("a", 2*maxHeaderBytes),
			wantCode: http.StatusRequestHeaderFieldsTooLarge,
		},
		{
			name:     "a method of twice the limit",
			method:   strings.Repeat("A", 2*maxHeaderBytes),
			path:     "/",
			wantCode: http.StatusRequestHeaderFieldsTooLarge,
		},
		{
			name:        "a header of twice the limit",
			method:      http.MethodGet,
			path:        "/",
			headerValue: strings.Repeat("a", 2*maxHeaderBytes),
			wantCode:    http.StatusRequestHeaderFieldsTooLarge,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			request, err := http.NewRequest(c.method, server.URL+c.path, nil)
			if err != nil {
				t.Fatalf("building the request: %v", err)
			}
			request.Header.Set("Cookie", c.headerValue)
			response, err := server.Client().Do(request)
			if err != nil {
				t.Fatalf("sending the request: %v", err)
			}
			defer response.Body.Close()

			if response.StatusCode != c.wantCode {
				t.Errorf("got status %d, want %d", response.StatusCode, c.wantCode)
			}
		})
	}
}

func TestReadAllowedHostNames(t *testing.T) {
	cases := []struct {
		name                 string
		allowedHostNamesText string
		wantHostNames        []string
		// wantInError is a text that the error must hold. An empty one wants no error.
		wantInError string
	}{
		{
			name:                 "no name",
			allowedHostNamesText: "",
		},
		{
			name:                 "one name",
			allowedHostNamesText: "polder-control-plane",
			wantHostNames:        []string{"polder-control-plane"},
		},
		{
			name:                 "two names",
			allowedHostNamesText: "polder-control-plane,polder.example",
			wantHostNames:        []string{"polder-control-plane", "polder.example"},
		},
		{
			name:                 "a name with a port",
			allowedHostNamesText: "polder.example:8900",
			wantInError:          `not a host name: "polder.example:8900"`,
		},
		{
			name:                 "a URL",
			allowedHostNamesText: "http://polder.example",
			wantInError:          `not a host name: "http://polder.example"`,
		},
		{
			name:                 "an empty name between two commas",
			allowedHostNamesText: "polder-control-plane,,polder.example",
			wantInError:          `not a host name: ""`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hostNames, err := readAllowedHostNames(c.allowedHostNamesText)

			if c.wantInError == "" && err != nil {
				t.Fatalf("got the error %v, want none", err)
			}
			if c.wantInError != "" && (err == nil || !strings.Contains(err.Error(), c.wantInError)) {
				t.Fatalf("got the error %v, want one that holds %q", err, c.wantInError)
			}
			if !slices.Equal(hostNames, c.wantHostNames) {
				t.Errorf("got the host names %v, want %v", hostNames, c.wantHostNames)
			}
		})
	}
}
