package console

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/jpatrickbouchet/polder/internal/deploy"
	"github.com/jpatrickbouchet/polder/internal/egressproxy"
)

// imageDigestStartLength is the number of characters that a row of the page of a
// PublishRequest shows of an image digest. For a valid digest, they are "sha256:" and
// the 12 characters after it.
const imageDigestStartLength = len("sha256:") + 12

// ImageDigestStart returns the first characters of the app's image digest, which fit in a
// row beside those of another digest. It returns a shorter text whole.
func (a appPageData) ImageDigestStart() string {
	digestCharacters := []rune(a.ImageDigest)
	return string(digestCharacters[:min(len(digestCharacters), imageDigestStartLength)])
}

// An unpublishedAppPageData holds what the page of a PublishRequest shows when the app is
// not published: the ID of the PublishRequest, for the addresses of the two buttons, and
// the app that the PublishRequest asks to publish.
type unpublishedAppPageData struct {
	PublishRequestID string
	RequestedApp     appPageData
}

// A newVersionPageData holds what the page of a PublishRequest shows when the app is
// already published: the ID of the PublishRequest, the published app, and the app that
// the PublishRequest asks to publish. Its methods give what changes from the published
// app to the requested one.
type newVersionPageData struct {
	PublishRequestID string
	PublishedApp     appPageData
	RequestedApp     appPageData
}

// AddedHosts returns the hosts that the requested app asks to call and that the
// published app may not call, sorted.
func (d newVersionPageData) AddedHosts() []string {
	return listMissingHosts(d.RequestedApp.Hosts, d.PublishedApp.Hosts)
}

// RemovedHosts returns the hosts that the published app may call and that the requested
// app does not ask to call, sorted.
func (d newVersionPageData) RemovedHosts() []string {
	return listMissingHosts(d.PublishedApp.Hosts, d.RequestedApp.Hosts)
}

// HasNewImage reports whether the image digest of the requested app differs from the
// one of the published app.
func (d newVersionPageData) HasNewImage() bool {
	return d.RequestedApp.ImageDigest != d.PublishedApp.ImageDigest
}

// ChangeCount returns the number of rows that the page shows: one for each host that is
// added, one for each host that is removed, and one for the image if it changes.
func (d newVersionPageData) ChangeCount() int {
	changeCount := len(d.AddedHosts()) + len(d.RemovedHosts())
	if d.HasNewImage() {
		changeCount++
	}
	return changeCount
}

// listMissingHosts returns each element of hosts that otherHosts does not hold, in the
// same order.
func listMissingHosts(hosts, otherHosts []string) []string {
	var missingHosts []string
	for _, host := range hosts {
		if !slices.Contains(otherHosts, host) {
			missingHosts = append(missingHosts, host)
		}
	}
	return missingHosts
}

// BuildPublishRequestPageURL returns the URL at which a browser opens the page of the
// PublishRequest whose ID is publishRequestID. It is consoleURL, the URL at which a
// browser reaches the console, followed by "approvals" and the ID. With the console at
// http://127.0.0.1:8900/console/, the page of the PublishRequest hello-x7k2p is at
// http://127.0.0.1:8900/console/approvals/hello-x7k2p.
func BuildPublishRequestPageURL(consoleURL *url.URL, publishRequestID string) *url.URL {
	return consoleURL.JoinPath("approvals", publishRequestID)
}

// servePublishRequestPage answers GET /console/approvals/PUBLISH_REQUEST_ID with the page
// of that PublishRequest. For an app that is not published, the page shows the name of
// the app that the PublishRequest asks to publish, the image digest and the hosts. For a
// published app, the page shows what the PublishRequest changes, and nothing else. An ID
// that is not valid, or a PublishRequest that does not exist, gets 404, with a page that
// says so. A PublishRequest whose app name or contract is not valid gets 500, and a read
// that fails in the cluster gets 502.
func (h pageHandlers) servePublishRequestPage(w http.ResponseWriter, r *http.Request) {
	publishRequestID := r.PathValue("publishRequestID")
	// Security: the log lines below hold the ID only after it is checked. An ID that is
	// not checked can be as long as the HTTP request. A caller could then write large lines,
	// which fill the node's disk and hide the lines that matter.
	if !deploy.IsValidPublishRequestID(publishRequestID) {
		h.writePage(w, http.StatusNotFound, "publish-request-not-found-page.html", nil)
		return
	}
	publishRequest, found, err := h.appReader.ReadPublishRequest(r.Context(), publishRequestID)
	if err != nil {
		h.writeFailedAppRead(w, r, err, "publish_request_id", publishRequestID)
		return
	}
	if !found {
		h.writePage(w, http.StatusNotFound, "publish-request-not-found-page.html", nil)
		return
	}
	requestedApp, err := buildRequestedAppPageData(publishRequest.AppSpec)
	if err != nil {
		h.logger.Error(failedPageBuildLogMessage, "publish_request_id", publishRequestID, "error", err)
		http.Error(w, failedPageBuildSentence, http.StatusInternalServerError)
		return
	}
	publishedApp, published, err := h.readAppPageData(r.Context(), requestedApp.Name)
	if err != nil {
		h.writeFailedAppRead(w, r, err, "publish_request_id", publishRequestID)
		return
	}
	if !published {
		unpublishedApp := unpublishedAppPageData{
			PublishRequestID: publishRequestID,
			RequestedApp:     requestedApp,
		}
		h.writePage(w, http.StatusOK, "publish-request-new-app-page.html", unpublishedApp)
		return
	}
	newVersion := newVersionPageData{
		PublishRequestID: publishRequestID,
		PublishedApp:     publishedApp,
		RequestedApp:     requestedApp,
	}
	h.writePage(w, http.StatusOK, "publish-request-new-version-page.html", newVersion)
}

// buildRequestedAppPageData returns what the page of a PublishRequest shows of the app
// that appSpec describes: the app's name, the image digest and the hosts, sorted. The
// other fields stay empty.
func buildRequestedAppPageData(appSpec deploy.AppSpec) (appPageData, error) {
	// Security: the error of a contract, below, holds the app's name only after it is
	// checked. A person with rights on the cluster can write a PublishRequest object by
	// hand, with a name as long as Kubernetes lets an object be. That error goes to a log
	// line, and long lines fill the node's disk and hide the lines that matter.
	if !deploy.IsValidAppName(appSpec.Name) {
		return appPageData{}, fmt.Errorf("the PublishRequest holds an app name that is not valid")
	}
	contract, err := egressproxy.LoadContract(strings.NewReader(appSpec.ContractJSON))
	if err != nil {
		// Security: the error leaves out the loader's error, which quotes the contract. A
		// contract can be as long as Kubernetes lets an object be, and this error goes to
		// a log line too.
		return appPageData{}, fmt.Errorf(
			"the egress proxy refuses the contract of the PublishRequest for the app %q",
			appSpec.Name)
	}
	return appPageData{
		Name:        appSpec.Name,
		ImageDigest: appSpec.ImageDigest,
		Hosts:       contract.Hosts(),
	}, nil
}
