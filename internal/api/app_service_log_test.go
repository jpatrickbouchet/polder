package api

import (
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newToolCallRequest returns the request that calls the tool publish_app over MCP, with
// arguments as the tool's arguments, in JSON.
func newToolCallRequest(arguments string) *http.Request {
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` +
		`{"name":"` + publishAppToolName + `","arguments":` + arguments + `}}`
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(call))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	return request
}

// Security: checks that an app's name, an image digest or a contract that is not valid
// is not written in the log. A value that is not valid can be as long as the request. A
// caller could then write large lines, which fill the node's disk and hide the lines
// that matter. The test fails when a log line has a member that its case does not
// expect.
func TestLogLineOfAPublishOrAFailure(t *testing.T) {
	cases := []struct {
		name        string
		deployer    Deployer
		request     *http.Request
		wantLevel   string
		wantMessage string
		wantMembers map[string]any
	}{
		{
			name:        "a publish that is accepted",
			deployer:    &fakeDeployer{},
			request:     httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantLevel:   "INFO",
			wantMessage: publishedAppLogMessage,
			wantMembers: map[string]any{
				"app_name":     "hello",
				"image_digest": helloImageDigest,
			},
		},
		{
			name:     "a name that is not valid, over HTTP",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/Bad_Name",
				strings.NewReader(helloBody)),
			wantLevel:   "INFO",
			wantMessage: refusedPublishLogMessage,
			wantMembers: map[string]any{
				"reason": invalidAppNameReason,
			},
		},
		{
			name:     "a name that is not valid, over MCP, where the answer is 200",
			deployer: &fakeDeployer{},
			request: newToolCallRequest(`{"name":"Not Valid","image_digest":"` +
				helloImageDigest + `","contract":` + helloContract + `}`),
			wantLevel:   "INFO",
			wantMessage: refusedPublishLogMessage,
			wantMembers: map[string]any{
				"reason": invalidAppNameReason,
			},
		},
		{
			name:     "a body that is not JSON",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello",
				strings.NewReader("hello")),
			wantLevel:   "INFO",
			wantMessage: refusedPublishLogMessage,
			wantMembers: map[string]any{
				"reason": unexpectedBodyReason,
			},
		},
		{
			name:     "a body that is too large",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello",
				strings.NewReader(strings.Repeat(" ", maxBodyBytes+1))),
			wantLevel:   "INFO",
			wantMessage: refusedPublishLogMessage,
			wantMembers: map[string]any{
				"reason": bodyTooLargeReason,
			},
		},
		{
			name:     "a body with no image digest",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello",
				strings.NewReader(`{"contract": `+helloContract+`}`)),
			wantLevel:   "INFO",
			wantMessage: refusedPublishLogMessage,
			wantMembers: map[string]any{
				"reason": missingMemberReason,
			},
		},
		{
			name:     "an image digest that is not valid",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(
				`{"image_digest": "polder-app-hello:1", "contract": `+helloContract+`}`)),
			wantLevel:   "INFO",
			wantMessage: refusedPublishLogMessage,
			wantMembers: map[string]any{
				"app_name": "hello",
				"reason":   invalidImageDigestReason,
			},
		},
		{
			name:     "a contract that the egress proxy refuses",
			deployer: &fakeDeployer{},
			request: httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(
				`{"image_digest": "`+helloImageDigest+`", "contract": `+contractWithAPath+`}`)),
			wantLevel:   "INFO",
			wantMessage: refusedPublishLogMessage,
			wantMembers: map[string]any{
				"app_name": "hello",
				"reason":   refusedContractReason,
			},
		},
		{
			name:        "a publish that the cluster refuses",
			deployer:    &fakeDeployer{deployError: errors.New("the fake cluster is down")},
			request:     httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantLevel:   "ERROR",
			wantMessage: refusedDeployLogMessage,
			wantMembers: map[string]any{
				"app_name":     "hello",
				"image_digest": helloImageDigest,
				"error":        "the fake cluster is down",
			},
		},
		{
			name:        "a publish that waits for approval",
			deployer:    &fakeDeployer{appStatuses: notPublishedHelloAppStatuses},
			request:     httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantLevel:   "INFO",
			wantMessage: waitingPublishLogMessage,
			wantMembers: map[string]any{
				"app_name":           "hello",
				"image_digest":       helloImageDigest,
				"publish_request_id": helloPublishRequestID,
			},
		},
		{
			name:        "a publish whose list of PublishRequests the cluster does not give",
			deployer:    &fakeDeployer{publishRequestListError: errors.New("the fake cluster is down")},
			request:     httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantLevel:   "ERROR",
			wantMessage: failedPublishRequestListLogMessage,
			wantMembers: map[string]any{
				"app_name": "hello",
				"error":    "the fake cluster is down",
			},
		},
		{
			name: "a publish whose PublishRequest the cluster does not delete",
			deployer: &fakeDeployer{
				publishRequests:           newHelloPublishRequests(helloAppSpec),
				publishRequestDeleteError: errors.New("the fake cluster is down"),
			},
			request:     httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantLevel:   "ERROR",
			wantMessage: failedPublishRequestDeleteLogMessage,
			wantMembers: map[string]any{
				"app_name":           "hello",
				"publish_request_id": helloPublishRequestID,
				"error":              "the fake cluster is down",
			},
		},
		{
			name:        "a publish for which the cluster does not give what was published",
			deployer:    &fakeDeployer{readError: errors.New("the fake cluster is down")},
			request:     httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantLevel:   "ERROR",
			wantMessage: failedAppReadLogMessage,
			wantMembers: map[string]any{
				"app_name": "hello",
				"error":    "the fake cluster is down",
			},
		},
		{
			name: "a publish whose PublishRequest the cluster does not create",
			deployer: &fakeDeployer{
				appStatuses:               notPublishedHelloAppStatuses,
				publishRequestCreateError: errors.New("the fake cluster is down"),
			},
			request:     httptest.NewRequest(http.MethodPut, "/apps/hello", strings.NewReader(helloBody)),
			wantLevel:   "ERROR",
			wantMessage: failedPublishRequestCreateLogMessage,
			wantMembers: map[string]any{
				"app_name": "hello",
				"error":    "the fake cluster is down",
			},
		},
		{
			name:        "a status that the cluster does not give",
			deployer:    &fakeDeployer{readError: errors.New("the fake cluster is down")},
			request:     httptest.NewRequest(http.MethodGet, "/apps/hello", nil),
			wantLevel:   "ERROR",
			wantMessage: failedStatusReadLogMessage,
			wantMembers: map[string]any{
				"app_name": "hello",
				"error":    "the fake cluster is down",
			},
		},
		{
			name: "a status whose list of PublishRequests the cluster does not give",
			deployer: &fakeDeployer{
				appStatuses:             runningHelloAppStatuses,
				publishRequestListError: errors.New("the fake cluster is down"),
			},
			request:     httptest.NewRequest(http.MethodGet, "/apps/hello", nil),
			wantLevel:   "ERROR",
			wantMessage: failedStatusReadLogMessage,
			wantMembers: map[string]any{
				"app_name": "hello",
				"error":    "the fake cluster is down",
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			allLogLines := answerAndReadLogLines(t, c.deployer, c.request)

			logLines := keepLogLines(allLogLines, c.wantMessage)
			if len(logLines) != 1 {
				t.Fatalf("got %d lines with the message %q, want 1: %v",
					len(logLines), c.wantMessage, allLogLines)
			}
			logLine := logLines[0]
			if logLine["level"] != c.wantLevel {
				t.Errorf("got the level %v, want %s", logLine["level"], c.wantLevel)
			}
			// What is left after these three is what the line says about the app.
			delete(logLine, "time")
			delete(logLine, "level")
			delete(logLine, "msg")
			if !maps.Equal(logLine, c.wantMembers) {
				t.Errorf("got the members %v, want %v", logLine, c.wantMembers)
			}
		})
	}
}
