package console

import (
	"context"
	"maps"
	"slices"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// A fakeAppReader is an AppReader that talks to no cluster. It returns the apps, the
// statuses, the PublishRequests and the errors that the test chose. An app that the test
// did not choose has the phase "does not exist".
type fakeAppReader struct {
	// appStatuses holds the status of each app of the fake cluster, by app name.
	// ListAppNames returns its keys, sorted.
	appStatuses map[string]deploy.AppStatus
	// appSpecs holds the AppSpec of each app of the fake cluster, by app name.
	appSpecs  map[string]deploy.AppSpec
	listError error
	// readError is the error of ReadAppStatus, and specReadError the error of ReadAppSpec.
	readError     error
	specReadError error
	// publishRequests holds the PublishRequests of the fake cluster, by ID.
	publishRequests map[string]deploy.PublishRequest
	// publishRequestReadError is the error of ReadPublishRequest, and
	// publishRequestListError the error of ListPublishRequests.
	publishRequestReadError error
	publishRequestListError error
}

func (f *fakeAppReader) ListAppNames(ctx context.Context) ([]string, error) {
	return slices.Sorted(maps.Keys(f.appStatuses)), f.listError
}

func (f *fakeAppReader) ReadAppSpec(ctx context.Context, appName string) (deploy.AppSpec, error) {
	return f.appSpecs[appName], f.specReadError
}

func (f *fakeAppReader) ReadAppStatus(
	ctx context.Context,
	appName string,
) (deploy.AppStatus, error) {
	appStatus, found := f.appStatuses[appName]
	if !found {
		return deploy.AppStatus{Phase: deploy.AppPhaseDoesNotExist}, f.readError
	}
	return appStatus, f.readError
}

func (f *fakeAppReader) ReadPublishRequest(
	ctx context.Context,
	publishRequestID string,
) (deploy.PublishRequest, bool, error) {
	publishRequest, found := f.publishRequests[publishRequestID]
	return publishRequest, found, f.publishRequestReadError
}

func (f *fakeAppReader) ListPublishRequests(
	ctx context.Context,
) ([]deploy.PublishRequest, error) {
	var publishRequests []deploy.PublishRequest
	for _, publishRequestID := range slices.Sorted(maps.Keys(f.publishRequests)) {
		publishRequests = append(publishRequests, f.publishRequests[publishRequestID])
	}
	return publishRequests, f.publishRequestListError
}
