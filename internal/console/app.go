package console

import (
	"context"
	"fmt"
	"strings"

	"github.com/jpatrickbouchet/polder/internal/deploy"
	"github.com/jpatrickbouchet/polder/internal/egressproxy"
)

// appPhaseLabels holds the label that the console shows for each phase of an app that
// exists.
var appPhaseLabels = map[deploy.AppPhase]string{
	deploy.AppPhaseRunning:     "Running",
	deploy.AppPhaseStarting:    "Starting",
	deploy.AppPhaseCannotStart: "Cannot start",
}

// appTileHueClasses holds the classes that give the tile of an app its colour.
var appTileHueClasses = []string{"hue-60", "hue-155", "hue-250", "hue-300"}

// An appPageData holds what the page of one app shows. A row of the list of apps shows a
// part of it.
type appPageData struct {
	Name   string
	Phase  deploy.AppPhase
	Reason string
	// URL is the URL at which a browser opens the app.
	URL         string
	ImageDigest string
	// Hosts holds the hosts that the app may call, sorted.
	Hosts []string
	// WaitingPublishRequestID is the ID of the PublishRequest that the list of apps and the
	// page of one app link to: the one that asks to publish the app, or a new version of
	// it. It is empty when no PublishRequest names the app, and on the page of a
	// PublishRequest.
	WaitingPublishRequestID string
}

// PhaseLabel returns the label of the app's phase, such as "Cannot start".
func (a appPageData) PhaseLabel() string {
	return appPhaseLabels[a.Phase]
}

// PhaseClass returns the class that gives the app's phase its colour: the phase, with a
// hyphen in the place of each space.
func (a appPageData) PhaseClass() string {
	return strings.ReplaceAll(string(a.Phase), " ", "-")
}

// TileLetter returns the letter of the app's tile: the first character of its name, in
// upper case.
func (a appPageData) TileLetter() string {
	return strings.ToUpper(a.Name[:1])
}

// TileHueClass returns the class that gives the app's tile its colour. The class is picked
// by the sum of the bytes of the app's name, so that an app has the same colour on both
// pages.
func (a appPageData) TileHueClass() string {
	byteSum := 0
	for _, nameByte := range []byte(a.Name) {
		byteSum += int(nameByte)
	}
	return appTileHueClasses[byteSum%len(appTileHueClasses)]
}

// readAppPageData returns what the console shows of the app called appName. The bool is
// false when the app does not exist.
func (h pageHandlers) readAppPageData(
	ctx context.Context,
	appName string,
) (appPageData, bool, error) {
	appStatus, err := h.appReader.ReadAppStatus(ctx, appName)
	if err != nil {
		return appPageData{}, false, err
	}
	if appStatus.Phase == deploy.AppPhaseDoesNotExist {
		return appPageData{}, false, nil
	}
	appSpec, err := h.appReader.ReadAppSpec(ctx, appName)
	if err != nil {
		return appPageData{}, false, err
	}
	contract, err := egressproxy.LoadContract(strings.NewReader(appSpec.ContractJSON))
	if err != nil {
		// Security: the error leaves out the loader's error, which quotes the contract. The
		// error goes to a log line, and a contract can be 1 MiB long. Such lines fill the
		// node's disk and hide the lines that matter.
		return appPageData{}, false, fmt.Errorf(
			"the egress proxy refuses the contract that was published for the app %q", appName)
	}
	return appPageData{
		Name:        appName,
		Phase:       appStatus.Phase,
		Reason:      appStatus.Reason,
		URL:         deploy.BuildAppURL(h.gatewayURL, appName).String(),
		ImageDigest: appSpec.ImageDigest,
		Hosts:       contract.Hosts(),
	}, true, nil
}
