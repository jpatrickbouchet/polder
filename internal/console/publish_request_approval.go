package console

import (
	"context"
	"errors"
	"net/http"
)

// The sentences that the console answers with when an approval or a refusal fails.
const (
	failedApprovalSentence = "Polder could not finish the approval. Go back, then approve again."
	failedRefusalSentence  = "Polder could not delete the request. Go back, then refuse again."
)

// serveApprovePublishRequest answers POST /console/approvals/PUBLISH_REQUEST_ID/approve.
// It passes the approval to the PublishRequestApprover, then redirects the browser to the
// page of the app, with 303, so that a reload of that page does not approve a second
// time. A PublishRequest that is not found gets 404, with the page that says so. An
// approval that fails gets 502.
func (h pageHandlers) serveApprovePublishRequest(w http.ResponseWriter, r *http.Request) {
	appName, found, err := h.publishRequestApprover.ApprovePublishRequest(
		r.Context(), r.PathValue("publishRequestID"))
	if err != nil {
		writeFailedApprovalOrRefusal(w, r, failedApprovalSentence)
		return
	}
	if !found {
		h.writePage(w, http.StatusNotFound, "publish-request-not-found-page.html", nil)
		return
	}
	http.Redirect(w, r, "/console/apps/"+appName, http.StatusSeeOther)
}

// serveRefusePublishRequest answers POST /console/approvals/PUBLISH_REQUEST_ID/refuse. It
// passes the refusal of that PublishRequest to the PublishRequestApprover, then redirects
// the browser to the list of apps, with 303. A PublishRequest that does not exist gets
// the same redirect. A refusal that fails gets 502.
func (h pageHandlers) serveRefusePublishRequest(w http.ResponseWriter, r *http.Request) {
	err := h.publishRequestApprover.RefusePublishRequest(
		r.Context(), r.PathValue("publishRequestID"))
	if err != nil {
		writeFailedApprovalOrRefusal(w, r, failedRefusalSentence)
		return
	}
	http.Redirect(w, r, "/console/apps", http.StatusSeeOther)
}

// writeFailedApprovalOrRefusal answers a request whose approval or refusal failed, with
// 502 and sentence. It writes no log line, because the PublishRequestApprover of
// polder-server writes the line of each failure. A request that its caller left gets 499.
func writeFailedApprovalOrRefusal(w http.ResponseWriter, r *http.Request, sentence string) {
	if errors.Is(r.Context().Err(), context.Canceled) {
		w.WriteHeader(statusClientClosedRequest)
		return
	}
	http.Error(w, sentence, http.StatusBadGateway)
}
