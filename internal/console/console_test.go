package console

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// testGatewayURL is the URL of the gateway in the tests.
var testGatewayURL = &url.URL{Scheme: "http", Host: "localhost:8901"}

// The image digest and the contract of the app hello, and a contract that the egress
// proxy refuses.
const (
	helloImageDigest  = "sha256:2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae"
	helloContract     = `{ "schema_version": 1, "egress": [{ "destination": "api.github.com" }] }`
	contractWithAPath = `{"schema_version": 1, "egress": [{"destination": "api.github.com/users"}]}`
)

// newTestHandler returns the handler of the console for a test that reads no log line.
// Its logger writes nothing.
func newTestHandler(appReader AppReader) http.Handler {
	// The handler gets no PublishRequestApprover, so it cannot answer an approval.
	return NewHandler(slog.New(slog.DiscardHandler), appReader, nil, testGatewayURL)
}

func TestConsoleRootPathRedirectsToTheListOfApps(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/console/", nil)
	newTestHandler(&fakeAppReader{}).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusFound {
		t.Errorf("got status %d, want %d", recorder.Code, http.StatusFound)
	}
	if got := recorder.Header().Get("Location"); got != "/console/apps" {
		t.Errorf("got the header Location %q, want %q", got, "/console/apps")
	}
}

func TestServeAssetFile(t *testing.T) {
	cases := []struct {
		name            string
		path            string
		wantCode        int
		wantContentType string
	}{
		{
			name:            "the stylesheet",
			path:            "/console/assets/console.css",
			wantCode:        http.StatusOK,
			wantContentType: "text/css; charset=utf-8",
		},
		{
			name:            "a font",
			path:            "/console/assets/fonts/JetBrainsMono-Variable.woff2",
			wantCode:        http.StatusOK,
			wantContentType: "font/woff2",
		},
		{
			name:            "the licence of a font",
			path:            "/console/assets/fonts/OFL-JetBrainsMono.txt",
			wantCode:        http.StatusOK,
			wantContentType: "text/plain; charset=utf-8",
		},
		{
			name:            "a file that does not exist",
			path:            "/console/assets/missing.css",
			wantCode:        http.StatusNotFound,
			wantContentType: "text/plain; charset=utf-8",
		},
		{
			name:            "a folder",
			path:            "/console/assets/fonts/",
			wantCode:        http.StatusNotFound,
			wantContentType: "text/plain; charset=utf-8",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, c.path, nil)
			newTestHandler(nil).ServeHTTP(recorder, request)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}
			if got := recorder.Header().Get("Content-Type"); got != c.wantContentType {
				t.Errorf("got the Content-Type %q, want %q", got, c.wantContentType)
			}
		})
	}
}

// Checks that a request that its caller left gets 499 and writes no log line. A browser
// that stops the load of a page cancels its request, and the read of the apps then
// fails, though the cluster is fine. Without this, each stopped load writes a line of
// level ERROR, and the lines of a real failure of the cluster are hidden among them. The
// test fails when the answer is another status code, or when the log holds a line.
func TestConsoleWritesNoLogLineForARequestThatItsCallerLeft(t *testing.T) {
	paths := []string{"/console/apps", "/console/apps/hello", "/console/approvals/hello-x7k2p"}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			appReader := &fakeAppReader{listError: context.Canceled, readError: context.Canceled}
			appReader.publishRequestReadError = context.Canceled
			var logOutput bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logOutput, nil))
			canceledContext, cancel := context.WithCancel(context.Background())
			cancel()
			request := httptest.NewRequest(http.MethodGet, path, nil).WithContext(canceledContext)
			recorder := httptest.NewRecorder()
			NewHandler(logger, appReader, nil, testGatewayURL).ServeHTTP(recorder, request)

			if recorder.Code != statusClientClosedRequest {
				t.Errorf("got status %d, want %d", recorder.Code, statusClientClosedRequest)
			}
			if logOutput.Len() != 0 {
				t.Errorf("got the log output %q, want no line", logOutput.String())
			}
		})
	}
}
