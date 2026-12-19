package console

import (
	"context"
	"net/http"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// serveAppPage answers GET /console/apps/APP_NAME with the page of the app called APP_NAME.
// The page says when a PublishRequest asks to publish a new version of the app. An app
// name that is not valid, or an app that does not exist, gets 404.
func (h pageHandlers) serveAppPage(w http.ResponseWriter, r *http.Request) {
	appName := r.PathValue("appName")
	// Security: the log line below holds the app's name only after it is checked. A name
	// that is not checked can be as long as the request. A caller could then write large
	// lines, which fill the node's disk and hide the lines that matter.
	if !deploy.IsValidAppName(appName) {
		http.Error(w, appNotFoundSentence, http.StatusNotFound)
		return
	}
	app, found, err := h.readAppPageData(r.Context(), appName)
	if err != nil {
		h.writeFailedAppRead(w, r, err, "app_name", appName)
		return
	}
	if !found {
		http.Error(w, appNotFoundSentence, http.StatusNotFound)
		return
	}
	app.WaitingPublishRequestID, err = h.readPublishRequestID(r.Context(), appName)
	if err != nil {
		h.writeFailedAppRead(w, r, err, "app_name", appName)
		return
	}
	h.writePage(w, http.StatusOK, "app-page.html", app)
}

// readPublishRequestID returns the ID of the PublishRequest that
// FindWaitingPublishRequestID chooses for the app called appName, or "" when it chooses
// none.
func (h pageHandlers) readPublishRequestID(ctx context.Context, appName string) (string, error) {
	publishRequests, err := h.appReader.ListPublishRequests(ctx)
	if err != nil {
		return "", err
	}
	return FindWaitingPublishRequestID(publishRequests, appName), nil
}

// FindWaitingPublishRequestID returns the ID of the first PublishRequest of
// publishRequests that names the app called appName, or "" when none does. It skips a
// PublishRequest whose ID or contract is not valid, because its page cannot show it.
func FindWaitingPublishRequestID(publishRequests []deploy.PublishRequest, appName string) string {
	for _, publishRequest := range publishRequests {
		if publishRequest.AppSpec.Name != appName ||
			!deploy.IsValidPublishRequestID(publishRequest.ID) {
			continue
		}
		if _, err := buildRequestedAppPageData(publishRequest.AppSpec); err != nil {
			continue
		}
		return publishRequest.ID
	}
	return ""
}
