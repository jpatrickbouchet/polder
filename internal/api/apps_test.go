package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// testGatewayURL is the URL of the gateway in the tests.
var testGatewayURL = &url.URL{Scheme: "http", Host: "localhost:8901"}

// testConsoleURL is the URL of the console in the tests.
var testConsoleURL = &url.URL{Scheme: "http", Host: "127.0.0.1:8900", Path: "/console/"}

// testRegistryPushAddress is the registry's push address in the tests.
const testRegistryPushAddress = "registry.test:5000"

// testAllowedHostNames holds the host name that httptest gives to every request of a
// test, so that the check of the Host header lets the tests pass.
var testAllowedHostNames = []string{"example.com"}

// newTestHandler returns the handler of the backend for a test that reads neither the
// log lines nor the metrics. Its logger writes nothing.
func newTestHandler(deployer Deployer) http.Handler {
	silentLogger := slog.New(slog.DiscardHandler)
	return NewHandler(silentLogger, prometheus.NewRegistry(), deployer,
		testGatewayURL, testConsoleURL, testRegistryPushAddress, testAllowedHostNames)
}

// A fakeDeployer is a Deployer that talks to no cluster. It keeps the AppSpec and the
// app name that it received. It returns the apps, the statuses, the PublishRequests and
// the errors that the test chose.
type fakeDeployer struct {
	receivedAppSpec deploy.AppSpec
	deployError     error
	receivedAppName string
	// appStatuses holds the status of each app of the fake cluster, by app name.
	// ListAppNames returns its keys, sorted.
	appStatuses map[string]deploy.AppStatus
	// appSpecs holds the AppSpec of each app of the fake cluster, by app name.
	appSpecs  map[string]deploy.AppSpec
	listError error
	// readError is the error of ReadAppStatus, and specReadError the error of ReadAppSpec.
	readError     error
	specReadError error
	// publishRequests holds the PublishRequests of the fake cluster, by ID. A delete
	// removes one from it.
	publishRequests map[string]deploy.PublishRequest
	// publishRequestCreateError is the error of CreatePublishRequest,
	// publishRequestReadError the error of ReadPublishRequest,
	// publishRequestListError the error of ListPublishRequests, and
	// publishRequestDeleteError the error of DeletePublishRequest.
	publishRequestCreateError error
	publishRequestReadError   error
	publishRequestListError   error
	publishRequestDeleteError error
}

func (f *fakeDeployer) Deploy(ctx context.Context, appSpec deploy.AppSpec) error {
	f.receivedAppSpec = appSpec
	return f.deployError
}

func (f *fakeDeployer) ReadAppStatus(
	ctx context.Context,
	appName string,
) (deploy.AppStatus, error) {
	f.receivedAppName = appName
	return f.appStatuses[appName], f.readError
}

func (f *fakeDeployer) ListAppNames(ctx context.Context) ([]string, error) {
	return slices.Sorted(maps.Keys(f.appStatuses)), f.listError
}

// ReadAppSpec returns the AppSpec that the test chose for the app. An app for which the
// test chose none is published with helloContract, so that a publish with that contract
// adds no host.
func (f *fakeDeployer) ReadAppSpec(ctx context.Context, appName string) (deploy.AppSpec, error) {
	if appSpec, chosen := f.appSpecs[appName]; chosen {
		return appSpec, f.specReadError
	}
	return deploy.AppSpec{Name: appName, ContractJSON: helloContract}, f.specReadError
}

// CreatePublishRequest replaces the PublishRequests of the fake cluster with one, which
// holds appSpec. Its ID is helloPublishRequestID.
func (f *fakeDeployer) CreatePublishRequest(
	ctx context.Context,
	appSpec deploy.AppSpec,
) (string, error) {
	if f.publishRequestCreateError != nil {
		return "", f.publishRequestCreateError
	}
	f.publishRequests = newHelloPublishRequests(appSpec)
	return helloPublishRequestID, nil
}

func (f *fakeDeployer) ReadPublishRequest(
	ctx context.Context,
	publishRequestID string,
) (deploy.PublishRequest, bool, error) {
	publishRequest, found := f.publishRequests[publishRequestID]
	return publishRequest, found, f.publishRequestReadError
}

func (f *fakeDeployer) ListPublishRequests(
	ctx context.Context,
) ([]deploy.PublishRequest, error) {
	var publishRequests []deploy.PublishRequest
	for _, publishRequestID := range slices.Sorted(maps.Keys(f.publishRequests)) {
		publishRequests = append(publishRequests, f.publishRequests[publishRequestID])
	}
	return publishRequests, f.publishRequestListError
}

func (f *fakeDeployer) DeletePublishRequest(ctx context.Context, publishRequestID string) error {
	if f.publishRequestDeleteError != nil {
		return f.publishRequestDeleteError
	}
	delete(f.publishRequests, publishRequestID)
	return nil
}

// notPublishedHelloAppStatuses holds the statuses of a fake cluster where the app hello is
// not published. Every host of a publish of hello is then new.
var notPublishedHelloAppStatuses = map[string]deploy.AppStatus{
	"hello": {Phase: deploy.AppPhaseDoesNotExist},
}

// runningHelloAppStatuses holds the statuses of a fake cluster whose one app, hello, runs.
var runningHelloAppStatuses = map[string]deploy.AppStatus{
	"hello": {Phase: deploy.AppPhaseRunning},
}

// readErrorSentence returns the sentence of the refusal that recorder received.
func readErrorSentence(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var answer struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatalf("the body %s is not the JSON of a refusal: %v", recorder.Body, err)
	}
	return answer.Error
}

// The image digest and the contract of the app hello, the body that publishes that app,
// and a contract that the egress proxy refuses.
const (
	helloImageDigest  = "sha256:2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae"
	helloContract     = `{ "schema_version": 1, "egress": [{ "destination": "api.github.com" }] }`
	helloBody         = `{"image_digest": "` + helloImageDigest + `", "contract": ` + helloContract + `}`
	contractWithAPath = `{"schema_version": 1, "egress": [{"destination": "api.github.com/users"}]}`
	// The image digest and the contract of a new version of the app hello. The contract
	// adds one host to helloContract.
	newVersionImageDigest = "sha256:fcde2b2edba56bf408601fb721fe9b5c338d10ee429ea04fae5511b68fbf8fb9"
	newVersionContract    = `{"schema_version": 1, "egress": [
		{"destination": "api.github.com"},
		{"destination": "example.org"}
	]}`
)

func TestPublishApp(t *testing.T) {
	fake := &fakeDeployer{}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody))
	newTestHandler(fake).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusAccepted {
		t.Errorf("got status %d, want %d", recorder.Code, http.StatusAccepted)
	}
	if got := recorder.Header().Get("Location"); got != "/apps/hello" {
		t.Errorf("got the location %q, want %q", got, "/apps/hello")
	}
	wantBody := `{"name":"hello","approval_url":""}`
	if got := recorder.Body.String(); got != wantBody {
		t.Errorf("got the body %s, want %s", got, wantBody)
	}
	// The contract reaches Deploy as it was sent, with the same spaces.
	wantAppSpec := deploy.AppSpec{
		Name:         "hello",
		ImageDigest:  helloImageDigest,
		ContractJSON: helloContract,
	}
	if fake.receivedAppSpec != wantAppSpec {
		t.Errorf("Deploy received %+v, want %+v", fake.receivedAppSpec, wantAppSpec)
	}
}

// Security: checks that a publish whose contract holds a new host sends no app to
// Kubernetes, creates a PublishRequest and answers with the URL of its page. Without that
// wait, an app could call a host that no person approved. The test fails when Deploy is
// called, and when no PublishRequest holds what was sent. TestPublishApp checks that a
// publish with no new host needs no approval.
func TestPublishWaitsForApprovalOfANewHost(t *testing.T) {
	fake := &fakeDeployer{appStatuses: notPublishedHelloAppStatuses}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody))
	newTestHandler(fake).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusAccepted {
		t.Errorf("got status %d, want %d", recorder.Code, http.StatusAccepted)
	}
	wantBody := `{"name":"hello","approval_url":` +
		`"http://127.0.0.1:8900/console/approvals/` + helloPublishRequestID + `"}`
	if got := recorder.Body.String(); got != wantBody {
		t.Errorf("got the body %s, want %s", got, wantBody)
	}
	if fake.receivedAppSpec != (deploy.AppSpec{}) {
		t.Errorf("Deploy received %+v, want no call", fake.receivedAppSpec)
	}
	if got := fake.publishRequests[helloPublishRequestID].AppSpec; got != helloAppSpec {
		t.Errorf("the PublishRequest holds %+v, want %+v", got, helloAppSpec)
	}
}

func TestPublishAppRefusesARequest(t *testing.T) {
	cases := []struct {
		name string
		path string
		body string
		// deployer stays nil in a case that the API must refuse before it calls Deploy.
		deployer  Deployer
		wantCode  int
		wantError string
	}{
		{
			name:      "a name that is not valid",
			path:      "/apps/Bad_Name",
			body:      helloBody,
			wantCode:  http.StatusBadRequest,
			wantError: invalidAppNameSentence,
		},
		{
			name:      "a name of 60 characters",
			path:      "/apps/" + strings.Repeat("a", 60),
			body:      helloBody,
			wantCode:  http.StatusBadRequest,
			wantError: invalidAppNameSentence,
		},
		{
			name:      "a body that is not JSON",
			path:      "/apps/hello",
			body:      "hello",
			wantCode:  http.StatusBadRequest,
			wantError: unexpectedBodySentence,
		},
		// Security: checks that a body larger than maxBodyBytes is refused. A caller could
		// otherwise make polder-server run out of memory. The case fails if polder-server
		// reads such a body whole.
		{
			name:      "a body that is too large",
			path:      "/apps/hello",
			body:      strings.Repeat(" ", maxBodyBytes+1),
			wantCode:  http.StatusRequestEntityTooLarge,
			wantError: bodyTooLargeSentence,
		},
		{
			name:      "a member that Polder does not know",
			path:      "/apps/hello",
			body:      `{"image_digest": "` + helloImageDigest + `", "contract": {}, "replicas": 2}`,
			wantCode:  http.StatusBadRequest,
			wantError: unexpectedBodySentence,
		},
		{
			name:      "no image digest",
			path:      "/apps/hello",
			body:      `{"contract": ` + helloContract + `}`,
			wantCode:  http.StatusBadRequest,
			wantError: missingMemberSentence,
		},
		{
			name:      "an image name in place of the image digest",
			path:      "/apps/hello",
			body:      `{"image_digest": "polder-app-hello:1", "contract": ` + helloContract + `}`,
			wantCode:  http.StatusBadRequest,
			wantError: invalidImageDigestSentence,
		},
		{
			name:      "an image digest with a capital letter",
			path:      "/apps/hello",
			body:      `{"image_digest": "sha256:A` + helloImageDigest[8:] + `", "contract": {}}`,
			wantCode:  http.StatusBadRequest,
			wantError: invalidImageDigestSentence,
		},
		{
			name:      "a contract that the egress proxy refuses",
			path:      "/apps/hello",
			body:      `{"image_digest": "` + helloImageDigest + `", "contract": ` + contractWithAPath + `}`,
			wantCode:  http.StatusBadRequest,
			wantError: fmt.Sprintf(refusedContractSentence, `"api.github.com/users" is not a valid host`),
		},
		{
			name:      "Deploy returns an error",
			path:      "/apps/hello",
			body:      helloBody,
			deployer:  &fakeDeployer{deployError: errors.New("the fake cluster is down")},
			wantCode:  http.StatusBadGateway,
			wantError: failedPublishSentence,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPut, c.path, strings.NewReader(c.body))
			newTestHandler(c.deployer).ServeHTTP(recorder, request)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}
			if got := readErrorSentence(t, recorder); got != c.wantError {
				t.Errorf("got the error %q, want %q", got, c.wantError)
			}
		})
	}
}

// A publish must delete every PublishRequest that names its app, valid or not, and leave
// the PublishRequests that name another app. A PublishRequest that stayed could be
// approved after the publish, and the approval would put an older version of the app
// back.
func TestPublishDeletesThePublishRequestsThatNameItsApp(t *testing.T) {
	otherAppSpec := deploy.AppSpec{
		Name:         "other-app",
		ImageDigest:  helloImageDigest,
		ContractJSON: helloContract,
	}
	invalidHelloAppSpec := deploy.AppSpec{
		Name:         "hello",
		ImageDigest:  "not a digest",
		ContractJSON: contractWithAPath,
	}
	fake := &fakeDeployer{publishRequests: map[string]deploy.PublishRequest{
		"hello-aaaaa":     {ID: "hello-aaaaa", AppSpec: helloAppSpec},
		"hello-bbbbb":     {ID: "hello-bbbbb", AppSpec: invalidHelloAppSpec},
		"other-app-ccccc": {ID: "other-app-ccccc", AppSpec: otherAppSpec},
	}}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody))
	newTestHandler(fake).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusAccepted {
		t.Errorf("got status %d, want %d", recorder.Code, http.StatusAccepted)
	}
	gotIDs := slices.Sorted(maps.Keys(fake.publishRequests))
	if wantIDs := []string{"other-app-ccccc"}; !slices.Equal(gotIDs, wantIDs) {
		t.Errorf("the fake cluster holds the PublishRequests %v, want %v", gotIDs, wantIDs)
	}
	if fake.receivedAppSpec.Name != "hello" {
		t.Errorf("Deploy received the app %q, want %q", fake.receivedAppSpec.Name, "hello")
	}
}

// A publish must send no app to Kubernetes when a PublishRequest that names the app may
// have stayed: the cluster did not list the PublishRequests, or did not delete one. A
// publish that polder-server refuses must delete no PublishRequest. A publish that the
// cluster does not accept leaves the PublishRequests deleted, and publishing again is
// safe. So does a publish that fails at another step after the delete.
func TestPublishThatPublishesNoApp(t *testing.T) {
	clusterError := errors.New("the fake cluster is down")
	cases := []struct {
		name                      string
		body                      string
		publishRequestListError   error
		publishRequestDeleteError error
		publishRequestCreateError error
		appStatuses               map[string]deploy.AppStatus
		readError                 error
		deployError               error
		wantCode                  int
		wantDeployCall            bool
		wantPublishRequestCount   int
	}{
		{
			name:                    "the cluster does not list the PublishRequests",
			body:                    helloBody,
			publishRequestListError: clusterError,
			wantCode:                http.StatusBadGateway,
			wantPublishRequestCount: 1,
		},
		{
			name:                      "the cluster does not delete a PublishRequest",
			body:                      helloBody,
			publishRequestDeleteError: clusterError,
			wantCode:                  http.StatusBadGateway,
			wantPublishRequestCount:   1,
		},
		{
			name:                    "a publish that polder-server refuses",
			body:                    `{"image_digest": "not a digest", "contract": ` + helloContract + `}`,
			wantCode:                http.StatusBadRequest,
			wantPublishRequestCount: 1,
		},
		{
			name:      "the cluster does not give the status of the app",
			body:      helloBody,
			readError: clusterError,
			wantCode:  http.StatusBadGateway,
		},
		{
			name:                      "the cluster does not create a PublishRequest",
			body:                      helloBody,
			appStatuses:               notPublishedHelloAppStatuses,
			publishRequestCreateError: clusterError,
			wantCode:                  http.StatusBadGateway,
		},
		{
			name:           "the cluster does not accept the app",
			body:           helloBody,
			deployError:    clusterError,
			wantCode:       http.StatusBadGateway,
			wantDeployCall: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := &fakeDeployer{
				publishRequests:           newHelloPublishRequests(helloAppSpec),
				publishRequestListError:   c.publishRequestListError,
				publishRequestDeleteError: c.publishRequestDeleteError,
				publishRequestCreateError: c.publishRequestCreateError,
				appStatuses:               c.appStatuses,
				readError:                 c.readError,
				deployError:               c.deployError,
			}
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(c.body))
			newTestHandler(fake).ServeHTTP(recorder, request)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}
			gotDeployCall := fake.receivedAppSpec != (deploy.AppSpec{})
			if gotDeployCall != c.wantDeployCall {
				t.Errorf("Deploy was called: %t, want %t", gotDeployCall, c.wantDeployCall)
			}
			if got := len(fake.publishRequests); got != c.wantPublishRequestCount {
				t.Errorf("the fake cluster holds %d PublishRequests, want %d",
					got, c.wantPublishRequestCount)
			}
		})
	}
}

// The status of a published app must give the image digest and the hosts of the
// published version, and not those of a PublishRequest that names the app. A coding
// assistant reads there whether a person approved a version that waited, and wrong
// hosts would tell it that a refused version runs. The test fails when the status gives
// another digest, or hosts that are not those of the published contract, sorted and in
// lower case.
func TestServeAppStatus(t *testing.T) {
	cases := []struct {
		name string
		// publishedContract is the contract of the published app. An empty one stands
		// for helloContract.
		publishedContract string
		appStatus         deploy.AppStatus
		publishRequests   map[string]deploy.PublishRequest
		wantHosts         []string
		wantApprovalURL   string
	}{
		{
			name:      "an app that runs",
			appStatus: deploy.AppStatus{Phase: deploy.AppPhaseRunning},
			wantHosts: []string{"api.github.com"},
		},
		{
			name: "an app whose contract names two hosts, with upper-case letters",
			publishedContract: `{"schema_version": 1, "egress": [
				{"destination": "Example.org"},
				{"destination": "API.github.com"}
			]}`,
			appStatus: deploy.AppStatus{Phase: deploy.AppPhaseRunning},
			wantHosts: []string{"api.github.com", "example.org"},
		},
		{
			name:              "an app whose contract names no host",
			publishedContract: `{"schema_version": 1, "egress": []}`,
			appStatus:         deploy.AppStatus{Phase: deploy.AppPhaseRunning},
			wantHosts:         []string{},
		},
		{
			name:              "an app whose published contract the egress proxy refuses",
			publishedContract: contractWithAPath,
			appStatus:         deploy.AppStatus{Phase: deploy.AppPhaseCannotStart},
			wantHosts:         []string{},
		},
		{
			name: "an app that is starting",
			appStatus: deploy.AppStatus{
				Phase:  deploy.AppPhaseStarting,
				Reason: "the latest version of the app is not ready yet",
			},
			wantHosts: []string{"api.github.com"},
		},
		{
			name: "an app that cannot start",
			appStatus: deploy.AppStatus{
				Phase:  deploy.AppPhaseCannotStart,
				Reason: "the app cannot start: ErrImageNeverPull: the image is not in the node",
			},
			wantHosts: []string{"api.github.com"},
		},
		{
			name:      "an app that runs, with a PublishRequest that names it and adds a host",
			appStatus: deploy.AppStatus{Phase: deploy.AppPhaseRunning},
			publishRequests: newHelloPublishRequests(deploy.AppSpec{
				Name:         "hello",
				ImageDigest:  newVersionImageDigest,
				ContractJSON: newVersionContract,
			}),
			wantHosts:       []string{"api.github.com"},
			wantApprovalURL: "http://127.0.0.1:8900/console/approvals/" + helloPublishRequestID,
		},
		{
			name:      "an app that runs, with a PublishRequest that names another app",
			appStatus: deploy.AppStatus{Phase: deploy.AppPhaseRunning},
			publishRequests: newHelloPublishRequests(deploy.AppSpec{
				Name:         "other-app",
				ImageDigest:  helloImageDigest,
				ContractJSON: helloContract,
			}),
			wantHosts: []string{"api.github.com"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			publishedAppSpec := helloAppSpec
			if c.publishedContract != "" {
				publishedAppSpec.ContractJSON = c.publishedContract
			}
			fake := &fakeDeployer{
				appStatuses:     map[string]deploy.AppStatus{"hello": c.appStatus},
				appSpecs:        map[string]deploy.AppSpec{"hello": publishedAppSpec},
				publishRequests: c.publishRequests,
			}
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/apps/hello", nil)
			newTestHandler(fake).ServeHTTP(recorder, request)

			if recorder.Code != http.StatusOK {
				t.Errorf("got status %d, want %d", recorder.Code, http.StatusOK)
			}
			if fake.receivedAppName != "hello" {
				t.Errorf("ReadAppStatus received %q, want %q", fake.receivedAppName, "hello")
			}
			var got appStatusBody
			if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
				t.Fatalf("the body %s is not the JSON of a status: %v", recorder.Body, err)
			}
			want := appStatusBody{
				Name:        "hello",
				Phase:       c.appStatus.Phase,
				Reason:      c.appStatus.Reason,
				URL:         "http://hello.localhost:8901",
				ImageDigest: helloImageDigest,
				Hosts:       c.wantHosts,
				ApprovalURL: c.wantApprovalURL,
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got the status %+v, want %+v", got, want)
			}
		})
	}
}

// An app that the cluster does not have, and that a PublishRequest names, must have the
// phase "waiting for approval", with the reason for that phase and the URL of the page of
// the PublishRequest. Its status must give no image digest and no host, because nothing
// is published. The test fails when the status gives those of the PublishRequest.
func TestServeAppStatusOfAnAppThatWaitsForApproval(t *testing.T) {
	fake := &fakeDeployer{
		appStatuses: map[string]deploy.AppStatus{"hello": {
			Phase: deploy.AppPhaseDoesNotExist,
		}},
		publishRequests: newHelloPublishRequests(helloAppSpec),
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/apps/hello", nil)
	newTestHandler(fake).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Errorf("got status %d, want %d", recorder.Code, http.StatusOK)
	}
	var got appStatusBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatalf("the body %s is not the JSON of a status: %v", recorder.Body, err)
	}
	want := appStatusBody{
		Name:        "hello",
		Phase:       "waiting for approval",
		Reason:      "a person has not approved the hosts of the app yet",
		URL:         "http://hello.localhost:8901",
		Hosts:       []string{},
		ApprovalURL: "http://127.0.0.1:8900/console/approvals/" + helloPublishRequestID,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got the status %+v, want %+v", got, want)
	}
}

func TestServeAppStatusRefusesARequest(t *testing.T) {
	cases := []struct {
		name string
		path string
		// deployer stays nil in a case that the API must refuse before it calls
		// ReadAppStatus.
		deployer  Deployer
		wantCode  int
		wantError string
	}{
		{
			name:      "a name that is not valid",
			path:      "/apps/Bad_Name",
			wantCode:  http.StatusBadRequest,
			wantError: invalidAppNameSentence,
		},
		{
			name:      "ReadAppStatus returns an error",
			path:      "/apps/hello",
			deployer:  &fakeDeployer{readError: errors.New("the fake cluster is down")},
			wantCode:  http.StatusBadGateway,
			wantError: failedStatusReadSentence,
		},
		{
			name: "ReadAppSpec returns an error, for a published app",
			path: "/apps/hello",
			deployer: &fakeDeployer{
				appStatuses: map[string]deploy.AppStatus{"hello": {
					Phase: deploy.AppPhaseRunning,
				}},
				specReadError: errors.New("the fake cluster is down"),
			},
			wantCode:  http.StatusBadGateway,
			wantError: failedStatusReadSentence,
		},
		{
			name: "ListPublishRequests returns an error, for an app that the cluster does not have",
			path: "/apps/hello",
			deployer: &fakeDeployer{
				appStatuses: map[string]deploy.AppStatus{"hello": {
					Phase: deploy.AppPhaseDoesNotExist,
				}},
				publishRequestListError: errors.New("the fake cluster is down"),
			},
			wantCode:  http.StatusBadGateway,
			wantError: failedStatusReadSentence,
		},
		{
			name: "an app that the cluster does not have, with a PublishRequest that is not valid",
			path: "/apps/hello",
			deployer: &fakeDeployer{
				appStatuses: map[string]deploy.AppStatus{"hello": {
					Phase: deploy.AppPhaseDoesNotExist,
				}},
				publishRequests: newHelloPublishRequests(deploy.AppSpec{
					Name:         "hello",
					ImageDigest:  helloImageDigest,
					ContractJSON: contractWithAPath,
				}),
			},
			wantCode:  http.StatusNotFound,
			wantError: appNotPublishedSentence,
		},
		{
			name: "an app that is not published",
			path: "/apps/hello",
			deployer: &fakeDeployer{appStatuses: map[string]deploy.AppStatus{"hello": {
				Phase: deploy.AppPhaseDoesNotExist,
			}}},
			wantCode:  http.StatusNotFound,
			wantError: appNotPublishedSentence,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, c.path, nil)
			newTestHandler(c.deployer).ServeHTTP(recorder, request)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}
			if got := readErrorSentence(t, recorder); got != c.wantError {
				t.Errorf("got the error %q, want %q", got, c.wantError)
			}
		})
	}
}

// Security: checks that an answer never holds the error of the cluster, when the cluster
// does not accept an app or does not give a status. That error names addresses and
// objects of the cluster, and a caller could read from it how the cluster is built. The
// test gives the fake cluster an error, and fails when the body of an answer holds it.
func TestAnswerHoldsNoErrorOfTheCluster(t *testing.T) {
	clusterError := errors.New("the fake cluster is down")
	cases := []struct {
		name     string
		deployer Deployer
		request  *http.Request
	}{
		{
			name:     "a publish over HTTP",
			deployer: &fakeDeployer{deployError: clusterError},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello",
				strings.NewReader(helloBody)),
		},
		{
			name:     "a publish over MCP",
			deployer: &fakeDeployer{deployError: clusterError},
			request: newToolCallRequest(`{"name":"hello","image_digest":"` +
				helloImageDigest + `","contract":` + helloContract + `}`),
		},
		{
			name:     "a publish over HTTP, when the list of PublishRequests fails",
			deployer: &fakeDeployer{publishRequestListError: clusterError},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello",
				strings.NewReader(helloBody)),
		},
		{
			name:     "a read of a status over HTTP",
			deployer: &fakeDeployer{readError: clusterError},
			request:  httptest.NewRequest(http.MethodGet, "/apps/hello", nil),
		},
		{
			name: "a read of a status over HTTP, when the list of PublishRequests fails",
			deployer: &fakeDeployer{
				appStatuses:             runningHelloAppStatuses,
				publishRequestListError: clusterError,
			},
			request: httptest.NewRequest(http.MethodGet, "/apps/hello", nil),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			newTestHandler(c.deployer).ServeHTTP(recorder, c.request)

			if body := recorder.Body.String(); strings.Contains(body, clusterError.Error()) {
				t.Errorf("the answer holds the error of the cluster: %s", body)
			}
			if recorder.Body.Len() == 0 {
				t.Error("got an empty answer, want a sentence")
			}
		})
	}
}
