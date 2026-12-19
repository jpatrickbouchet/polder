package console

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// readPage sends GET path to a handler of the console that uses appReader. It
// returns the answer, and the page of the answer as parsed HTML.
func readPage(
	t *testing.T,
	appReader AppReader,
	path string,
) (*httptest.ResponseRecorder, *goquery.Document) {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	newTestHandler(appReader).ServeHTTP(recorder, request)
	page, err := goquery.NewDocumentFromReader(strings.NewReader(recorder.Body.String()))
	if err != nil {
		t.Fatalf("the body is not HTML: %v", err)
	}
	return recorder, page
}

// readTexts returns the text that a person reads in each element of elements, with one
// space between two words.
func readTexts(elements *goquery.Selection) []string {
	return elements.Map(func(_ int, element *goquery.Selection) string {
		return strings.Join(strings.Fields(element.Text()), " ")
	})
}

// readAttributes returns the value of the attribute called attributeName of each element
// of elements.
func readAttributes(elements *goquery.Selection, attributeName string) []string {
	return elements.Map(func(_ int, element *goquery.Selection) string {
		return element.AttrOr(attributeName, "")
	})
}

// checkTexts fails the test when got does not hold the texts of want, in the same order.
// The message of the failure names the texts with textsName, such as "the rows".
func checkTexts(t *testing.T, textsName string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got %s %q, want %q", textsName, got, want)
	}
}

// checkPageHeaders checks that an answer that holds a page of the console has the status
// code wantStatusCode and the headers of a page.
func checkPageHeaders(t *testing.T, recorder *httptest.ResponseRecorder, wantStatusCode int) {
	t.Helper()
	if recorder.Code != wantStatusCode {
		t.Errorf("got status %d, want %d", recorder.Code, wantStatusCode)
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("got the Content-Type %q, want %q", got, "text/html; charset=utf-8")
	}
	// The browser keeps no copy of the page.
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("got the Cache-Control %q, want %q", got, "no-store")
	}
}

// The list of apps must show the figures, and one row per app, sorted by name. It must
// leave out an app whose phase is "does not exist".
func TestServeAppList(t *testing.T) {
	fake := &fakeAppReader{
		appStatuses: map[string]deploy.AppStatus{
			"wiki":            {Phase: deploy.AppPhaseRunning},
			"invoice-reader":  {Phase: deploy.AppPhaseRunning},
			"holiday-planner": {Phase: deploy.AppPhaseStarting},
			"team-lunch":      {Phase: deploy.AppPhaseCannotStart},
			"half-published":  {Phase: deploy.AppPhaseDoesNotExist},
		},
		appSpecs: map[string]deploy.AppSpec{
			"wiki": {ContractJSON: `{"schema_version": 1, "egress": []}`},
			"invoice-reader": {ContractJSON: `{"schema_version": 1, "egress": [` +
				`{"destination": "api.github.com"}, {"destination": "api.openai.com"}]}`},
			"holiday-planner": {ContractJSON: helloContract},
			"team-lunch":      {ContractJSON: helloContract},
		},
	}
	recorder, page := readPage(t, fake, "/console/apps")

	checkPageHeaders(t, recorder, http.StatusOK)
	checkTexts(t, "the title", readTexts(page.Find("title")), []string{"Apps · Polder"})
	checkTexts(t, "the figures", readTexts(page.Find(".figure")), []string{
		"4 apps",
		"2 running",
		"1 starting",
		"1 cannot start",
		"0 waiting for approval",
	})
	// A row reads: the letter of the tile, the name, the phase and the number of hosts.
	rows := page.Find("table.apps tbody tr")
	checkTexts(t, "the rows", readTexts(rows), []string{
		"H holiday-planner Starting 1",
		"I invoice-reader Running 2",
		"T team-lunch Cannot start 1",
		"W wiki Running 0",
	})
	nameLinks := rows.Find("td:first-child a")
	checkTexts(t, "the links of the names", readAttributes(nameLinks, "href"), []string{
		"/console/apps/holiday-planner",
		"/console/apps/invoice-reader",
		"/console/apps/team-lunch",
		"/console/apps/wiki",
	})
	openLinks := rows.Find("a.open")
	checkTexts(t, "the links that open an app", readAttributes(openLinks, "href"), []string{
		"http://holiday-planner.localhost:8901",
		"http://invoice-reader.localhost:8901",
		"http://team-lunch.localhost:8901",
		"http://wiki.localhost:8901",
	})
	checkTexts(t, "the labels of those links", readAttributes(openLinks, "aria-label"), []string{
		"Open holiday-planner",
		"Open invoice-reader",
		"Open team-lunch",
		"Open wiki",
	})
	// The classes give the tile and the phase their colours.
	checkTexts(t, "the tiles of the hue 300", readTexts(rows.Find(".tile.hue-300")), []string{"H"})
	checkTexts(t, "the phases that start", readTexts(rows.Find(".phase.starting")),
		[]string{"Starting"})
	if emptyLines := page.Find(".empty").Length(); emptyLines != 0 {
		t.Errorf("got %d lines that say that there is no app, want none", emptyLines)
	}
}

// The list of apps must show an app that is not published and that a PublishRequest asks
// to publish, as one row: the app's name, which opens the page of the PublishRequest, and
// the status "Waiting for approval". That row must have no number of hosts and no link
// that opens the app, and the first figure must count it. An app whose phase is "does
// not exist" is not published, so it must get such a row too. A second PublishRequest
// for the same app, and one whose ID, app name or contract is not valid must add no row.
// The row of a published app that a PublishRequest names must get a second status, "New
// version waiting", which opens the page of the first such PublishRequest. A published
// app must get no second status from a PublishRequest whose contract is not valid. A red
// dot must mark each row of an app that a PublishRequest names, and the fifth figure
// must count those apps.
func TestServeAppListShowsWhatWaitsForApproval(t *testing.T) {
	newPublishRequest := func(publishRequestID, appName, contractJSON string) deploy.PublishRequest {
		return deploy.PublishRequest{
			ID:      publishRequestID,
			AppSpec: deploy.AppSpec{Name: appName, ContractJSON: contractJSON},
		}
	}
	fake := &fakeAppReader{
		appStatuses: map[string]deploy.AppStatus{
			"wiki":           {Phase: deploy.AppPhaseRunning},
			"team-lunch":     {Phase: deploy.AppPhaseCannotStart},
			"half-published": {Phase: deploy.AppPhaseDoesNotExist},
		},
		appSpecs: map[string]deploy.AppSpec{
			"wiki":       {ContractJSON: helloContract},
			"team-lunch": {ContractJSON: helloContract},
		},
		publishRequests: map[string]deploy.PublishRequest{
			"half-published-k5r2v": newPublishRequest(
				"half-published-k5r2v", "half-published", helloContract),
			"currency-rates-x7k2p": newPublishRequest(
				"currency-rates-x7k2p", "currency-rates", helloContract),
			"currency-rates-z9w4m": newPublishRequest(
				"currency-rates-z9w4m", "currency-rates", helloContract),
			"wiki-b4d9s":        newPublishRequest("wiki-b4d9s", "wiki", helloContract),
			"wiki-q8n3t":        newPublishRequest("wiki-q8n3t", "wiki", helloContract),
			"team-lunch-j2p7x":  newPublishRequest("team-lunch-j2p7x", "team-lunch", "{"),
			"Not_Valid":         newPublishRequest("Not_Valid", "odd-id", helloContract),
			"odd-name-c3f8t":    newPublishRequest("odd-name-c3f8t", "Odd_Name", helloContract),
			"no-contract-h6m1q": newPublishRequest("no-contract-h6m1q", "no-contract", "{"),
		},
	}
	recorder, page := readPage(t, fake, "/console/apps")

	checkPageHeaders(t, recorder, http.StatusOK)
	checkTexts(t, "the figures", readTexts(page.Find(".figure")), []string{
		"4 apps",
		"1 running",
		"0 starting",
		"1 cannot start",
		"3 waiting for approval",
	})
	rows := page.Find("table.apps tbody tr")
	checkTexts(t, "the rows", readTexts(rows), []string{
		"C currency-rates Waiting for approval",
		"H half-published Waiting for approval",
		"T team-lunch Cannot start 1",
		"W wiki Running New version waiting 1",
	})
	nameLinks := rows.Find("td:first-child a")
	checkTexts(t, "the links of the names", readAttributes(nameLinks, "href"), []string{
		"/console/approvals/currency-rates-x7k2p",
		"/console/approvals/half-published-k5r2v",
		"/console/apps/team-lunch",
		"/console/apps/wiki",
	})
	checkTexts(t, "the links that open an app", readAttributes(rows.Find("a.open"), "href"),
		[]string{"http://team-lunch.localhost:8901", "http://wiki.localhost:8901"})
	// Reads the statuses by the class that gives them their grey colour.
	checkTexts(t, "the statuses that wait", readTexts(rows.Find(".phase.waiting-for-approval")),
		[]string{"Waiting for approval", "Waiting for approval", "New version waiting"})
	checkTexts(t, "the links of the second statuses",
		readAttributes(rows.Find("a.phase"), "href"), []string{"/console/approvals/wiki-b4d9s"})
	checkTexts(t, "the tiles with a red dot", readTexts(rows.Find(".tile:has(.dot)")),
		[]string{"C", "H", "W"})
}

// A list that holds only an app that waits for approval must not say that there is no app.
func TestServeAppListWithOnlyAnAppThatWaitsForApproval(t *testing.T) {
	fake := &fakeAppReader{
		publishRequests: map[string]deploy.PublishRequest{
			"hello-x7k2p": {
				ID:      "hello-x7k2p",
				AppSpec: deploy.AppSpec{Name: "hello", ContractJSON: helloContract},
			},
		},
	}
	_, page := readPage(t, fake, "/console/apps")

	checkTexts(t, "the rows", readTexts(page.Find("table.apps tbody tr")),
		[]string{"H hello Waiting for approval"})
	if emptyLines := page.Find(".empty").Length(); emptyLines != 0 {
		t.Errorf("got %d lines that say that there is no app, want none", emptyLines)
	}
}

// With no app, the list of apps must show five figures at zero, the names of the columns,
// no row, and a line that says that there is no app.
func TestServeAppListWithNoApp(t *testing.T) {
	recorder, page := readPage(t, &fakeAppReader{}, "/console/apps")

	checkPageHeaders(t, recorder, http.StatusOK)
	checkTexts(t, "the figures", readTexts(page.Find(".figure")), []string{
		"0 apps",
		"0 running",
		"0 starting",
		"0 cannot start",
		"0 waiting for approval",
	})
	checkTexts(t, "the names of the columns", readTexts(page.Find("table.apps thead th")),
		[]string{"App", "Status", "Hosts it may call", ""})
	if rows := page.Find("table.apps tbody tr").Length(); rows != 0 {
		t.Errorf("got %d rows, want none", rows)
	}
	checkTexts(t, "the line of an empty list", readTexts(page.Find(".empty")),
		[]string{"No apps yet."})
}

// With one app, the first figure must say "app", and not "apps".
func TestServeAppListWithOneApp(t *testing.T) {
	fake := &fakeAppReader{
		appStatuses: map[string]deploy.AppStatus{"hello": {Phase: deploy.AppPhaseRunning}},
		appSpecs:    map[string]deploy.AppSpec{"hello": {ContractJSON: helloContract}},
	}
	_, page := readPage(t, fake, "/console/apps")

	checkTexts(t, "the first figure", readTexts(page.Find(".figure").First()), []string{"1 app"})
}

// The list of apps must answer 502 when the cluster does not give the apps, what the
// list shows of one app, or the PublishRequests.
func TestServeAppListWhenTheClusterFails(t *testing.T) {
	cases := []struct {
		name      string
		appReader AppReader
	}{
		{
			name:      "ListAppNames returns an error",
			appReader: &fakeAppReader{listError: errors.New("the fake cluster is down")},
		},
		{
			name: "ReadAppStatus returns an error",
			appReader: &fakeAppReader{
				appStatuses: map[string]deploy.AppStatus{"hello": {Phase: deploy.AppPhaseRunning}},
				readError:   errors.New("the fake cluster is down"),
			},
		},
		{
			name: "ListPublishRequests returns an error",
			appReader: &fakeAppReader{
				publishRequestListError: errors.New("the fake cluster is down"),
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recorder, _ := readPage(t, c.appReader, "/console/apps")

			if recorder.Code != http.StatusBadGateway {
				t.Errorf("got status %d, want %d", recorder.Code, http.StatusBadGateway)
			}
			want := failedAppReadSentence + "\n"
			if body := recorder.Body.String(); body != want {
				t.Errorf("got the body %q, want %q", body, want)
			}
		})
	}
}

// answerAndReadLogLine sends GET path to a handler of the console that uses appReader. It
// returns the one log line that the handler wrote, without its time, or nil for no line.
func answerAndReadLogLine(t *testing.T, appReader AppReader, path string) map[string]any {
	t.Helper()
	var logOutput bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logOutput, nil))
	request := httptest.NewRequest(http.MethodGet, path, nil)
	NewHandler(logger, appReader, nil, testGatewayURL).ServeHTTP(httptest.NewRecorder(), request)

	if logOutput.Len() == 0 {
		return nil
	}
	var logLine map[string]any
	if err := json.Unmarshal(logOutput.Bytes(), &logLine); err != nil {
		t.Fatalf("the log output %q is not one JSON object: %v", logOutput.String(), err)
	}
	delete(logLine, "time")
	return logLine
}

// The list of apps must write one log line of level ERROR, with the cluster's error, when
// the cluster does not give the apps.
func TestServeAppListWritesALogLineWhenTheClusterFails(t *testing.T) {
	appReader := &fakeAppReader{listError: errors.New("the fake cluster is down")}
	logLine := answerAndReadLogLine(t, appReader, "/console/apps")

	wantLogLine := map[string]any{
		"level": "ERROR",
		"msg":   failedAppReadLogMessage,
		"error": "the fake cluster is down",
	}
	if !maps.Equal(logLine, wantLogLine) {
		t.Errorf("got the log line %v, want %v", logLine, wantLogLine)
	}
}
