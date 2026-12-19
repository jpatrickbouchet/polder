package api

import (
	"context"
	"errors"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// The messages of the log lines that an appService writes when the cluster does not give
// a PublishRequest, does not create one, does not list the PublishRequests, or does not
// delete one.
const (
	failedPublishRequestReadLogMessage   = "the cluster did not give a PublishRequest"
	failedPublishRequestCreateLogMessage = "the cluster did not create a PublishRequest"
	failedPublishRequestListLogMessage   = "the cluster did not list the PublishRequests"
	failedPublishRequestDeleteLogMessage = "the cluster did not delete a PublishRequest"
)

// errPublishRequestNotRefused is the error of RefusePublishRequest when the cluster does
// not delete the PublishRequest.
var errPublishRequestNotRefused = errors.New("the PublishRequest is not refused")

// errPublishRequestApprovalNotFinished is the error of ApprovePublishRequest when the
// cluster fails, and when checkAppSpec refuses the app of the PublishRequest.
var errPublishRequestApprovalNotFinished = errors.New(
	"the approval of the PublishRequest did not finish")

// RefusePublishRequest deletes the PublishRequest whose ID is publishRequestID. It
// publishes nothing and changes no app. A PublishRequest that does not exist is not an
// error, so that a second call with the same ID succeeds. For an ID that is not valid,
// it sends nothing to the cluster and returns no error.
func (s appService) RefusePublishRequest(ctx context.Context, publishRequestID string) error {
	// Security: a log line holds the ID only after it is checked. An ID that is not
	// checked can be as long as the request. A caller could then write large lines,
	// which fill the node's disk and hide the lines that matter.
	if !deploy.IsValidPublishRequestID(publishRequestID) {
		return nil
	}
	if err := s.deployer.DeletePublishRequest(ctx, publishRequestID); err != nil {
		s.logger.Error(failedPublishRequestDeleteLogMessage,
			"publish_request_id", publishRequestID, "error", err)
		// Security: the error leaves out what the cluster answered, which the log line
		// above holds. The cluster's answer names addresses and objects of the cluster,
		// and an answer of polder-server that repeated it would show how the cluster is
		// built.
		return errPublishRequestNotRefused
	}
	return nil
}

// ApprovePublishRequest reads the PublishRequest whose ID is publishRequestID, publishes
// its app, then deletes every PublishRequest that names that app. It returns the name of
// the app. The found result reports whether the PublishRequest exists. For an ID that is
// not valid, it sends nothing to the cluster, and found is false. When the app is not
// published, every PublishRequest stays. When the list or a delete fails, the app is
// published and the PublishRequest whose ID is publishRequestID stays. A second call with
// the same ID then publishes the same app again, and deletes what is left.
func (s appService) ApprovePublishRequest(
	ctx context.Context,
	publishRequestID string,
) (appName string, found bool, err error) {
	// Security: a log line holds the ID only after it is checked, as in
	// RefusePublishRequest.
	if !deploy.IsValidPublishRequestID(publishRequestID) {
		return "", false, nil
	}
	publishRequest, found, err := s.deployer.ReadPublishRequest(ctx, publishRequestID)
	if err != nil {
		s.logger.Error(failedPublishRequestReadLogMessage,
			"publish_request_id", publishRequestID, "error", err)
		// Security: the error leaves out what the cluster answered, as the error of
		// RefusePublishRequest does.
		return "", false, errPublishRequestApprovalNotFinished
	}
	if !found {
		return "", false, nil
	}
	// Checks the app as publishApp does, with the same log line and the same count. A
	// person with rights on the cluster can write a PublishRequest object by hand, and the
	// cluster's API checks neither its app name, nor its image digest, nor its contract.
	// Without the checks, the cluster would receive an app whose contract its egress
	// proxy refuses, and that egress proxy stops when it starts.
	if appRefusal := s.checkAppSpec(publishRequest.AppSpec); appRefusal != nil {
		return "", false, errPublishRequestApprovalNotFinished
	}
	// Deploys without publishApp, which would delete the PublishRequest first. The
	// PublishRequest must stay when the deploy fails, so that a person can approve again.
	if appRefusal := s.deployApp(ctx, publishRequest.AppSpec); appRefusal != nil {
		return "", false, errPublishRequestApprovalNotFinished
	}
	// Deletes every PublishRequest that names the app. One that stayed could be approved
	// after this one, and that approval would put an older version of the app back. This
	// PublishRequest is deleted last, so that a person can approve it again when the
	// delete of another one fails.
	appName = publishRequest.AppSpec.Name
	if err := s.deleteAppPublishRequests(ctx, appName, publishRequestID); err != nil {
		// Security: the error leaves out what the cluster answered, as above.
		return "", false, errPublishRequestApprovalNotFinished
	}
	return appName, true, nil
}
