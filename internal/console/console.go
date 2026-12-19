// Package console serves the console: the pages that show the apps to a person with a
// browser.
package console

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"path"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// assetFiles holds the console's assets, embedded in the program: its stylesheet, its
// fonts and the licences of the fonts.
//
//go:embed assets
var assetFiles embed.FS

// assetFileTypes holds the media type of each kind of asset, found by the file's
// extension. The image of polder-server has no table of media types, so Go would not know
// the type of a font.
var assetFileTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

// templateFiles holds the templates of the console's pages, embedded in the program.
//
//go:embed templates/*.html
var templateFiles embed.FS

// templates holds one parsed template per page of the console, found by the file's
// name. The file bar-and-menu.html holds the bar and the menu that every page shows, and
// the file publish-request-buttons.html the two buttons of the page of a PublishRequest.
var templates = template.Must(template.ParseFS(templateFiles, "templates/*.html"))

// The sentences that the console answers with when it cannot show a page. None repeats
// what the path of the HTTP request holds: an app name, or the ID of a PublishRequest.
const (
	appNotFoundSentence     = "This app does not exist."
	failedAppReadSentence   = "Polder could not read the apps. Load the page again."
	failedPageBuildSentence = "Polder could not build the page."
)

// The messages of the log lines that the console writes.
const (
	failedAppReadLogMessage   = "the cluster did not give what the console shows"
	failedPageBuildLogMessage = "polder-server did not build a page of the console"
	failedAnswerLogMessage    = "polder-server did not write an answer"
)

// statusClientClosedRequest is the status code of a request that its caller left before
// the answer. HTTP defines no code for it, and 499 is the one that nginx introduced.
const statusClientClosedRequest = 499

// An AppReader lists the apps and the PublishRequests. It reads the AppSpec and the status
// of an app, and a PublishRequest. The program polder-server uses a
// *deploy.KubernetesDeployer, which reads them from Kubernetes.
type AppReader interface {
	ListAppNames(ctx context.Context) ([]string, error)
	ReadAppSpec(ctx context.Context, appName string) (deploy.AppSpec, error)
	ReadAppStatus(ctx context.Context, appName string) (deploy.AppStatus, error)
	ReadPublishRequest(
		ctx context.Context,
		publishRequestID string,
	) (publishRequest deploy.PublishRequest, found bool, err error)
	ListPublishRequests(ctx context.Context) ([]deploy.PublishRequest, error)
}

// A PublishRequestApprover carries out what a person decides about a PublishRequest. For
// an approval, it publishes the app of the PublishRequest, deletes every PublishRequest
// that names that app and returns the name of the app. The found result reports whether
// the PublishRequest exists. For a refusal, it deletes the PublishRequest, and one that
// does not exist is not an error. The program polder-server uses the one of internal/api,
// which writes a log line for each failure.
type PublishRequestApprover interface {
	ApprovePublishRequest(
		ctx context.Context,
		publishRequestID string,
	) (appName string, found bool, err error)
	RefusePublishRequest(ctx context.Context, publishRequestID string) error
}

// pageHandlers holds what the functions that answer a request to the console need.
type pageHandlers struct {
	logger    *slog.Logger
	appReader AppReader
	// publishRequestApprover carries out an approval and a refusal.
	publishRequestApprover PublishRequestApprover
	// gatewayURL is the URL of the gateway, from which the URL of an app is built.
	gatewayURL *url.URL
}

// NewHandler returns the handler of the console, which answers every path under
// /console/. It serves the list of apps at /console/apps, the page of one app at
// /console/apps/APP_NAME, the page of one PublishRequest at
// /console/approvals/PUBLISH_REQUEST_ID, and the console's assets at /console/assets/. It
// redirects /console/ to the list of apps. It reads the apps and the PublishRequests with
// appReader, and writes its log lines with logger. It builds the URL of an app from
// gatewayURL. It passes the approval of a PublishRequest, at POST
// /console/approvals/PUBLISH_REQUEST_ID/approve, and its refusal, at POST
// /console/approvals/PUBLISH_REQUEST_ID/refuse, to publishRequestApprover.
func NewHandler(
	logger *slog.Logger,
	appReader AppReader,
	publishRequestApprover PublishRequestApprover,
	gatewayURL *url.URL,
) http.Handler {
	handlers := pageHandlers{
		logger:                 logger,
		appReader:              appReader,
		publishRequestApprover: publishRequestApprover,
		gatewayURL:             gatewayURL,
	}
	mux := http.NewServeMux()
	mux.Handle("GET /console/{$}", http.RedirectHandler("/console/apps", http.StatusFound))
	mux.HandleFunc("GET /console/apps", handlers.serveAppList)
	mux.HandleFunc("GET /console/apps/{appName}", handlers.serveAppPage)
	mux.HandleFunc("GET /console/approvals/{publishRequestID}", handlers.servePublishRequestPage)
	mux.HandleFunc("POST /console/approvals/{publishRequestID}/approve",
		handlers.serveApprovePublishRequest)
	mux.HandleFunc("POST /console/approvals/{publishRequestID}/refuse",
		handlers.serveRefusePublishRequest)
	mux.HandleFunc("GET /console/assets/{assetFilePath...}", serveAssetFile)
	return mux
}

// writeFailedAppRead answers a request whose read of the cluster failed with err. The answer
// is 502, and the log gets a line of level ERROR with err and logAttributes. A request
// that its caller left is not a failure of the cluster: its answer is 499, and the log
// gets no such line.
func (h pageHandlers) writeFailedAppRead(
	w http.ResponseWriter,
	r *http.Request,
	err error,
	logAttributes ...any,
) {
	if errors.Is(r.Context().Err(), context.Canceled) {
		w.WriteHeader(statusClientClosedRequest)
		return
	}
	h.logger.Error(failedAppReadLogMessage, append(logAttributes, "error", err)...)
	http.Error(w, failedAppReadSentence, http.StatusBadGateway)
}

// serveAssetFile answers GET /console/assets/ASSET_FILE_PATH with that asset. A path that
// names a folder, or a file of another kind, gets 404.
func serveAssetFile(w http.ResponseWriter, r *http.Request) {
	assetFilePath := r.PathValue("assetFilePath")
	contentType, known := assetFileTypes[path.Ext(assetFilePath)]
	if !known {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	http.ServeFileFS(w, r, assetFiles, "assets/"+assetFilePath)
}

// writePage answers a request with the status code statusCode, and with the page that
// the template called templateFilename builds from pageData. When the template fails, the
// answer is 500, with a sentence.
func (h pageHandlers) writePage(
	w http.ResponseWriter,
	statusCode int,
	templateFilename string,
	pageData any,
) {
	// The page is built whole before it is sent, so that an error never sends half a page.
	var page bytes.Buffer
	if err := templates.ExecuteTemplate(&page, templateFilename, pageData); err != nil {
		h.logger.Error(failedPageBuildLogMessage, "error", err)
		http.Error(w, failedPageBuildSentence, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// The browser keeps no copy of the page, so that a page never shows an old phase.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(statusCode)
	// An error here goes to the log. The status code is already sent, so the caller
	// cannot get another answer.
	if _, err := page.WriteTo(w); err != nil {
		h.logger.Error(failedAnswerLogMessage, "error", err)
	}
}
