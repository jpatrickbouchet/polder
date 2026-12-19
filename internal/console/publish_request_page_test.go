package console

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// newFakeAppReaderWithOnePublishRequest returns a fakeAppReader that holds one
// PublishRequest, whose ID is "sales-digest-x7k2p". It asks to publish appSpec.
func newFakeAppReaderWithOnePublishRequest(appSpec deploy.AppSpec) *fakeAppReader {
	return &fakeAppReader{publishRequests: map[string]deploy.PublishRequest{
		"sales-digest-x7k2p": {ID: "sales-digest-x7k2p", AppSpec: appSpec},
	}}
}

// checkButtons checks that page has one form, which sends with POST, and its two buttons:
// "Refuse" and "Approve and publish", each with the address that it sends to.
func checkButtons(t *testing.T, page *goquery.Document) {
	t.Helper()
	checkTexts(t, "the method of the form",
		readAttributes(page.Find(".app-head form"), "method"), []string{"post"})
	checkTexts(t, "the buttons", readTexts(page.Find("form button")),
		[]string{"Refuse", "Approve and publish"})
	checkTexts(t, "the addresses of the buttons",
		readAttributes(page.Find("form button"), "formaction"), []string{
			"/console/approvals/sales-digest-x7k2p/refuse",
			"/console/approvals/sales-digest-x7k2p/approve",
		})
}

// The URL of the page of a PublishRequest must be the console's URL, followed by
// approvals/ and the ID, whether the console's URL ends with a slash or not.
func TestBuildPublishRequestPageURL(t *testing.T) {
	cases := []struct {
		name       string
		consoleURL string
		wantURL    string
	}{
		{
			name:       "a console URL that ends with a slash",
			consoleURL: "http://127.0.0.1:8900/console/",
			wantURL:    "http://127.0.0.1:8900/console/approvals/hello-x7k2p",
		},
		{
			name:       "a console URL that ends with no slash",
			consoleURL: "https://polder.example.com/console",
			wantURL:    "https://polder.example.com/console/approvals/hello-x7k2p",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			consoleURL, err := url.Parse(c.consoleURL)
			if err != nil {
				t.Fatalf("parsing the console URL: %v", err)
			}
			got := BuildPublishRequestPageURL(consoleURL, "hello-x7k2p").String()
			if got != c.wantURL {
				t.Errorf("got the URL %q, want %q", got, c.wantURL)
			}
		})
	}
}

// The page of a PublishRequest must show the app that it asks to publish: the app's name,
// the image digest and each host, sorted. It must have the two buttons.
func TestServePublishRequestPage(t *testing.T) {
	fake := newFakeAppReaderWithOnePublishRequest(deploy.AppSpec{
		Name:        "sales-digest",
		ImageDigest: helloImageDigest,
		ContractJSON: `{"schema_version": 1, "egress": [` +
			`{"destination": "api.stripe.com"}, {"destination": "api.github.com"}]}`,
	})
	recorder, page := readPage(t, fake, "/console/approvals/sales-digest-x7k2p")

	checkPageHeaders(t, recorder, http.StatusOK)
	checkTexts(t, "the title", readTexts(page.Find("title")), []string{"sales-digest · Polder"})
	checkTexts(t, "the address of the link to the list",
		readAttributes(page.Find("nav.crumbs a"), "href"), []string{"/console/apps"})
	checkTexts(t, "the head of the page", readTexts(page.Find(".app-head")),
		[]string{"S sales-digest Waiting for approval Refuse Approve and publish"})
	checkButtons(t, page)
	checkTexts(t, "the tile", readTexts(page.Find(".tile.large.hue-155")), []string{"S"})
	checkTexts(t, "the phase", readTexts(page.Find(".phase.waiting-for-approval")),
		[]string{"Waiting for approval"})
	wantFacts := map[string]string{"Image": helloImageDigest}
	if facts := readFacts(page); !maps.Equal(facts, wantFacts) {
		t.Errorf("got the facts %q, want %q", facts, wantFacts)
	}
	checkTexts(t, "the number of hosts", readTexts(page.Find(".section h2 .count")),
		[]string{"2"})
	checkTexts(t, "the hosts", readTexts(page.Find("ul.hosts li")),
		[]string{"api.github.com:443", "api.stripe.com:443"})
}

// ImageDigestStart must return "sha256:" and the 12 characters after it for a valid
// digest. A person can write a PublishRequest by hand, with any text as its image digest.
// So it must return a shorter text whole, and must cut no character in two.
func TestAppPageDataImageDigestStart(t *testing.T) {
	wantStarts := map[string]string{
		helloImageDigest: "sha256:2c26b46b68ff",
		"sha256:2c":      "sha256:2c",
		"sha256:éééééééééééééééééé": "sha256:éééééééééééé",
	}
	for imageDigest, wantStart := range wantStarts {
		if start := (appPageData{ImageDigest: imageDigest}).ImageDigestStart(); start != wantStart {
			t.Errorf("got the start %q of %q, want %q", start, imageDigest, wantStart)
		}
	}
}

// newFakeAppReaderWithANewVersion returns a fakeAppReader that holds the published app
// sales-digest and one PublishRequest for it, whose ID is "sales-digest-x7k2p". The
// published app has the image of the app hello, and may call api.github.com and
// date.nager.at. The PublishRequest asks to publish requestedAppSpec.
func newFakeAppReaderWithANewVersion(requestedAppSpec deploy.AppSpec) *fakeAppReader {
	fake := newFakeAppReaderWithOnePublishRequest(requestedAppSpec)
	fake.appStatuses = map[string]deploy.AppStatus{"sales-digest": {Phase: deploy.AppPhaseRunning}}
	fake.appSpecs = map[string]deploy.AppSpec{"sales-digest": {
		ImageDigest: helloImageDigest,
		ContractJSON: `{"schema_version": 1, "egress": [` +
			`{"destination": "api.github.com"}, {"destination": "date.nager.at"}]}`,
	}}
	return fake
}

// The page of a PublishRequest for a published app must show what the PublishRequest
// changes, and nothing else: one row for each host that is added, one for each host that
// is removed, and one for the image. A host that both versions hold gets no row. The
// page must have the two buttons.
func TestServePublishRequestPageOfAPublishedApp(t *testing.T) {
	fake := newFakeAppReaderWithANewVersion(deploy.AppSpec{
		Name:        "sales-digest",
		ImageDigest: "sha256:9f2b7c1e4a6d8035b1c2d3e4f5a60718293a4b5c6d7e8f90a1b2c3d4e5f60718",
		ContractJSON: `{"schema_version": 1, "egress": [` +
			`{"destination": "api.stripe.com"}, {"destination": "api.github.com"}]}`,
	})
	recorder, page := readPage(t, fake, "/console/approvals/sales-digest-x7k2p")

	checkPageHeaders(t, recorder, http.StatusOK)
	checkTexts(t, "the title", readTexts(page.Find("title")),
		[]string{"New version of sales-digest · Polder"})
	checkTexts(t, "the addresses of the links above the head",
		readAttributes(page.Find("nav.crumbs a"), "href"),
		[]string{"/console/apps", "/console/apps/sales-digest"})
	checkTexts(t, "the head of the page", readTexts(page.Find(".app-head")),
		[]string{"S New version of sales-digest Waiting for approval Refuse Approve and publish"})
	checkButtons(t, page)
	checkTexts(t, "the number of changes", readTexts(page.Find(".changes h2 .count")),
		[]string{"3"})
	checkTexts(t, "the rows", readTexts(page.Find(".changes li")), []string{
		"+ Added Host api.stripe.com:443",
		"\u2212 Removed Host date.nager.at:443",
		"~ Changed Image sha256:2c26b46b68ff \u2192 sha256:9f2b7c1e4a6d",
	})
}

// The page of a PublishRequest that asks for the image of the published app must show no
// row for the image.
func TestServePublishRequestPageOfAPublishedAppWithTheSameImage(t *testing.T) {
	fake := newFakeAppReaderWithANewVersion(deploy.AppSpec{
		Name:        "sales-digest",
		ImageDigest: helloImageDigest,
		ContractJSON: `{"schema_version": 1, "egress": [{"destination": "api.github.com"},` +
			`{"destination": "api.stripe.com"}, {"destination": "date.nager.at"}]}`,
	})
	_, page := readPage(t, fake, "/console/approvals/sales-digest-x7k2p")

	checkTexts(t, "the number of changes", readTexts(page.Find(".changes h2 .count")),
		[]string{"1"})
	checkTexts(t, "the rows", readTexts(page.Find(".changes li")),
		[]string{"+ Added Host api.stripe.com:443"})
}

// The console must answer an ID that is not valid, and a PublishRequest that does not
// exist, with a page whose status code is 404. The page has the bar and no menu, and
// does not repeat the ID. Its link opens the list of apps.
func TestServePublishRequestPageOfAPublishRequestThatDoesNotExist(t *testing.T) {
	cases := []struct {
		name string
		path string
		// appReader stays nil in the case that the console must answer before it reads a
		// PublishRequest.
		appReader AppReader
	}{
		{
			name: "an ID that is not valid",
			path: "/console/approvals/Bad_ID",
		},
		{
			name:      "a PublishRequest that does not exist",
			path:      "/console/approvals/sales-digest-x7k2p",
			appReader: &fakeAppReader{},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder, page := readPage(t, c.appReader, c.path)

			checkPageHeaders(t, recorder, http.StatusNotFound)
			checkTexts(t, "the title", readTexts(page.Find("title")),
				[]string{"This request does not exist · Polder"})
			checkTexts(t, "the bar", readTexts(page.Find("header.bar")), []string{"Polder"})
			if menus := page.Find(".menu"); menus.Length() != 0 {
				t.Errorf("got %d menus, want none", menus.Length())
			}
			checkTexts(t, "the lines of the box", readTexts(page.Find(".box").Children()), []string{
				"This request does not exist.",
				"It was approved, it was refused, or another publish of the app replaced it.",
				"See the apps",
			})
			checkTexts(t, "the address of the link", readAttributes(page.Find(".box a"), "href"),
				[]string{"/console/apps"})
		})
	}
}

// The console must answer 502 when the cluster does not give the PublishRequest, and 500
// when the PublishRequest holds an app name or a contract that is not valid. The answer
// never repeats the ID.
func TestServePublishRequestPageAnswersAnError(t *testing.T) {
	fakeWithAFailedStatusRead := newFakeAppReaderWithOnePublishRequest(
		deploy.AppSpec{Name: "sales-digest", ContractJSON: helloContract})
	fakeWithAFailedStatusRead.readError = errors.New("the fake cluster is down")
	cases := []struct {
		name      string
		path      string
		appReader AppReader
		wantCode  int
		wantBody  string
	}{
		{
			name: "ReadPublishRequest returns an error",
			path: "/console/approvals/sales-digest-x7k2p",
			appReader: &fakeAppReader{
				publishRequestReadError: errors.New("the fake cluster is down"),
			},
			wantCode: http.StatusBadGateway,
			wantBody: failedAppReadSentence + "\n",
		},
		{
			name:      "ReadAppStatus returns an error",
			path:      "/console/approvals/sales-digest-x7k2p",
			appReader: fakeWithAFailedStatusRead,
			wantCode:  http.StatusBadGateway,
			wantBody:  failedAppReadSentence + "\n",
		},
		{
			name: "a PublishRequest with an app name that is not valid",
			path: "/console/approvals/sales-digest-x7k2p",
			appReader: newFakeAppReaderWithOnePublishRequest(
				deploy.AppSpec{Name: "Bad_Name", ContractJSON: helloContract}),
			wantCode: http.StatusInternalServerError,
			wantBody: failedPageBuildSentence + "\n",
		},
		{
			name: "a PublishRequest with a contract that the egress proxy refuses",
			path: "/console/approvals/sales-digest-x7k2p",
			appReader: newFakeAppReaderWithOnePublishRequest(
				deploy.AppSpec{Name: "sales-digest", ContractJSON: contractWithAPath}),
			wantCode: http.StatusInternalServerError,
			wantBody: failedPageBuildSentence + "\n",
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

// Security: checks that the log holds no ID that is not valid, from the path of an HTTP
// request. Checks that it holds no app name and no contract that is not valid, from a
// PublishRequest that a person wrote by hand. Each can be long, and long lines fill the
// node's disk and hide the lines that matter. The test fails when the console writes a
// line for such an ID, or a line that holds such a name or such a contract.
func TestServePublishRequestPageKeepsLongTextsOutOfTheLog(t *testing.T) {
	if logLine := answerAndReadLogLine(t, nil, "/console/approvals/Bad_ID"); logLine != nil {
		t.Errorf("got the log line %v for an ID that is not valid, want none", logLine)
	}
	hostileAppSpecs := []deploy.AppSpec{
		{Name: "Bad_Name", ContractJSON: helloContract},
		{Name: "sales-digest", ContractJSON: contractWithAPath},
	}
	for _, hostileAppSpec := range hostileAppSpecs {
		appReader := newFakeAppReaderWithOnePublishRequest(hostileAppSpec)
		logLine := answerAndReadLogLine(t, appReader, "/console/approvals/sales-digest-x7k2p")

		if logLine["level"] != "ERROR" || logLine["msg"] != failedPageBuildLogMessage ||
			logLine["publish_request_id"] != "sales-digest-x7k2p" {
			t.Errorf("got the log line %v, want one of level ERROR, of a page that is not "+
				"built, with the ID", logLine)
		}
		logLineText := fmt.Sprint(logLine)
		if strings.Contains(logLineText, "Bad_Name") || strings.Contains(logLineText, "users") {
			t.Errorf("got the log line %v, want no name and no contract", logLine)
		}
	}
}

// The page of a PublishRequest must write one log line of level ERROR, with the ID and
// the cluster's error, when the cluster does not give the PublishRequest.
func TestServePublishRequestPageWritesALogLineWhenTheClusterFails(t *testing.T) {
	appReader := &fakeAppReader{publishRequestReadError: errors.New("the fake cluster is down")}
	logLine := answerAndReadLogLine(t, appReader, "/console/approvals/sales-digest-x7k2p")

	wantLogLine := map[string]any{
		"level":              "ERROR",
		"msg":                failedAppReadLogMessage,
		"publish_request_id": "sales-digest-x7k2p",
		"error":              "the fake cluster is down",
	}
	if !maps.Equal(logLine, wantLogLine) {
		t.Errorf("got the log line %v, want %v", logLine, wantLogLine)
	}
}
