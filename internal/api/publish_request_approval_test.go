package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// helloPublishRequestID is the ID of the PublishRequest that asks to publish the app
// hello.
const helloPublishRequestID = "hello-x7k2p"

// helloAppSpec is the AppSpec of the app hello.
var helloAppSpec = deploy.AppSpec{
	Name:         "hello",
	ImageDigest:  helloImageDigest,
	ContractJSON: helloContract,
}

// newHelloPublishRequests returns the PublishRequests of a fake cluster that holds one,
// which asks to publish the app that appSpec describes.
func newHelloPublishRequests(appSpec deploy.AppSpec) map[string]deploy.PublishRequest {
	return map[string]deploy.PublishRequest{
		helloPublishRequestID: {ID: helloPublishRequestID, AppSpec: appSpec},
	}
}

// newTestAppService returns an appService that uses deployer, and that writes its log
// lines to logOutput, each one as a JSON object.
func newTestAppService(deployer Deployer, logOutput *bytes.Buffer) appService {
	return appService{
		logger:           slog.New(slog.NewJSONHandler(logOutput, nil)),
		publishesCounter: newPublishesCounter(prometheus.NewRegistry()),
		deployer:         deployer,
		gatewayURL:       testGatewayURL,
	}
}

// listErrorLogLines returns the lines of level ERROR that logOutput holds, each one
// without its time and its level.
func listErrorLogLines(t *testing.T, logOutput *bytes.Buffer) []map[string]any {
	t.Helper()
	var errorLogLines []map[string]any
	for _, logLine := range readLogLines(t, logOutput) {
		if logLine["level"] == "ERROR" {
			delete(logLine, "time")
			delete(logLine, "level")
			errorLogLines = append(errorLogLines, logLine)
		}
	}
	return errorLogLines
}

// Security: checks that RefusePublishRequest returns errPublishRequestNotRefused itself
// when the cluster does not delete the PublishRequest, and never the cluster's error.
// The cluster's error names addresses and objects of the cluster, and an answer of
// polder-server that repeated it would show how the cluster is built. The test fails
// when RefusePublishRequest returns another error. It fails too when the cluster
// received an app, when a PublishRequest that must stay is deleted, when one that must
// go stays, and when the lines of level ERROR are not those of its case.
func TestRefusePublishRequest(t *testing.T) {
	cases := []struct {
		name                   string
		deployer               *fakeDeployer
		wantError              error
		wantPublishRequestKept bool
		wantErrorLogLines      []map[string]any
	}{
		{
			name:     "a PublishRequest that exists",
			deployer: &fakeDeployer{publishRequests: newHelloPublishRequests(helloAppSpec)},
		},
		{
			name:     "a PublishRequest that does not exist",
			deployer: &fakeDeployer{},
		},
		{
			name: "a PublishRequest that the cluster does not delete",
			deployer: &fakeDeployer{
				publishRequests:           newHelloPublishRequests(helloAppSpec),
				publishRequestDeleteError: errors.New("the fake cluster is down"),
			},
			wantError:              errPublishRequestNotRefused,
			wantPublishRequestKept: true,
			wantErrorLogLines: []map[string]any{{
				"msg":                failedPublishRequestDeleteLogMessage,
				"publish_request_id": helloPublishRequestID,
				"error":              "the fake cluster is down",
			}},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logOutput bytes.Buffer
			appServiceUnderTest := newTestAppService(c.deployer, &logOutput)
			err := appServiceUnderTest.RefusePublishRequest(
				context.Background(), helloPublishRequestID)

			if err != c.wantError {
				t.Errorf("got the error %v, want %v", err, c.wantError)
			}
			if c.deployer.receivedAppSpec != (deploy.AppSpec{}) {
				t.Errorf("the cluster received the app %+v, want none", c.deployer.receivedAppSpec)
			}
			_, kept := c.deployer.publishRequests[helloPublishRequestID]
			if kept != c.wantPublishRequestKept {
				t.Errorf("the PublishRequest stays: %t, want %t", kept, c.wantPublishRequestKept)
			}
			errorLogLines := listErrorLogLines(t, &logOutput)
			if !slices.EqualFunc(errorLogLines, c.wantErrorLogLines, maps.Equal) {
				t.Errorf("got the lines of level ERROR %v, want %v",
					errorLogLines, c.wantErrorLogLines)
			}
		})
	}
}

// Security: checks that ApprovePublishRequest returns
// errPublishRequestApprovalNotFinished itself when the cluster fails, and never the
// cluster's error, for the reason that TestRefusePublishRequest gives. The test fails
// when ApprovePublishRequest returns another error, another app name or another found
// result than those of its case. It fails too when the cluster received another app
// than the one of its case, when a PublishRequest that must stay is deleted, when one
// that must go stays, and when the lines of level ERROR are not those of its case.
func TestApprovePublishRequest(t *testing.T) {
	clusterError := errors.New("the fake cluster is down")
	appSpecWithInvalidImageDigest := helloAppSpec
	appSpecWithInvalidImageDigest.ImageDigest = "polder-app-hello:1"
	cases := []struct {
		name                   string
		deployer               *fakeDeployer
		wantAppName            string
		wantFound              bool
		wantError              error
		wantReceivedAppSpec    deploy.AppSpec
		wantPublishRequestKept bool
		wantErrorLogLines      []map[string]any
	}{
		{
			name:                "a PublishRequest that exists",
			deployer:            &fakeDeployer{publishRequests: newHelloPublishRequests(helloAppSpec)},
			wantAppName:         "hello",
			wantFound:           true,
			wantReceivedAppSpec: helloAppSpec,
		},
		{
			name:     "a PublishRequest that does not exist",
			deployer: &fakeDeployer{},
		},
		{
			name: "a PublishRequest that the cluster does not give",
			deployer: &fakeDeployer{
				publishRequests:         newHelloPublishRequests(helloAppSpec),
				publishRequestReadError: clusterError,
			},
			wantError:              errPublishRequestApprovalNotFinished,
			wantPublishRequestKept: true,
			wantErrorLogLines: []map[string]any{{
				"msg":                failedPublishRequestReadLogMessage,
				"publish_request_id": helloPublishRequestID,
				"error":              "the fake cluster is down",
			}},
		},
		{
			name: "a PublishRequest whose image digest is not valid",
			deployer: &fakeDeployer{
				publishRequests: newHelloPublishRequests(appSpecWithInvalidImageDigest),
			},
			wantError:              errPublishRequestApprovalNotFinished,
			wantPublishRequestKept: true,
		},
		{
			name: "an app that the cluster does not accept",
			deployer: &fakeDeployer{
				publishRequests: newHelloPublishRequests(helloAppSpec),
				deployError:     clusterError,
			},
			wantError:              errPublishRequestApprovalNotFinished,
			wantReceivedAppSpec:    helloAppSpec,
			wantPublishRequestKept: true,
			wantErrorLogLines: []map[string]any{{
				"msg":          refusedDeployLogMessage,
				"app_name":     "hello",
				"image_digest": helloImageDigest,
				"error":        "the fake cluster is down",
			}},
		},
		{
			name: "a PublishRequest that the cluster does not delete",
			deployer: &fakeDeployer{
				publishRequests:           newHelloPublishRequests(helloAppSpec),
				publishRequestDeleteError: clusterError,
			},
			wantError:              errPublishRequestApprovalNotFinished,
			wantReceivedAppSpec:    helloAppSpec,
			wantPublishRequestKept: true,
			wantErrorLogLines: []map[string]any{{
				"msg":                failedPublishRequestDeleteLogMessage,
				"app_name":           "hello",
				"publish_request_id": helloPublishRequestID,
				"error":              "the fake cluster is down",
			}},
		},
		{
			name: "PublishRequests that the cluster does not list",
			deployer: &fakeDeployer{
				publishRequests:         newHelloPublishRequests(helloAppSpec),
				publishRequestListError: clusterError,
			},
			wantError:              errPublishRequestApprovalNotFinished,
			wantReceivedAppSpec:    helloAppSpec,
			wantPublishRequestKept: true,
			wantErrorLogLines: []map[string]any{{
				"msg":      failedPublishRequestListLogMessage,
				"app_name": "hello",
				"error":    "the fake cluster is down",
			}},
		},
		{
			// The fake cluster lists the PublishRequests in the order of their IDs, and
			// "hello-zzzzz" comes after the approved one. The case fails when the approved
			// PublishRequest is not deleted last: the log line then names the approved one.
			name: "another PublishRequest of the app that the cluster does not delete",
			deployer: &fakeDeployer{
				publishRequests: map[string]deploy.PublishRequest{
					helloPublishRequestID: {ID: helloPublishRequestID, AppSpec: helloAppSpec},
					"hello-zzzzz":         {ID: "hello-zzzzz", AppSpec: helloAppSpec},
				},
				publishRequestDeleteError: clusterError,
			},
			wantError:              errPublishRequestApprovalNotFinished,
			wantReceivedAppSpec:    helloAppSpec,
			wantPublishRequestKept: true,
			wantErrorLogLines: []map[string]any{{
				"msg":                failedPublishRequestDeleteLogMessage,
				"app_name":           "hello",
				"publish_request_id": "hello-zzzzz",
				"error":              "the fake cluster is down",
			}},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logOutput bytes.Buffer
			appServiceUnderTest := newTestAppService(c.deployer, &logOutput)
			appName, found, err := appServiceUnderTest.ApprovePublishRequest(
				context.Background(), helloPublishRequestID)

			if appName != c.wantAppName || found != c.wantFound || err != c.wantError {
				t.Errorf("got %q, %t and the error %v, want %q, %t and the error %v",
					appName, found, err, c.wantAppName, c.wantFound, c.wantError)
			}
			if c.deployer.receivedAppSpec != c.wantReceivedAppSpec {
				t.Errorf("the cluster received the app %+v, want %+v",
					c.deployer.receivedAppSpec, c.wantReceivedAppSpec)
			}
			_, kept := c.deployer.publishRequests[helloPublishRequestID]
			if kept != c.wantPublishRequestKept {
				t.Errorf("the PublishRequest stays: %t, want %t", kept, c.wantPublishRequestKept)
			}
			errorLogLines := listErrorLogLines(t, &logOutput)
			if !slices.EqualFunc(errorLogLines, c.wantErrorLogLines, maps.Equal) {
				t.Errorf("got the lines of level ERROR %v, want %v",
					errorLogLines, c.wantErrorLogLines)
			}
		})
	}
}

// An approval must delete every PublishRequest that names its app, and keep those that
// name another app. A PublishRequest that stayed could be approved after this one, and
// that approval would put an older version of the app back. The test fails when a
// PublishRequest that names the app stays, and when one that names another app is
// deleted.
func TestApprovalDeletesEveryPublishRequestThatNamesItsApp(t *testing.T) {
	otherVersionAppSpec := helloAppSpec
	otherVersionAppSpec.ImageDigest = newVersionImageDigest
	otherAppSpec := helloAppSpec
	otherAppSpec.Name = "other-app"
	fake := &fakeDeployer{publishRequests: map[string]deploy.PublishRequest{
		helloPublishRequestID: {ID: helloPublishRequestID, AppSpec: helloAppSpec},
		"hello-bbbbb":         {ID: "hello-bbbbb", AppSpec: otherVersionAppSpec},
		"other-app-ccccc":     {ID: "other-app-ccccc", AppSpec: otherAppSpec},
	}}
	var logOutput bytes.Buffer
	_, found, err := newTestAppService(fake, &logOutput).ApprovePublishRequest(
		context.Background(), helloPublishRequestID)

	if !found || err != nil {
		t.Errorf("got %t and the error %v, want true and no error", found, err)
	}
	if fake.receivedAppSpec != helloAppSpec {
		t.Errorf("the cluster received the app %+v, want %+v", fake.receivedAppSpec, helloAppSpec)
	}
	gotIDs := slices.Sorted(maps.Keys(fake.publishRequests))
	if wantIDs := []string{"other-app-ccccc"}; !slices.Equal(gotIDs, wantIDs) {
		t.Errorf("the fake cluster holds the PublishRequests %v, want %v", gotIDs, wantIDs)
	}
}

// Security: checks that an appService does not write in the log the ID of a
// PublishRequest when that ID is not valid. Such an ID can be as long as the request. A
// caller could then write large lines, which fill the node's disk and hide the lines
// that matter. The test fails when the appService writes a line for such an ID, or
// returns an error. The fake cluster fails at each read and at each delete, so that an
// ID that reaches the cluster leaves an error and a line. With a read and a delete that
// succeed, the test would pass without the check of the ID.
func TestPublishRequestIDThatIsNotValidLeavesNoLogLine(t *testing.T) {
	clusterError := errors.New("the fake cluster is down")
	fake := &fakeDeployer{
		publishRequestReadError:   clusterError,
		publishRequestDeleteError: clusterError,
	}
	var logOutput bytes.Buffer
	appServiceUnderTest := newTestAppService(fake, &logOutput)
	invalidPublishRequestID := strings.Repeat("Not_Valid", 100)

	err := appServiceUnderTest.RefusePublishRequest(
		context.Background(), invalidPublishRequestID)
	if err != nil {
		t.Errorf("got the error %v, want none", err)
	}
	_, found, err := appServiceUnderTest.ApprovePublishRequest(
		context.Background(), invalidPublishRequestID)
	if found || err != nil {
		t.Errorf("the approval got %t and the error %v, want false and no error", found, err)
	}
	if logOutput.Len() != 0 {
		t.Errorf("got the log lines %s, want none", &logOutput)
	}
}
