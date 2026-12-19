package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// maxBodyBytes is the largest size that the body of a request may have. It is 1 MiB.
const maxBodyBytes = 1 << 20

// The sentences that refuse the body of a request. Each one says what is wrong and what
// to do.
const (
	bodyTooLargeSentence   = "The body is larger than 1 MiB. Send a smaller body."
	unexpectedBodySentence = "The body is not what Polder expects. Send a JSON object with " +
		"exactly two members, image_digest and contract."
	missingMemberSentence = "The body needs a member image_digest that is not empty, and " +
		"a member contract. Send both."
)

// A publishBody mirrors the JSON body of a request that publishes an app.
type publishBody struct {
	ImageDigest string `json:"image_digest"`
	// Contract holds the contract's text as it was sent, so that the egress proxy reads
	// what its author wrote.
	Contract jsontext.Value `json:"contract"`
}

// A publishAnswerBody mirrors the JSON body that answers a request that publishes an app.
type publishAnswerBody struct {
	Name string `json:"name"`
	// ApprovalURL is the URL of the page of the console where a person approves or
	// refuses the publish. It is empty when the app is published with no approval.
	ApprovalURL string `json:"approval_url"`
}

// An appStatusBody mirrors the JSON body that answers a request for the status of an app.
type appStatusBody struct {
	Name  string          `json:"name"`
	Phase deploy.AppPhase `json:"phase"`
	// Reason says why the app is in that phase. It is empty when the app runs.
	Reason string `json:"reason"`
	// URL is the URL at which a browser opens the app. The app answers there once its
	// phase is "running".
	URL string `json:"url"`
	// ImageDigest is the image digest of the published version of the app. It is empty
	// when the app is not published.
	ImageDigest string `json:"image_digest"`
	// Hosts holds the hosts of the contract of the published version. It is empty when
	// the app is not published, when that contract holds no host, and when the egress
	// proxy refuses that contract. A version that waits for approval changes neither
	// ImageDigest nor Hosts.
	Hosts []string `json:"hosts"`
	// ApprovalURL is the URL of the page of the console where a person approves or
	// refuses the PublishRequest that names the app. It is empty when none names it.
	ApprovalURL string `json:"approval_url"`
}

// appHandlers holds what the functions servePublishApp and serveAppStatus need to answer
// a request.
type appHandlers struct {
	appService appService
}

// servePublishApp answers PUT /apps/APP_NAME. It reads the body, and then publishes the
// app. It does not wait for the app to run. When the publish waits for a person's
// approval, the answer gives the URL of the page where the person approves. A body that
// it refuses is a refused publish, with its log line and its count. publishApp checks the
// app's name, so that a name that is not valid leaves the same log line over HTTP and
// over MCP.
func (h appHandlers) servePublishApp(w http.ResponseWriter, r *http.Request) {
	appName := r.PathValue("appName")
	var body publishBody
	// Security: polder-server reads at most maxBodyBytes of the body of a request. A caller
	// could otherwise send a body of any size, and polder-server would run out of memory.
	limitedBody := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	err := json.UnmarshalRead(limitedBody, &body, json.RejectUnknownMembers(true))
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		h.appService.recordRefusedPublish(bodyTooLargeReason)
		h.writeError(w, http.StatusRequestEntityTooLarge, bodyTooLargeSentence)
		return
	}
	// The sentence leaves out the text of err. The JSON package changes the words of
	// its errors from one run to the next, so that no program relies on them.
	if err != nil {
		h.appService.recordRefusedPublish(unexpectedBodyReason)
		h.writeError(w, http.StatusBadRequest, unexpectedBodySentence)
		return
	}
	if body.ImageDigest == "" || len(body.Contract) == 0 {
		h.appService.recordRefusedPublish(missingMemberReason)
		h.writeError(w, http.StatusBadRequest, missingMemberSentence)
		return
	}
	appSpec := deploy.AppSpec{
		Name:         appName,
		ImageDigest:  body.ImageDigest,
		ContractJSON: string(body.Contract),
	}
	approvalURL, appRefusal := h.appService.publishApp(r.Context(), appSpec)
	if appRefusal != nil {
		h.writeError(w, appRefusal.statusCode, appRefusal.sentence)
		return
	}
	// The app does not run yet, so the answer is 202 and not 200. Location gives the
	// address where the app's status is read.
	w.Header().Set("Location", "/apps/"+appName)
	answerBody := publishAnswerBody{Name: appName, ApprovalURL: approvalURL}
	h.writeJSON(w, http.StatusAccepted, answerBody)
}

// serveAppStatus answers GET /apps/APP_NAME with the status of the app, as readAppStatus
// returns it. An app that the cluster does not have, and that no PublishRequest names,
// gets 404.
func (h appHandlers) serveAppStatus(w http.ResponseWriter, r *http.Request) {
	appName := r.PathValue("appName")
	statusBody, appStatusRefusal := h.appService.readAppStatus(r.Context(), appName)
	if appStatusRefusal != nil {
		h.writeError(w, appStatusRefusal.statusCode, appStatusRefusal.sentence)
		return
	}
	h.writeJSON(w, http.StatusOK, statusBody)
}

// writeError refuses a request with statusCode and a JSON object. The object has one
// member, "error", which holds errorSentence.
func (h appHandlers) writeError(w http.ResponseWriter, statusCode int, errorSentence string) {
	h.writeJSON(w, statusCode, map[string]string{"error": errorSentence})
}

// writeJSON answers a request with statusCode and with answer, written as JSON.
func (h appHandlers) writeJSON(w http.ResponseWriter, statusCode int, answer any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	// An error here goes to the log. The status code is already sent, so the caller
	// cannot get another answer.
	if err := json.MarshalWrite(w, answer); err != nil {
		h.appService.logger.Error(failedAnswerLogMessage, "error", err)
	}
}
