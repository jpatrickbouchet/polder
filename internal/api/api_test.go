package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jpatrickbouchet/polder/internal/deploy"
	"github.com/jpatrickbouchet/polder/internal/egressproxy"
)

func TestOtherRequests(t *testing.T) {
	cases := []struct {
		name     string
		method   string
		path     string
		wantCode int
	}{
		{
			name:     "another method on an app",
			method:   http.MethodDelete,
			path:     "/apps/hello",
			wantCode: http.StatusMethodNotAllowed,
		},
		{
			name:     "a GET on the address that approves a PublishRequest",
			method:   http.MethodGet,
			path:     "/console/approvals/hello-x7k2p/approve",
			wantCode: http.StatusMethodNotAllowed,
		},
		{
			name:     "a GET on the address that refuses a PublishRequest",
			method:   http.MethodGet,
			path:     "/console/approvals/hello-x7k2p/refuse",
			wantCode: http.StatusMethodNotAllowed,
		},
		{
			name:     "a path under an app",
			method:   http.MethodGet,
			path:     "/apps/hello/more",
			wantCode: http.StatusNotFound,
		},
		{
			name:     "the guide, which is given over MCP only",
			method:   http.MethodGet,
			path:     "/guide",
			wantCode: http.StatusNotFound,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(c.method, c.path, nil)
			newTestHandler(nil).ServeHTTP(recorder, request)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}
		})
	}
}

func TestRootPathRedirectsToTheConsole(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	newTestHandler(nil).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusFound {
		t.Errorf("got status %d, want %d", recorder.Code, http.StatusFound)
	}
	if got := recorder.Header().Get("Location"); got != "/console/" {
		t.Errorf("got the header Location %q, want %q", got, "/console/")
	}
}

// Security: cross-origin protection against cross-site request forgery (CSRF). A web
// page of another origin, open in the maker's browser, must not be able to publish an
// app. A browser marks a cross-origin request with the header Sec-Fetch-Site or the
// header Origin, and a page cannot change them. The test sends a publish with each
// header. It expects 403, and no call to the deployer.
func TestCrossOriginPublishIsRefused(t *testing.T) {
	cases := []struct {
		name        string
		headerName  string
		headerValue string
	}{
		{
			name:        "the header Sec-Fetch-Site says cross-site",
			headerName:  "Sec-Fetch-Site",
			headerValue: "cross-site",
		},
		{
			name:        "the header Origin names another origin than the backend",
			headerName:  "Origin",
			headerValue: "https://other.example",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := &fakeDeployer{}
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody))
			request.Header.Set(c.headerName, c.headerValue)
			newTestHandler(fake).ServeHTTP(recorder, request)

			if recorder.Code != http.StatusForbidden {
				t.Errorf("got status %d, want %d", recorder.Code, http.StatusForbidden)
			}
			if fake.receivedAppSpec != (deploy.AppSpec{}) {
				t.Errorf("Deploy received %+v, want no call", fake.receivedAppSpec)
			}
		})
	}
}

// Security: cross-origin protection against cross-site request forgery (CSRF), on the
// two addresses of the console that approve and refuse a PublishRequest. A web page of
// another origin, open in a person's browser, must not be able to approve one, which
// publishes an app, or to refuse one. The test sends each POST with the header
// Sec-Fetch-Site of a cross-site request. It expects 403, and the PublishRequest kept.
// The same POST from the console's own origin must get 303 and delete the
// PublishRequest. That proves that only the protection stops the first POST.
func TestCrossOriginApprovalAndRefusalAreRefused(t *testing.T) {
	wantCodes := map[string]int{
		"cross-site":  http.StatusForbidden,
		"same-origin": http.StatusSeeOther,
	}
	for _, action := range []string{"approve", "refuse"} {
		for fetchSite, wantCode := range wantCodes {
			t.Run(action+" from "+fetchSite, func(t *testing.T) {
				fake := &fakeDeployer{publishRequests: newHelloPublishRequests(helloAppSpec)}
				request := httptest.NewRequest(http.MethodPost,
					"/console/approvals/"+helloPublishRequestID+"/"+action, nil)
				request.Header.Set("Sec-Fetch-Site", fetchSite)
				recorder := httptest.NewRecorder()
				newTestHandler(fake).ServeHTTP(recorder, request)

				_, kept := fake.publishRequests[helloPublishRequestID]
				wantKept := wantCode == http.StatusForbidden
				if recorder.Code != wantCode || kept != wantKept {
					t.Errorf("got status %d and the PublishRequest kept: %t, want %d and %t",
						recorder.Code, kept, wantCode, wantKept)
				}
			})
		}
	}
}

// jsonBlock matches a block of JSON in the guide's Markdown.
var jsonBlock = regexp.MustCompile("(?s)```json\n(.*?)```")

// The guide shows a contract to the assistant. The egress proxy must accept what the guide
// shows.
func TestGuideShowsAContractTheEgressProxyAccepts(t *testing.T) {
	blocks := jsonBlock.FindAllStringSubmatch(guideFile, -1)
	if len(blocks) != 1 {
		t.Fatalf("the guide has %d blocks of JSON, want 1", len(blocks))
	}

	contract, err := egressproxy.LoadContract(strings.NewReader(blocks[0][1]))
	if err != nil {
		t.Fatalf("the egress proxy refuses the guide's contract: %v", err)
	}
	if !contract.Allows("api.github.com") {
		t.Error("the guide's contract does not allow api.github.com")
	}
}

// Security: every answer under /console/ carries the security headers, a refusal
// included. Without them, a text that reached a page could load a script, and another
// site could show the console in a frame. The test fails if one header is missing or
// holds another value.
func TestConsoleAnswersCarryTheSecurityHeaders(t *testing.T) {
	wantHeaders := map[string]string{
		"Content-Security-Policy": "default-src 'none'; style-src 'self'; font-src 'self'; " +
			"base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
	}
	paths := []string{
		"/console/",
		"/console/apps",
		"/console/assets/console.css",
		"/console/missing",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, path, nil)
			newTestHandler(&fakeDeployer{}).ServeHTTP(recorder, request)

			for headerName, wantValue := range wantHeaders {
				if got := recorder.Header().Get(headerName); got != wantValue {
					t.Errorf("got the header %s %q, want %q", headerName, got, wantValue)
				}
			}
		})
	}
}

// exampleAppContractFilepath is the path of the contract of the example app, from the
// folder of this package.
const exampleAppContractFilepath = "../../examples/python-app/polder.contract.json"

// Checks that the egress proxy accepts the contract of the example app, and that the
// contract names api.github.com and no other host. The README publishes the example app
// with that contract, and the app's page calls api.github.com as its declared host. With
// another contract, a person who follows the README gets a refused publish, or a page
// whose two calls are refused.
func TestEgressProxyAcceptsTheContractOfTheExampleApp(t *testing.T) {
	contractJSON, err := os.ReadFile(exampleAppContractFilepath)
	if err != nil {
		t.Fatal(err)
	}

	contract, err := egressproxy.LoadContract(bytes.NewReader(contractJSON))
	if err != nil {
		t.Fatalf("the egress proxy refuses the contract of the example app: %v", err)
	}
	wantHosts := []string{"api.github.com"}
	if got := contract.Hosts(); !slices.Equal(got, wantHosts) {
		t.Errorf("got the hosts %v, want %v", got, wantHosts)
	}
}
