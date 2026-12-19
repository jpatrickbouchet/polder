package console

import (
	"net/http"
	"slices"
	"strings"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// An appListData holds what the list of apps shows.
type appListData struct {
	// Rows holds one row per app, sorted by the app's name.
	Rows []appListRow
}

// An appListRow holds what one row of the list of apps shows: a published app, or an app
// that is not published and that a PublishRequest asks to publish.
type appListRow struct {
	App appPageData
	// Published reports whether the app is published.
	Published bool
}

// An appListFigures holds the figures above the table of the list of apps: the number of
// apps, the number of published apps in each phase, and the number of apps that a
// PublishRequest names.
type appListFigures struct {
	Apps               int
	Running            int
	Starting           int
	CannotStart        int
	WaitingForApproval int
}

// serveAppList answers GET /console/apps with the list of apps: each published app, and
// each app that is not published and that a PublishRequest asks to publish. An app whose
// publish stopped before its Deployments were sent is not published.
func (h pageHandlers) serveAppList(w http.ResponseWriter, r *http.Request) {
	appNames, err := h.appReader.ListAppNames(r.Context())
	if err != nil {
		h.writeFailedAppRead(w, r, err)
		return
	}
	var appList appListData
	for _, appName := range appNames {
		app, found, err := h.readAppPageData(r.Context(), appName)
		if err != nil {
			h.writeFailedAppRead(w, r, err)
			return
		}
		if found {
			appList.Rows = append(appList.Rows, appListRow{App: app, Published: true})
		}
	}
	publishRequests, err := h.appReader.ListPublishRequests(r.Context())
	if err != nil {
		h.writeFailedAppRead(w, r, err)
		return
	}
	appList.Rows = addPublishRequests(appList.Rows, publishRequests)
	h.writePage(w, http.StatusOK, "app-list.html", appList)
}

// addPublishRequests gives the row of a published app the ID of the PublishRequest that
// names the app, and adds a row with that ID for an app that has no row. It returns the
// rows sorted by the app's name. When several PublishRequests name one app, the row
// holds the ID of the first one. A PublishRequest whose ID, app name or contract is not
// valid changes nothing, because its page cannot show it.
func addPublishRequests(
	rows []appListRow,
	publishRequests []deploy.PublishRequest,
) []appListRow {
	rowIndexes := map[string]int{}
	for rowIndex, row := range rows {
		rowIndexes[row.App.Name] = rowIndex
	}
	for _, publishRequest := range publishRequests {
		requestedApp, err := buildRequestedAppPageData(publishRequest.AppSpec)
		if err != nil || !deploy.IsValidPublishRequestID(publishRequest.ID) {
			continue
		}
		rowIndex, hasRow := rowIndexes[requestedApp.Name]
		if !hasRow {
			rowIndexes[requestedApp.Name] = len(rows)
			requestedApp.WaitingPublishRequestID = publishRequest.ID
			rows = append(rows, appListRow{App: requestedApp})
			continue
		}
		if rows[rowIndex].App.WaitingPublishRequestID == "" {
			rows[rowIndex].App.WaitingPublishRequestID = publishRequest.ID
		}
	}
	slices.SortFunc(rows, func(firstRow, secondRow appListRow) int {
		return strings.Compare(firstRow.App.Name, secondRow.App.Name)
	})
	return rows
}

// Figures counts the apps of the list, its published apps in each phase, and its apps
// that a PublishRequest names.
func (d appListData) Figures() appListFigures {
	figures := appListFigures{Apps: len(d.Rows)}
	for _, row := range d.Rows {
		if row.App.WaitingPublishRequestID != "" {
			figures.WaitingForApproval++
		}
		switch row.App.Phase {
		case deploy.AppPhaseRunning:
			figures.Running++
		case deploy.AppPhaseStarting:
			figures.Starting++
		case deploy.AppPhaseCannotStart:
			figures.CannotStart++
		}
	}
	return figures
}
