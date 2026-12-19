package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// callTool starts the backend with deployer, calls one tool over MCP as a coding
// assistant does, and returns the tool's result.
func callTool(
	t *testing.T,
	deployer Deployer,
	toolName string,
	arguments map[string]any,
) *mcp.CallToolResult {
	t.Helper()
	backend := httptest.NewServer(newTestHandler(deployer))
	t.Cleanup(backend.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "dev"}, nil)
	transport := &mcp.StreamableClientTransport{Endpoint: backend.URL + "/mcp"}
	session, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("connecting to /mcp: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	parameters := &mcp.CallToolParams{Name: toolName, Arguments: arguments}
	result, err := session.CallTool(context.Background(), parameters)
	if err != nil {
		t.Fatalf("calling the tool %s: %v", toolName, err)
	}
	return result
}

// readText returns the text of a tool's result.
func readText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if len(result.Content) != 1 {
		t.Fatalf("the result has %d parts, want 1", len(result.Content))
	}
	textContent, isText := result.Content[0].(*mcp.TextContent)
	if !isText {
		t.Fatalf("the result holds %T, want text", result.Content[0])
	}
	return textContent.Text
}

func TestMCPReadGuide(t *testing.T) {
	result := callTool(t, &fakeDeployer{}, readGuideToolName, nil)

	if result.IsError {
		t.Errorf("the tool refused the call: %s", readText(t, result))
	}
	got := readText(t, result)
	if !strings.HasPrefix(got, "# How to write an app for Polder\n") {
		t.Errorf("the tool did not return the guide, but %q", got)
	}
	// The guide gives the push command with the registry's push address.
	wantCommand := "docker push " + testRegistryPushAddress + "/apps/APP_NAME:1\n"
	if !strings.Contains(got, wantCommand) {
		t.Errorf("the guide does not hold the command %q", wantCommand)
	}
	if strings.Contains(got, registryPushAddressMark) {
		t.Errorf("the guide still holds the mark %s", registryPushAddressMark)
	}
}

func TestMCPPublishApp(t *testing.T) {
	fake := &fakeDeployer{}
	result := callTool(t, fake, publishAppToolName, map[string]any{
		"name":         "hello",
		"image_digest": helloImageDigest,
		"contract": map[string]any{
			"schema_version": 1,
			"egress":         []any{map[string]any{"destination": "api.github.com"}},
		},
	})

	if result.IsError {
		t.Errorf("the tool refused the call: %s", readText(t, result))
	}
	wantText := fmt.Sprintf(publishedAppSentence, "hello")
	if got := readText(t, result); got != wantText {
		t.Errorf("got the text %q, want %q", got, wantText)
	}
	// The contract reaches Deploy with its keys in the order of the alphabet.
	wantAppSpec := deploy.AppSpec{
		Name:         "hello",
		ImageDigest:  helloImageDigest,
		ContractJSON: `{"egress":[{"destination":"api.github.com"}],"schema_version":1}`,
	}
	if fake.receivedAppSpec != wantAppSpec {
		t.Errorf("Deploy received %+v, want %+v", fake.receivedAppSpec, wantAppSpec)
	}
}

// The tool publish_app must answer a publish that waits with a sentence that holds the
// URL of the page where a person approves. Without the URL, the person does not know
// where to approve. The test fails when the tool gives another text or calls Deploy.
func TestMCPPublishAppThatWaits(t *testing.T) {
	fake := &fakeDeployer{appStatuses: notPublishedHelloAppStatuses}
	result := callTool(t, fake, publishAppToolName, map[string]any{
		"name":         "hello",
		"image_digest": helloImageDigest,
		"contract": map[string]any{
			"schema_version": 1,
			"egress":         []any{map[string]any{"destination": "api.github.com"}},
		},
	})

	if result.IsError {
		t.Errorf("the tool refused the call: %s", readText(t, result))
	}
	wantText := fmt.Sprintf(waitingPublishSentence, "hello",
		"http://127.0.0.1:8900/console/approvals/"+helloPublishRequestID)
	if got := readText(t, result); got != wantText {
		t.Errorf("got the text %q, want %q", got, wantText)
	}
	if fake.receivedAppSpec != (deploy.AppSpec{}) {
		t.Errorf("Deploy received %+v, want no call", fake.receivedAppSpec)
	}
}

func TestMCPReadAppStatus(t *testing.T) {
	fake := &fakeDeployer{
		appStatuses: map[string]deploy.AppStatus{"hello": {
			Phase:  deploy.AppPhaseStarting,
			Reason: "the latest version of the app is not ready yet",
		}},
		appSpecs:        map[string]deploy.AppSpec{"hello": helloAppSpec},
		publishRequests: newHelloPublishRequests(helloAppSpec),
	}
	result := callTool(t, fake, readAppStatusToolName, map[string]any{"name": "hello"})

	if result.IsError {
		t.Errorf("the tool refused the call: %s", readText(t, result))
	}
	wantText := `{"approval_url":"http://127.0.0.1:8900/console/approvals/` +
		helloPublishRequestID + `","hosts":["api.github.com"],` +
		`"image_digest":"` + helloImageDigest + `","name":"hello","phase":"starting",` +
		`"reason":"the latest version of the app is not ready yet",` +
		`"url":"http://hello.localhost:8901"}`
	if got := readText(t, result); got != wantText {
		t.Errorf("got the text %s, want %s", got, wantText)
	}
}

// The tool read_app_status must give an empty list of hosts, and not null, for a
// published app whose contract the egress proxy refuses. A coding assistant compares that
// list with the hosts of its contract. The test fails when the text holds no empty list.
func TestMCPReadAppStatusOfAnAppWithARefusedContract(t *testing.T) {
	fake := &fakeDeployer{
		appStatuses: map[string]deploy.AppStatus{"hello": {Phase: deploy.AppPhaseRunning}},
		appSpecs: map[string]deploy.AppSpec{"hello": {
			Name:         "hello",
			ImageDigest:  helloImageDigest,
			ContractJSON: contractWithAPath,
		}},
	}
	result := callTool(t, fake, readAppStatusToolName, map[string]any{"name": "hello"})

	if result.IsError {
		t.Errorf("the tool refused the call: %s", readText(t, result))
	}
	if got := readText(t, result); !strings.Contains(got, `"hosts":[]`) {
		t.Errorf("got the text %s, want an empty list of hosts", got)
	}
}

// The tool read_app_status must give the phase "waiting for approval", in these words,
// for an app that the cluster does not have and that a PublishRequest names.
func TestMCPReadAppStatusOfAnAppThatWaitsForApproval(t *testing.T) {
	fake := &fakeDeployer{
		appStatuses: map[string]deploy.AppStatus{"hello": {
			Phase: deploy.AppPhaseDoesNotExist,
		}},
		publishRequests: newHelloPublishRequests(helloAppSpec),
	}
	result := callTool(t, fake, readAppStatusToolName, map[string]any{"name": "hello"})

	if result.IsError {
		t.Errorf("the tool refused the call: %s", readText(t, result))
	}
	wantText := `{"approval_url":"http://127.0.0.1:8900/console/approvals/` +
		helloPublishRequestID + `","hosts":[],"image_digest":"","name":"hello",` +
		`"phase":"waiting for approval",` +
		`"reason":"a person has not approved the hosts of the app yet",` +
		`"url":"http://hello.localhost:8901"}`
	if got := readText(t, result); got != wantText {
		t.Errorf("got the text %s, want %s", got, wantText)
	}
}

func TestMCPRefusesACall(t *testing.T) {
	cases := []struct {
		name      string
		toolName  string
		arguments map[string]any
		appStatus deploy.AppStatus
		wantError string
	}{
		{
			name:      "a name that is not valid",
			toolName:  readAppStatusToolName,
			arguments: map[string]any{"name": "Bad_Name"},
			wantError: invalidAppNameSentence,
		},
		{
			name:      "an app that is not published",
			toolName:  readAppStatusToolName,
			arguments: map[string]any{"name": "hello"},
			appStatus: deploy.AppStatus{Phase: deploy.AppPhaseDoesNotExist},
			wantError: appNotPublishedSentence,
		},
		{
			name:     "an empty image digest",
			toolName: publishAppToolName,
			arguments: map[string]any{
				"name":         "hello",
				"image_digest": "",
				"contract":     map[string]any{"schema_version": 1},
			},
			wantError: invalidImageDigestSentence,
		},
		{
			name:     "a contract that the egress proxy refuses",
			toolName: publishAppToolName,
			arguments: map[string]any{
				"name":         "hello",
				"image_digest": helloImageDigest,
				"contract":     map[string]any{"schema_version": 2},
			},
			wantError: fmt.Sprintf(refusedContractSentence, "schema version 2 is not supported"),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := &fakeDeployer{appStatuses: map[string]deploy.AppStatus{"hello": c.appStatus}}
			result := callTool(t, fake, c.toolName, c.arguments)

			if !result.IsError {
				t.Errorf("the tool accepted the call")
			}
			if got := readText(t, result); got != c.wantError {
				t.Errorf("got the error %q, want %q", got, c.wantError)
			}
			if result.StructuredContent != nil {
				t.Errorf("the refusal holds a status: %v", result.StructuredContent)
			}
			if fake.receivedAppSpec != (deploy.AppSpec{}) {
				t.Errorf("Deploy received %+v, want no call", fake.receivedAppSpec)
			}
		})
	}
}

// Security: the cross-origin protection covers /mcp. A cross-origin POST, which is how a
// web page would call a tool, gets 403.
func TestCrossOriginMCPCallIsRefused(t *testing.T) {
	recorder := httptest.NewRecorder()
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_guide"}}`
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(call))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	newTestHandler(&fakeDeployer{}).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Errorf("got status %d, want %d", recorder.Code, http.StatusForbidden)
	}
}
