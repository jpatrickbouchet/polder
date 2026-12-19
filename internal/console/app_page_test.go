package console

import (
	"errors"
	"maps"
	"net/http"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// readFacts returns the facts of the page of one app: the text of each one, by its label.
func readFacts(page *goquery.Document) map[string]string {
	facts := map[string]string{}
	page.Find("dl.facts > div").Each(func(_ int, fact *goquery.Selection) {
		facts[readTexts(fact.Find("dt"))[0]] = readTexts(fact.Find("dd"))[0]
	})
	return facts
}

// The page of one app must show the app's phase and its reason, the app's URL, the image
// digest and each host that the app may call.
func TestServeAppPage(t *testing.T) {
	cannotStartReason := "the app cannot start: ImagePullBackOff: not found"
	fake := &fakeAppReader{
		appStatuses: map[string]deploy.AppStatus{"sales-digest": {
			Phase:  deploy.AppPhaseCannotStart,
			Reason: cannotStartReason,
		}},
		appSpecs: map[string]deploy.AppSpec{"sales-digest": {
			ImageDigest: helloImageDigest,
			ContractJSON: `{"schema_version": 1, "egress": [` +
				`{"destination": "api.github.com"}, {"destination": "api.stripe.com"}]}`,
		}},
	}
	recorder, page := readPage(t, fake, "/console/apps/sales-digest")

	checkPageHeaders(t, recorder, http.StatusOK)
	appURL := "http://sales-digest.localhost:8901"
	checkTexts(t, "the title", readTexts(page.Find("title")), []string{"sales-digest · Polder"})
	listLink := page.Find("nav.crumbs a")
	checkTexts(t, "the link to the list", readTexts(listLink), []string{"Apps"})
	checkTexts(t, "the address of that link", readAttributes(listLink, "href"),
		[]string{"/console/apps"})
	checkTexts(t, "the head of the page", readTexts(page.Find(".app-head")),
		[]string{"S sales-digest Cannot start Open the app"})
	// The classes give the tile and the phase their colours.
	checkTexts(t, "the tile", readTexts(page.Find(".tile.large.hue-155")), []string{"S"})
	checkTexts(t, "the phase", readTexts(page.Find(".phase.cannot-start")),
		[]string{"Cannot start"})
	openButton := page.Find(".app-head a.button")
	checkTexts(t, "the button's link", readAttributes(openButton, "href"), []string{appURL})
	checkTexts(t, "the button's tab", readAttributes(openButton, "target"), []string{"_blank"})
	checkTexts(t, "the button's rel", readAttributes(openButton, "rel"),
		[]string{"noopener noreferrer"})
	wantFacts := map[string]string{
		"Reason":  cannotStartReason,
		"Address": appURL,
		"Image":   helloImageDigest,
	}
	if facts := readFacts(page); !maps.Equal(facts, wantFacts) {
		t.Errorf("got the facts %q, want %q", facts, wantFacts)
	}
	checkTexts(t, "the address's link", readAttributes(page.Find("dl.facts a"), "href"),
		[]string{appURL})
	checkTexts(t, "the number of hosts", readTexts(page.Find(".section h2 .count")),
		[]string{"2"})
	checkTexts(t, "the hosts", readTexts(page.Find("ul.hosts li")),
		[]string{"api.github.com:443", "api.stripe.com:443"})
}

// The page of an app that runs and may call no host must show no reason, and must say
// that the app may call no host.
func TestServeAppPageOfAnAppThatMayCallNoHost(t *testing.T) {
	fake := &fakeAppReader{
		appStatuses: map[string]deploy.AppStatus{"hello": {Phase: deploy.AppPhaseRunning}},
		appSpecs: map[string]deploy.AppSpec{"hello": {
			ImageDigest:  helloImageDigest,
			ContractJSON: `{"schema_version": 1, "egress": []}`,
		}},
	}
	recorder, page := readPage(t, fake, "/console/apps/hello")

	checkPageHeaders(t, recorder, http.StatusOK)
	if reason, found := readFacts(page)["Reason"]; found {
		t.Errorf("got the reason %q, want none", reason)
	}
	checkTexts(t, "the number of hosts", readTexts(page.Find(".section h2 .count")),
		[]string{"0"})
	checkTexts(t, "the line of an app with no host", readTexts(page.Find(".section .empty")),
		[]string{"The app may call no host."})
	if hosts := page.Find("ul.hosts").Length(); hosts != 0 {
		t.Errorf("got %d lists of hosts, want none", hosts)
	}
}

// Security: the page of an app shows the reason that Kubernetes gives for a pod, a text
// that polder-server does not write. The page must show it as text. A script in it would
// otherwise run in the console (cross-site scripting, XSS). The test fails if the reason
// reaches the page as a script element.
func TestServeAppPageEscapesTheReason(t *testing.T) {
	hostileReason := `the app cannot start: <script>alert("hello")</script>`
	fake := &fakeAppReader{
		appStatuses: map[string]deploy.AppStatus{"hello": {
			Phase:  deploy.AppPhaseCannotStart,
			Reason: hostileReason,
		}},
		appSpecs: map[string]deploy.AppSpec{"hello": {
			ImageDigest:  helloImageDigest,
			ContractJSON: helloContract,
		}},
	}
	_, page := readPage(t, fake, "/console/apps/hello")

	if scripts := page.Find("script").Length(); scripts != 0 {
		t.Errorf("got %d script elements in the page, want none", scripts)
	}
	if reason := readFacts(page)["Reason"]; reason != hostileReason {
		t.Errorf("got the reason %q, want %q as text", reason, hostileReason)
	}
}

// The page of an app that a PublishRequest names must show a second status, "New version
// waiting", and a button, "Review new version". Both must open the page of the first
// PublishRequest that names the app. A PublishRequest that names another app, and one
// whose ID or contract is not valid, must not be that one.
func TestServeAppPageOfAnAppWithANewVersionThatWaits(t *testing.T) {
	newPublishRequest := func(publishRequestID, appName, contractJSON string) deploy.PublishRequest {
		return deploy.PublishRequest{
			ID:      publishRequestID,
			AppSpec: deploy.AppSpec{Name: appName, ContractJSON: contractJSON},
		}
	}
	fake := &fakeAppReader{
		appStatuses: map[string]deploy.AppStatus{"wiki": {Phase: deploy.AppPhaseRunning}},
		appSpecs:    map[string]deploy.AppSpec{"wiki": {ContractJSON: helloContract}},
		publishRequests: map[string]deploy.PublishRequest{
			"Not_Valid":   newPublishRequest("Not_Valid", "wiki", helloContract),
			"hello-x7k2p": newPublishRequest("hello-x7k2p", "hello", helloContract),
			"wiki-a2c6f":  newPublishRequest("wiki-a2c6f", "wiki", "{"),
			"wiki-b4d9s":  newPublishRequest("wiki-b4d9s", "wiki", helloContract),
			"wiki-q8n3t":  newPublishRequest("wiki-q8n3t", "wiki", helloContract),
		},
	}
	recorder, page := readPage(t, fake, "/console/apps/wiki")

	checkPageHeaders(t, recorder, http.StatusOK)
	checkTexts(t, "the head of the page", readTexts(page.Find(".app-head")),
		[]string{"W wiki Running New version waiting Review new version Open the app"})
	// Reads the second status by the class that gives it its grey colour, and the button
	// by the class that gives it its amber colour.
	secondStatus := page.Find(".app-head a.phase.waiting-for-approval")
	checkTexts(t, "the second status", readTexts(secondStatus), []string{"New version waiting"})
	checkTexts(t, "the link of the second status", readAttributes(secondStatus, "href"),
		[]string{"/console/approvals/wiki-b4d9s"})
	reviewButton := page.Find(".app-head a.button.review")
	checkTexts(t, "the button that reviews", readTexts(reviewButton), []string{"Review new version"})
	checkTexts(t, "the link of that button", readAttributes(reviewButton, "href"),
		[]string{"/console/approvals/wiki-b4d9s"})
}

// The page of one app must answer 404 to a name that is not valid or to an app that does
// not exist, and 502 when the cluster does not answer. The answer never repeats the name.
func TestServeAppPageRefusesARequest(t *testing.T) {
	cases := []struct {
		name string
		path string
		// appReader stays nil in a case that the console must refuse before it reads an
		// app.
		appReader AppReader
		wantCode  int
		wantBody  string
	}{
		{
			name:     "a name that is not valid",
			path:     "/console/apps/Bad_Name",
			wantCode: http.StatusNotFound,
			wantBody: appNotFoundSentence + "\n",
		},
		{
			name: "an app that does not exist",
			path: "/console/apps/hello",
			appReader: &fakeAppReader{appStatuses: map[string]deploy.AppStatus{
				"hello": {Phase: deploy.AppPhaseDoesNotExist},
			}},
			wantCode: http.StatusNotFound,
			wantBody: appNotFoundSentence + "\n",
		},
		{
			name:      "ReadAppStatus returns an error",
			path:      "/console/apps/hello",
			appReader: &fakeAppReader{readError: errors.New("the fake cluster is down")},
			wantCode:  http.StatusBadGateway,
			wantBody:  failedAppReadSentence + "\n",
		},
		{
			name: "ListPublishRequests returns an error",
			path: "/console/apps/hello",
			appReader: &fakeAppReader{
				appStatuses:             map[string]deploy.AppStatus{"hello": {Phase: deploy.AppPhaseRunning}},
				appSpecs:                map[string]deploy.AppSpec{"hello": {ContractJSON: helloContract}},
				publishRequestListError: errors.New("the fake cluster is down"),
			},
			wantCode: http.StatusBadGateway,
			wantBody: failedAppReadSentence + "\n",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder, _ := readPage(t, c.appReader, c.path)

			if recorder.Code != c.wantCode {
				t.Errorf("got status %d, want %d", recorder.Code, c.wantCode)
			}
			if body := recorder.Body.String(); body != c.wantBody {
				t.Errorf("got the body %q, want %q", body, c.wantBody)
			}
		})
	}
}

// Security: checks that an app name that is not valid is not written in the log. Such a
// name can be as long as the request. A caller could then write large lines, which fill
// the node's disk and hide the lines that matter. The test fails when the console writes
// a line for such a name.
func TestServeAppPageWritesNoLogLineForANameThatIsNotValid(t *testing.T) {
	if logLine := answerAndReadLogLine(t, nil, "/console/apps/Bad_Name"); logLine != nil {
		t.Errorf("got the log line %v, want none", logLine)
	}
}

// The page of one app must write one log line of level ERROR, with the app's name and the
// cluster's error, when the cluster does not give the app or the PublishRequests.
func TestServeAppPageWritesALogLineWhenTheClusterFails(t *testing.T) {
	cases := []struct {
		name      string
		appReader AppReader
	}{
		{
			name:      "ReadAppStatus returns an error",
			appReader: &fakeAppReader{readError: errors.New("the fake cluster is down")},
		},
		{
			name: "ListPublishRequests returns an error",
			appReader: &fakeAppReader{
				appStatuses:             map[string]deploy.AppStatus{"hello": {Phase: deploy.AppPhaseRunning}},
				appSpecs:                map[string]deploy.AppSpec{"hello": {ContractJSON: helloContract}},
				publishRequestListError: errors.New("the fake cluster is down"),
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logLine := answerAndReadLogLine(t, c.appReader, "/console/apps/hello")

			wantLogLine := map[string]any{
				"level":    "ERROR",
				"msg":      failedAppReadLogMessage,
				"app_name": "hello",
				"error":    "the fake cluster is down",
			}
			if !maps.Equal(logLine, wantLogLine) {
				t.Errorf("got the log line %v, want %v", logLine, wantLogLine)
			}
		})
	}
}
