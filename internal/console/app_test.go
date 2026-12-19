package console

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// newTestPageHandlers returns the console's handlers, with appReader, for a test that
// writes no log line.
func newTestPageHandlers(appReader AppReader) pageHandlers {
	return pageHandlers{appReader: appReader, gatewayURL: testGatewayURL}
}

// readAppPageData must give the phase of the app, the reason, the app's URL, the image
// digest and the hosts that the app may call, sorted.
func TestReadAppPageData(t *testing.T) {
	cannotStartReason := "the app cannot start: ErrImageNeverPull: the image is not in the node"
	fake := &fakeAppReader{
		appStatuses: map[string]deploy.AppStatus{"hello": {
			Phase:  deploy.AppPhaseCannotStart,
			Reason: cannotStartReason,
		}},
		appSpecs: map[string]deploy.AppSpec{"hello": {
			Name:        "hello",
			ImageDigest: helloImageDigest,
			ContractJSON: `{"schema_version": 1, "egress": [` +
				`{"destination": "api.openai.com"}, {"destination": "api.github.com"}]}`,
		}},
	}
	app, found, err := newTestPageHandlers(fake).readAppPageData(context.Background(), "hello")
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("readAppPageData did not find the app")
	}
	wantApp := appPageData{
		Name:        "hello",
		Phase:       deploy.AppPhaseCannotStart,
		Reason:      cannotStartReason,
		URL:         "http://hello.localhost:8901",
		ImageDigest: helloImageDigest,
		Hosts:       []string{"api.github.com", "api.openai.com"},
	}
	if !reflect.DeepEqual(app, wantApp) {
		t.Errorf("got %+v, want %+v", app, wantApp)
	}
}

// readAppPageData must not find an app whose phase is "does not exist", and must not ask
// for its AppSpec, which the cluster may not hold.
func TestReadAppPageDataOfAnAppThatDoesNotExist(t *testing.T) {
	fake := &fakeAppReader{
		appStatuses:   map[string]deploy.AppStatus{"hello": {Phase: deploy.AppPhaseDoesNotExist}},
		specReadError: errors.New("ReadAppSpec was called"),
	}
	_, found, err := newTestPageHandlers(fake).readAppPageData(context.Background(), "hello")
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Error("readAppPageData found an app that does not exist")
	}
}

func TestReadAppPageDataReturnsAnError(t *testing.T) {
	helloStatuses := map[string]deploy.AppStatus{"hello": {Phase: deploy.AppPhaseRunning}}
	cases := []struct {
		name      string
		appReader AppReader
		wantError string
	}{
		{
			name:      "ReadAppStatus returns an error",
			appReader: &fakeAppReader{readError: errors.New("the fake cluster is down")},
			wantError: "the fake cluster is down",
		},
		{
			name: "ReadAppSpec returns an error",
			appReader: &fakeAppReader{
				appStatuses:   helloStatuses,
				specReadError: errors.New("the fake cluster is down"),
			},
			wantError: "the fake cluster is down",
		},
		{
			// Security: the error does not quote the contract, which can be 1 MiB long.
			name: "a contract that the egress proxy refuses",
			appReader: &fakeAppReader{
				appStatuses: helloStatuses,
				appSpecs: map[string]deploy.AppSpec{
					"hello": {ContractJSON: contractWithAPath},
				},
			},
			wantError: "the egress proxy refuses the contract that was published for the app " +
				`"hello"`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			handlers := newTestPageHandlers(c.appReader)
			_, _, err := handlers.readAppPageData(context.Background(), "hello")
			if err == nil || err.Error() != c.wantError {
				t.Errorf("got the error %v, want %q", err, c.wantError)
			}
		})
	}
}

// The tile of an app shows the first character of its name, in upper case. Its colour
// comes from the sum of the bytes of the name, modulo four, so that the app keeps it on
// both pages. The phase's class is the phase, with a hyphen in the place of a space.
func TestAppPageDataTileAndPhase(t *testing.T) {
	cases := []struct {
		app              appPageData
		wantTileLetter   string
		wantTileHueClass string
		wantPhaseLabel   string
		wantPhaseClass   string
	}{
		{
			app:              appPageData{Name: "wiki", Phase: deploy.AppPhaseRunning},
			wantTileLetter:   "W",
			wantTileHueClass: "hue-60",
			wantPhaseLabel:   "Running",
			wantPhaseClass:   "running",
		},
		{
			app:              appPageData{Name: "invoice-reader", Phase: deploy.AppPhaseStarting},
			wantTileLetter:   "I",
			wantTileHueClass: "hue-155",
			wantPhaseLabel:   "Starting",
			wantPhaseClass:   "starting",
		},
		{
			app:              appPageData{Name: "team-lunch", Phase: deploy.AppPhaseCannotStart},
			wantTileLetter:   "T",
			wantTileHueClass: "hue-250",
			wantPhaseLabel:   "Cannot start",
			wantPhaseClass:   "cannot-start",
		},
		{
			app:              appPageData{Name: "3-holiday-planner", Phase: deploy.AppPhaseRunning},
			wantTileLetter:   "3",
			wantTileHueClass: "hue-300",
			wantPhaseLabel:   "Running",
			wantPhaseClass:   "running",
		},
	}

	for _, c := range cases {
		t.Run(c.app.Name, func(t *testing.T) {
			if got := c.app.TileLetter(); got != c.wantTileLetter {
				t.Errorf("got the tile's letter %q, want %q", got, c.wantTileLetter)
			}
			if got := c.app.TileHueClass(); got != c.wantTileHueClass {
				t.Errorf("got the tile's class %q, want %q", got, c.wantTileHueClass)
			}
			if got := c.app.PhaseLabel(); got != c.wantPhaseLabel {
				t.Errorf("got the phase's label %q, want %q", got, c.wantPhaseLabel)
			}
			if got := c.app.PhaseClass(); got != c.wantPhaseClass {
				t.Errorf("got the phase's class %q, want %q", got, c.wantPhaseClass)
			}
		})
	}
}
