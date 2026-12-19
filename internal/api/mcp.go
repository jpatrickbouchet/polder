package api

import (
	"context"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// guideFile is the file guide.md, embedded in the program. It explains to a coding
// assistant how to write an app and how to publish it.
//
//go:embed guide.md
var guideFile string

// registryPushAddressMark is the text that stands for the registry's push address in
// guide.md.
const registryPushAddressMark = "REGISTRY_PUSH_ADDRESS"

// buildGuide returns the guide that a coding assistant reads: the text of guide.md, with
// registryPushAddress in the place of each mark.
func buildGuide(registryPushAddress string) string {
	return strings.ReplaceAll(guideFile, registryPushAddressMark, registryPushAddress)
}

// The names of the three tools.
const (
	readGuideToolName     = "read_guide"
	publishAppToolName    = "publish_app"
	readAppStatusToolName = "read_app_status"
)

// The sentences that a coding assistant reads: what each tool does, and the answer to a
// publish. In publishedAppSentence, %s stands for the app's name. In
// waitingPublishSentence, the first %s stands for the app's name and the second for the
// URL of the page where a person approves.
const (
	readGuideDescription = "Returns the guide: how to write an app for Polder, and its " +
		"contract. Read it before writing an app."
	publishAppDescription = "Publishes an app. Polder starts it behind an egress proxy " +
		"that applies its contract. Push the app's image to Polder's registry first, as " +
		"the guide says. When the contract declares a host that is new for the app, " +
		"Polder publishes nothing yet, and the tool returns the URL of the page where a " +
		"person approves. The tool returns before the app runs. Call read_app_status " +
		"after it."
	readAppStatusDescription = "Returns the phase of an app: waiting for approval, " +
		"starting, running or cannot start. It gives the reason for that phase, and the " +
		"URL at which a browser opens the app once it runs. For a published app, it " +
		"gives the image digest of the published version, and the hosts that its " +
		"contract declares. When a new app or a new version of an app waits for " +
		"approval, the tool also gives the URL of the page where a person approves or " +
		"refuses it."
	publishedAppSentence = "Polder accepted the app %s, and it is starting. Call " +
		"read_app_status to know when it runs."
	waitingPublishSentence = "Polder did not publish the app %s yet. Its contract declares " +
		"a host that is new for the app. Give the URL %s to the person you work for, who " +
		"approves or refuses on that page. Polder publishes the app when the person " +
		"approves. Until the person decides, read_app_status gives approval_url."
)

// A publishAppInput mirrors the arguments of the tool publish_app.
type publishAppInput struct {
	Name        string         `json:"name" jsonschema:"the name of the app"`
	ImageDigest string         `json:"image_digest" jsonschema:"the digest of the app's image"`
	Contract    map[string]any `json:"contract" jsonschema:"the app's contract, as in the guide"`
}

// A readAppStatusInput mirrors the arguments of the tool read_app_status.
type readAppStatusInput struct {
	Name string `json:"name" jsonschema:"the name of the app"`
}

// mcpTools holds what the three tools need to answer a call.
type mcpTools struct {
	appService appService
	// guide is the text that the tool read_guide returns.
	guide string
}

// newMCPHandler returns the handler of /mcp, where a coding assistant calls Polder's
// tools over MCP. It keeps no session: each request stands alone.
func newMCPHandler(tools mcpTools) http.Handler {
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "polder", Version: "dev"}, nil)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        readGuideToolName,
		Description: readGuideDescription,
	}, tools.callReadGuide)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        publishAppToolName,
		Description: publishAppDescription,
	}, tools.callPublishApp)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        readAppStatusToolName,
		Description: readAppStatusDescription,
	}, tools.callReadAppStatus)
	return mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return mcpServer },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)
}

// callReadGuide answers the tool read_guide with the guide, in Markdown.
func (t mcpTools) callReadGuide(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input struct{},
) (*mcp.CallToolResult, any, error) {
	return newTextResult(t.guide), nil, nil
}

// callPublishApp answers the tool publish_app. It does not wait for the app to run. When
// the publish waits for a person's approval, the answer gives the URL of the page. A
// refusal reaches the assistant as an error of the tool, with the refusal's sentence.
func (t mcpTools) callPublishApp(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input publishAppInput,
) (*mcp.CallToolResult, any, error) {
	// Deterministic writes the contract's keys in one order. The same contract then
	// always gives the same text, and Kubernetes does not start a new egress proxy for it.
	contractJSON, err := json.Marshal(input.Contract, json.Deterministic(true))
	if err != nil {
		return nil, nil, fmt.Errorf("writing the contract as JSON: %w", err)
	}
	appSpec := deploy.AppSpec{
		Name:         input.Name,
		ImageDigest:  input.ImageDigest,
		ContractJSON: string(contractJSON),
	}
	approvalURL, appRefusal := t.appService.publishApp(ctx, appSpec)
	if appRefusal != nil {
		return nil, nil, errors.New(appRefusal.sentence)
	}
	if approvalURL != "" {
		waitingText := fmt.Sprintf(waitingPublishSentence, input.Name, approvalURL)
		return newTextResult(waitingText), nil, nil
	}
	return newTextResult(fmt.Sprintf(publishedAppSentence, input.Name)), nil, nil
}

// callReadAppStatus answers the tool read_app_status with the same JSON as
// GET /apps/APP_NAME. A refusal reaches the assistant as an error of the tool.
func (t mcpTools) callReadAppStatus(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input readAppStatusInput,
) (*mcp.CallToolResult, appStatusBody, error) {
	statusBody, appStatusRefusal := t.appService.readAppStatus(ctx, input.Name)
	if appStatusRefusal != nil {
		return nil, appStatusBody{}, errors.New(appStatusRefusal.sentence)
	}
	return nil, statusBody, nil
}

// newTextResult returns the result of a tool that answers with text.
func newTextResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}
