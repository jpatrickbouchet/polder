package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Security: protection against DNS rebinding. A request whose Host header holds a name
// that polder-server does not answer at must get 403, and must not reach the console,
// the API or the MCP server. Without this, a page of a hostile site that points its name
// at polder-server reads the console and publishes apps. The test fails when a Host
// header that must be refused passes, or when one that must pass is refused.
func TestHostCheck(t *testing.T) {
	cases := []struct {
		name       string
		hostHeader string
		wantCode   int
	}{
		{
			name:       "an IPv4 address with a port",
			hostHeader: "172.18.0.2:30090",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "an IPv6 address with a port",
			hostHeader: "[::1]:8900",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "an IPv6 address with no port",
			hostHeader: "[::1]",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "localhost",
			hostHeader: "localhost:8900",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "a name of the list",
			hostHeader: "polder-control-plane:30090",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "a name of the list, in upper case",
			hostHeader: "POLDER-CONTROL-PLANE:30090",
			wantCode:   http.StatusNoContent,
		},
		{
			name:       "a name that is not in the list",
			hostHeader: "hostile.example:8900",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "a name that ends with a name of the list",
			hostHeader: "hostile-polder-control-plane:30090",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "a name under localhost",
			hostHeader: "hostile.localhost:8900",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "no Host header",
			hostHeader: "",
			wantCode:   http.StatusForbidden,
		},
	}

	// The next handler answers 204, which the middleware never does.
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := newHostCheckMiddleware([]string{"Polder-Control-Plane"}, next)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/console/apps", nil)
			request.Host = c.hostHeader
			handler.ServeHTTP(recorder, request)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}
		})
	}
}

// Security: the three entry points of polder-server are behind the check of the Host
// header. The test fails when a path answers a request with a hostile Host header with
// another status code than 403.
func TestEveryEntryPointChecksTheHostHeader(t *testing.T) {
	paths := []string{"/", "/apps/hello", "/mcp", "/console/apps"}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, path, nil)
			request.Host = "hostile.example:8900"
			newTestHandler(&fakeDeployer{}).ServeHTTP(recorder, request)

			if recorder.Code != http.StatusForbidden {
				t.Errorf("got status %d, want %d", recorder.Code, http.StatusForbidden)
			}
		})
	}
}
