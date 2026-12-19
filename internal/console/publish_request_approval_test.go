package console

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

// A fakePublishRequestApprover is a PublishRequestApprover that talks to no cluster. It
// keeps the ID that it received, and returns what the test chose.
type fakePublishRequestApprover struct {
	receivedPublishRequestID string
	appName                  string
	found                    bool
	err                      error
}

func (f *fakePublishRequestApprover) ApprovePublishRequest(
	ctx context.Context,
	publishRequestID string,
) (string, bool, error) {
	f.receivedPublishRequestID = publishRequestID
	return f.appName, f.found, f.err
}

func (f *fakePublishRequestApprover) RefusePublishRequest(
	ctx context.Context,
	publishRequestID string,
) error {
	f.receivedPublishRequestID = publishRequestID
	return f.err
}

// answerRequest sends request to a handler of the console that uses
// publishRequestApprover, and returns the answer.
func answerRequest(
	publishRequestApprover PublishRequestApprover,
	request *http.Request,
) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler := NewHandler(slog.New(slog.DiscardHandler), nil, publishRequestApprover, testGatewayURL)
	handler.ServeHTTP(recorder, request)
	return recorder
}

// The console must pass an approval and a refusal to the PublishRequestApprover, with
// the ID of the path. It must then redirect the browser with 303: to the page of the app
// after an approval, and to the list of apps after a refusal. A failure must get 502,
// with a sentence that holds no word of the error.
func TestServeApproveAndRefusePublishRequest(t *testing.T) {
	approverError := errors.New("the fake approver failed")
	cases := []struct {
		name         string
		path         string
		approver     *fakePublishRequestApprover
		wantCode     int
		wantLocation string
		wantBody     string
	}{
		{
			name:         "an approval",
			path:         "/console/approvals/hello-x7k2p/approve",
			approver:     &fakePublishRequestApprover{appName: "hello", found: true},
			wantCode:     http.StatusSeeOther,
			wantLocation: "/console/apps/hello",
		},
		{
			name:     "an approval that fails",
			path:     "/console/approvals/hello-x7k2p/approve",
			approver: &fakePublishRequestApprover{err: approverError},
			wantCode: http.StatusBadGateway,
			wantBody: failedApprovalSentence + "\n",
		},
		{
			name:         "a refusal",
			path:         "/console/approvals/hello-x7k2p/refuse",
			approver:     &fakePublishRequestApprover{},
			wantCode:     http.StatusSeeOther,
			wantLocation: "/console/apps",
		},
		{
			name:     "a refusal that fails",
			path:     "/console/approvals/hello-x7k2p/refuse",
			approver: &fakePublishRequestApprover{err: approverError},
			wantCode: http.StatusBadGateway,
			wantBody: failedRefusalSentence + "\n",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, c.path, nil)
			recorder := answerRequest(c.approver, request)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}
			if got := recorder.Header().Get("Location"); got != c.wantLocation {
				t.Errorf("got the header Location %q, want %q", got, c.wantLocation)
			}
			if got := recorder.Body.String(); got != c.wantBody {
				t.Errorf("got the body %q, want %q", got, c.wantBody)
			}
			if got := c.approver.receivedPublishRequestID; got != "hello-x7k2p" {
				t.Errorf("the approver received the ID %q, want %q", got, "hello-x7k2p")
			}
		})
	}
}

// An approval of a PublishRequest that does not exist must get 404, with the page that says so.
func TestServeApprovePublishRequestThatDoesNotExist(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/console/approvals/hello-x7k2p/approve", nil)
	recorder := answerRequest(&fakePublishRequestApprover{}, request)

	checkPageHeaders(t, recorder, http.StatusNotFound)
	page, err := goquery.NewDocumentFromReader(recorder.Body)
	if err != nil {
		t.Fatalf("the body is not HTML: %v", err)
	}
	checkTexts(t, "the title", readTexts(page.Find("title")),
		[]string{"This request does not exist · Polder"})
}

// An approval or a refusal whose caller left must get 499, as a request for a page
// does. A browser that stops a load cancels its request, and the cluster is then fine.
func TestServeApproveAndRefusePublishRequestWhoseCallerLeft(t *testing.T) {
	for _, action := range []string{"approve", "refuse"} {
		t.Run(action, func(t *testing.T) {
			canceledContext, cancel := context.WithCancel(context.Background())
			cancel()
			request := httptest.NewRequest(http.MethodPost,
				"/console/approvals/hello-x7k2p/"+action, nil).WithContext(canceledContext)
			recorder := answerRequest(&fakePublishRequestApprover{err: context.Canceled}, request)

			if recorder.Code != statusClientClosedRequest {
				t.Errorf("got status %d, want %d", recorder.Code, statusClientClosedRequest)
			}
		})
	}
}
