package api

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// answerAndReadLogLines sends request to a handler of the backend that uses deployer, and
// returns the log lines that the handler wrote, each one as a JSON object.
func answerAndReadLogLines(
	t *testing.T,
	deployer Deployer,
	request *http.Request,
) []map[string]any {
	t.Helper()
	var logOutput bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logOutput, nil))
	handler := NewHandler(logger, prometheus.NewRegistry(), deployer,
		testGatewayURL, testConsoleURL, testRegistryPushAddress, testAllowedHostNames)
	handler.ServeHTTP(httptest.NewRecorder(), request)
	return readLogLines(t, &logOutput)
}

// readLogLines returns the log lines that logOutput holds, each one as a JSON object.
func readLogLines(t *testing.T, logOutput *bytes.Buffer) []map[string]any {
	t.Helper()
	var logLines []map[string]any
	for lineText := range strings.Lines(logOutput.String()) {
		var logLine map[string]any
		if err := json.Unmarshal([]byte(lineText), &logLine); err != nil {
			t.Fatalf("the line %q is not a JSON object: %v", lineText, err)
		}
		logLines = append(logLines, logLine)
	}
	return logLines
}

// keepLogLines returns the lines of logLines that have message.
func keepLogLines(logLines []map[string]any, message string) []map[string]any {
	var keptLogLines []map[string]any
	for _, logLine := range logLines {
		if logLine["msg"] == message {
			keptLogLines = append(keptLogLines, logLine)
		}
	}
	return keptLogLines
}

func TestOneLogLinePerRequest(t *testing.T) {
	cases := []struct {
		name           string
		deployer       Deployer
		method         string
		path           string
		body           string
		origin         string
		wantLevel      string
		wantStatusCode float64
	}{
		{
			name:           "a publish that is accepted",
			deployer:       &fakeDeployer{},
			method:         http.MethodPut,
			path:           "/apps/hello",
			body:           helloBody,
			wantLevel:      "INFO",
			wantStatusCode: http.StatusAccepted,
		},
		{
			name:           "a path that polder-server does not answer",
			deployer:       &fakeDeployer{},
			method:         http.MethodGet,
			path:           "/guide",
			wantLevel:      "INFO",
			wantStatusCode: http.StatusNotFound,
		},
		{
			name:           "a cross-origin request, which the protection refuses",
			deployer:       &fakeDeployer{},
			method:         http.MethodPut,
			path:           "/apps/hello",
			body:           helloBody,
			origin:         "https://other.example",
			wantLevel:      "INFO",
			wantStatusCode: http.StatusForbidden,
		},
		{
			name:           "a publish that the cluster refuses",
			deployer:       &fakeDeployer{deployError: errors.New("the fake cluster is down")},
			method:         http.MethodPut,
			path:           "/apps/hello",
			body:           helloBody,
			wantLevel:      "ERROR",
			wantStatusCode: http.StatusBadGateway,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			request := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			if c.origin != "" {
				request.Header.Set("Origin", c.origin)
			}
			allLogLines := answerAndReadLogLines(t, c.deployer, request)

			logLines := keepLogLines(allLogLines, answeredRequestLogMessage)
			if len(logLines) != 1 {
				t.Fatalf("got %d lines of a request, want 1: %v", len(logLines), allLogLines)
			}
			logLine := logLines[0]
			if logLine["level"] != c.wantLevel {
				t.Errorf("got the level %v, want %s", logLine["level"], c.wantLevel)
			}
			if logLine["http.request.method"] != c.method {
				t.Errorf("got the method %v, want %s", logLine["http.request.method"], c.method)
			}
			if logLine["url.path"] != c.path {
				t.Errorf("got the path %v, want %s", logLine["url.path"], c.path)
			}
			if logLine["http.response.status_code"] != c.wantStatusCode {
				t.Errorf("got the status code %v, want %v",
					logLine["http.response.status_code"], c.wantStatusCode)
			}
			if _, isNumber := logLine["duration_seconds"].(float64); !isNumber {
				t.Errorf("got the duration %v, want a number", logLine["duration_seconds"])
			}
		})
	}
}

// Security: a log line holds no query string, and a path that holds a line break does not
// forge a second line (log injection). In the request, %0A is a line break.
func TestLogLineOfAHostilePath(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet,
		`/apps/hello%0A{"level":"INFO","msg":"forged"}?token=secret-value`, nil)
	logLines := answerAndReadLogLines(t, &fakeDeployer{}, request)

	if len(logLines) != 1 {
		t.Fatalf("got %d log lines, want 1: %v", len(logLines), logLines)
	}
	wantPath := "/apps/hello\n" + `{"level":"INFO","msg":"forged"}`
	if logLines[0]["url.path"] != wantPath {
		t.Errorf("got the path %q, want %q", logLines[0]["url.path"], wantPath)
	}
	for name, value := range logLines[0] {
		if text, isText := value.(string); isText && strings.Contains(text, "secret-value") {
			t.Errorf("the member %s holds the query string: %q", name, text)
		}
	}
}

// TestStatusRecorder checks the two cases that no request to the backend shows: a handler
// that sets no status code, and a handler that sends a part of its answer at once.
func TestStatusRecorder(t *testing.T) {
	var logOutput bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logOutput, nil))
	flushingHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("the handler could not send its answer at once: %v", err)
		}
	})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	newRequestLogMiddleware(logger, flushingHandler).ServeHTTP(recorder, request)

	if !recorder.Flushed {
		t.Error("the answer was not sent at once")
	}
	if !strings.Contains(logOutput.String(), `"http.response.status_code":200`) {
		t.Errorf("got the line %s, want the status code 200", logOutput.String())
	}
}
