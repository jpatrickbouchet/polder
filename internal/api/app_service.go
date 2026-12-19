package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/jpatrickbouchet/polder/internal/console"
	"github.com/jpatrickbouchet/polder/internal/deploy"
	"github.com/jpatrickbouchet/polder/internal/egressproxy"
)

// A Deployer deploys an app from its AppSpec. It lists the apps. It reads the AppSpec and
// the status of an app. It creates, reads, lists and deletes PublishRequests. The program
// polder-server uses a *deploy.KubernetesDeployer, which does all of it through
// Kubernetes.
type Deployer interface {
	Deploy(ctx context.Context, appSpec deploy.AppSpec) error
	ListAppNames(ctx context.Context) ([]string, error)
	ReadAppSpec(ctx context.Context, appName string) (deploy.AppSpec, error)
	ReadAppStatus(ctx context.Context, appName string) (deploy.AppStatus, error)
	CreatePublishRequest(ctx context.Context, appSpec deploy.AppSpec) (string, error)
	ReadPublishRequest(
		ctx context.Context,
		publishRequestID string,
	) (publishRequest deploy.PublishRequest, found bool, err error)
	ListPublishRequests(ctx context.Context) ([]deploy.PublishRequest, error)
	DeletePublishRequest(ctx context.Context, publishRequestID string) error
}

// The sentences that refuse an app, and the reason of the phase "waiting for approval".
// Each refusal says what is wrong, in the words of the person who publishes. It also
// says what to do, when a request can be sent again or corrected. None holds an error of
// the cluster. In refusedContractSentence, %s stands for the reason that the egress proxy
// gave.
const (
	invalidAppNameSentence = "The app name is not valid. Use at most 59 lower-case letters, " +
		"digits and hyphens, with a letter or a digit at each end."
	invalidImageDigestSentence = "The image digest is not valid. Send the digest that the " +
		"push of the app's image gave: sha256: followed by 64 characters, each a digit " +
		"or a letter from a to f."
	refusedContractSentence = "The egress proxy refuses the contract: %s. Correct the " +
		"contract as the guide shows it."
	failedPublishSentence    = "Polder could not publish the app. Publishing again is safe."
	failedStatusReadSentence = "Polder could not read the status of the app. Send the same " +
		"request again."
	appNotPublishedSentence  = "The app is not published."
	waitingForApprovalReason = "a person has not approved the hosts of the app yet"
)

// The messages of the log lines that an appService writes, and the reasons that the line
// of a refused publish gives. A reason is a fixed text, so that a line never holds what
// the caller sent.
const (
	publishedAppLogMessage     = "polder-server published an app"
	waitingPublishLogMessage   = "polder-server created a PublishRequest, and published no app"
	refusedPublishLogMessage   = "polder-server refused a publish"
	refusedDeployLogMessage    = "the cluster did not accept an app"
	failedStatusReadLogMessage = "the cluster did not give the status of an app"
	failedAppReadLogMessage    = "the cluster did not give what was published for an app"
	failedAnswerLogMessage     = "polder-server did not write an answer"
	bodyTooLargeReason         = "the body is larger than 1 MiB"
	unexpectedBodyReason       = "the body is not the JSON object that Polder expects"
	missingMemberReason        = "the body lacks the image digest or the contract"
	invalidAppNameReason       = "the app name is not valid"
	invalidImageDigestReason   = "the image digest is not valid"
	refusedContractReason      = "the egress proxy refuses the contract"
)

// imageDigestPattern matches the digest of an image, as a registry gives it after a push.
var imageDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// A refusal says why Polder does not do what a request asks.
type refusal struct {
	// statusCode is the HTTP status code that goes with the refusal.
	statusCode int
	// sentence says what is wrong, and what to do when the caller can do something.
	sentence string
}

// An appService publishes apps and reads their status. It publishes the app of a
// PublishRequest that a person approves, and deletes a PublishRequest that a person
// refuses. It holds the checks that do not depend on how a request arrives.
type appService struct {
	logger *slog.Logger
	// publishesCounter counts the publishes, by result.
	publishesCounter *prometheus.CounterVec
	deployer         Deployer
	// gatewayURL is the URL at which a browser reaches the cluster's gateway.
	gatewayURL *url.URL
	// consoleURL is the URL at which a browser reaches the console.
	consoleURL *url.URL
}

// checkAppName returns a refusal if appName is not a valid app name.
func checkAppName(appName string) *refusal {
	if !deploy.IsValidAppName(appName) {
		return &refusal{statusCode: http.StatusBadRequest, sentence: invalidAppNameSentence}
	}
	return nil
}

// recordRefusedPublish writes the log line of a publish that polder-server refuses, and
// counts that publish. The line holds reason and logAttributes.
func (s appService) recordRefusedPublish(reason string, logAttributes ...any) {
	s.logger.Info(refusedPublishLogMessage, append(logAttributes, "reason", reason)...)
	s.publishesCounter.WithLabelValues(refusedResult).Inc()
}

// publishApp checks the name, the image digest and the contract of the app, and deletes
// every PublishRequest that names the app. It then sends the app to Kubernetes, unless
// the contract holds a new host, as hasNewHost says. In that case it sends no app,
// creates a PublishRequest, and returns the URL of the page where a person approves or
// refuses it. It does not wait for the app to run. It writes one log line and counts one
// publish, with its result: the app is published, the publish waits, the publish is
// refused, or the cluster failed.
func (s appService) publishApp(ctx context.Context, appSpec deploy.AppSpec) (string, *refusal) {
	if appRefusal := s.checkAppSpec(appSpec); appRefusal != nil {
		return "", appRefusal
	}
	// Deletes the PublishRequests that name the app before any other change. A
	// PublishRequest that stayed could be approved after this publish, and the approval
	// would put an older version of the app back. When a later step fails, they stay
	// deleted, and the caller publishes again.
	if err := s.deleteAppPublishRequests(ctx, appSpec.Name, ""); err != nil {
		return "", s.refuseFailedPublish()
	}
	// Security: sends an app to Kubernetes with no approval only when its contract holds
	// no new host. The coding assistant writes the contract, and the egress proxy lets
	// the app call each host of it. With no approval, an app could send what it reads to
	// a host that no person saw, which is data exfiltration.
	contractHasNewHost, err := s.hasNewHost(ctx, appSpec)
	if err != nil {
		s.logger.Error(failedAppReadLogMessage, "app_name", appSpec.Name, "error", err)
		return "", s.refuseFailedPublish()
	}
	if !contractHasNewHost {
		return "", s.deployApp(ctx, appSpec)
	}
	publishRequestID, err := s.deployer.CreatePublishRequest(ctx, appSpec)
	if err != nil {
		s.logger.Error(failedPublishRequestCreateLogMessage,
			"app_name", appSpec.Name, "error", err)
		return "", s.refuseFailedPublish()
	}
	s.logger.Info(waitingPublishLogMessage, "app_name", appSpec.Name,
		"image_digest", appSpec.ImageDigest, "publish_request_id", publishRequestID)
	s.publishesCounter.WithLabelValues(waitingResult).Inc()
	return console.BuildPublishRequestPageURL(s.consoleURL, publishRequestID).String(), nil
}

// hasNewHost reports whether the contract of appSpec holds a new host: a host that the
// contract of the published app does not hold. The app's egress proxy enforces that
// contract. For an app that is not published, every host is new. It changes nothing in
// the cluster. It returns an error when the egress proxy refuses the contract of appSpec,
// and when a read of the cluster fails. It does not prove that a person approved the
// hosts of the published app.
func (s appService) hasNewHost(ctx context.Context, appSpec deploy.AppSpec) (bool, error) {
	requestedContract, err := egressproxy.LoadContract(strings.NewReader(appSpec.ContractJSON))
	if err != nil {
		return false, err
	}
	if len(requestedContract.Hosts()) == 0 {
		return false, nil
	}
	appStatus, err := s.deployer.ReadAppStatus(ctx, appSpec.Name)
	if err != nil {
		return false, err
	}
	if appStatus.Phase == deploy.AppPhaseDoesNotExist {
		return true, nil
	}
	publishedAppSpec, err := s.deployer.ReadAppSpec(ctx, appSpec.Name)
	if err != nil {
		return false, err
	}
	publishedContract, err := egressproxy.LoadContract(
		strings.NewReader(publishedAppSpec.ContractJSON))
	if err != nil {
		// Security: fails closed. Reports a new host when the egress proxy refuses the
		// published contract. An answer of no new host would publish the hosts of
		// appSpec with no approval.
		return true, nil
	}
	for _, host := range requestedContract.Hosts() {
		if !publishedContract.Allows(host) {
			return true, nil
		}
	}
	return false, nil
}

// checkAppSpec returns a refusal if the name, the image digest or the contract of the app
// is not valid. In that case, it writes the log line of a refused publish, and counts
// that publish.
func (s appService) checkAppSpec(appSpec deploy.AppSpec) *refusal {
	// Security: a log line holds the app's name and the image digest only after they are
	// checked. A checked name is at most 59 characters. A name that is not checked can be
	// as long as the request. A caller could then write large lines, which fill the node's
	// disk and hide the lines that matter.
	if appNameRefusal := checkAppName(appSpec.Name); appNameRefusal != nil {
		s.recordRefusedPublish(invalidAppNameReason)
		return appNameRefusal
	}
	if !imageDigestPattern.MatchString(appSpec.ImageDigest) {
		s.recordRefusedPublish(invalidImageDigestReason, "app_name", appSpec.Name)
		return &refusal{statusCode: http.StatusBadRequest, sentence: invalidImageDigestSentence}
	}
	// The egress proxy's own loader checks the contract, so the egress proxy accepts what
	// is published.
	if _, err := egressproxy.LoadContract(strings.NewReader(appSpec.ContractJSON)); err != nil {
		// Security: the line leaves out the loader's error, which quotes the contract.
		s.recordRefusedPublish(refusedContractReason, "app_name", appSpec.Name)
		return &refusal{
			statusCode: http.StatusBadRequest,
			sentence:   fmt.Sprintf(refusedContractSentence, err),
		}
	}
	return nil
}

// deleteAppPublishRequests deletes every PublishRequest that names the app called
// appName, valid or not. It deletes the one whose ID is publishRequestIDToDeleteLast
// after the others. An empty publishRequestIDToDeleteLast asks for no order. When the
// cluster fails, it writes one log line and returns the cluster's error. The
// PublishRequests that it deleted before stay deleted.
func (s appService) deleteAppPublishRequests(
	ctx context.Context,
	appName string,
	publishRequestIDToDeleteLast string,
) error {
	publishRequests, err := s.deployer.ListPublishRequests(ctx)
	if err != nil {
		s.logger.Error(failedPublishRequestListLogMessage, "app_name", appName, "error", err)
		return err
	}
	var publishRequestIDs []string
	for _, publishRequest := range publishRequests {
		if publishRequest.AppSpec.Name != appName {
			continue
		}
		if publishRequest.ID != publishRequestIDToDeleteLast {
			publishRequestIDs = append(publishRequestIDs, publishRequest.ID)
		}
	}
	if publishRequestIDToDeleteLast != "" {
		publishRequestIDs = append(publishRequestIDs, publishRequestIDToDeleteLast)
	}
	for _, publishRequestID := range publishRequestIDs {
		if err := s.deployer.DeletePublishRequest(ctx, publishRequestID); err != nil {
			s.logger.Error(failedPublishRequestDeleteLogMessage,
				"app_name", appName, "publish_request_id", publishRequestID, "error", err)
			return err
		}
	}
	return nil
}

// deployApp sends the app to Kubernetes, with no check. It writes one log line and counts
// one publish, with its result: the app is published, or the cluster did not accept it.
func (s appService) deployApp(ctx context.Context, appSpec deploy.AppSpec) *refusal {
	if err := s.deployer.Deploy(ctx, appSpec); err != nil {
		s.logger.Error(refusedDeployLogMessage,
			"app_name", appSpec.Name, "image_digest", appSpec.ImageDigest, "error", err)
		return s.refuseFailedPublish()
	}
	s.logger.Info(publishedAppLogMessage,
		"app_name", appSpec.Name, "image_digest", appSpec.ImageDigest)
	s.publishesCounter.WithLabelValues(publishedResult).Inc()
	return nil
}

// refuseFailedPublish counts a publish that failed in the cluster, and returns the refusal
// that answers the request.
func (s appService) refuseFailedPublish() *refusal {
	s.publishesCounter.WithLabelValues(failedResult).Inc()
	// Security: the answer leaves out the cluster's error, which a log line holds. That
	// error names addresses and objects of the cluster, and a caller could read from it
	// how the cluster is built.
	return &refusal{statusCode: http.StatusBadGateway, sentence: failedPublishSentence}
}

// readAppStatus returns the body that answers a request for the status of the app called
// appName. It changes nothing in the cluster. An app that the cluster does not have gets
// the phase "waiting for approval" when a PublishRequest names it, and is a refusal
// otherwise. For a published app, the body gives the image digest and the hosts of the
// published version, so that a caller can tell whether a person approved a version that
// waited. It writes a log line only when a read of the cluster failed.
func (s appService) readAppStatus(ctx context.Context, appName string) (appStatusBody, *refusal) {
	if appNameRefusal := checkAppName(appName); appNameRefusal != nil {
		return appStatusBody{}, appNameRefusal
	}
	appStatus, err := s.deployer.ReadAppStatus(ctx, appName)
	if err != nil {
		return appStatusBody{}, s.refuseFailedStatusRead(appName, err)
	}
	publishRequests, err := s.deployer.ListPublishRequests(ctx)
	if err != nil {
		return appStatusBody{}, s.refuseFailedStatusRead(appName, err)
	}
	// Chooses the PublishRequest as the console does, so that the URL leads to the page
	// that the console links to for the app.
	publishRequestID := console.FindWaitingPublishRequestID(publishRequests, appName)
	approvalURL := ""
	if publishRequestID != "" {
		approvalURL = console.BuildPublishRequestPageURL(s.consoleURL, publishRequestID).String()
	}
	phase, reason := appStatus.Phase, appStatus.Reason
	imageDigest := ""
	// Starts from a list that is not nil. The MCP library writes a nil list as null, and
	// a coding assistant then gets null where the tool declares a list of hosts.
	hosts := []string{}
	if phase == deploy.AppPhaseDoesNotExist {
		if publishRequestID == "" {
			return appStatusBody{}, &refusal{
				statusCode: http.StatusNotFound,
				sentence:   appNotPublishedSentence,
			}
		}
		phase, reason = deploy.AppPhaseWaitingForApproval, waitingForApprovalReason
	} else {
		publishedAppSpec, err := s.deployer.ReadAppSpec(ctx, appName)
		if err != nil {
			return appStatusBody{}, s.refuseFailedStatusRead(appName, err)
		}
		imageDigest = publishedAppSpec.ImageDigest
		hosts = append(hosts, listHosts(publishedAppSpec.ContractJSON)...)
	}
	return appStatusBody{
		Name:        appName,
		Phase:       phase,
		Reason:      reason,
		URL:         deploy.BuildAppURL(s.gatewayURL, appName).String(),
		ImageDigest: imageDigest,
		Hosts:       hosts,
		ApprovalURL: approvalURL,
	}, nil
}

// listHosts returns the hosts that the contract in appContractJSON holds, sorted and in
// lower case. It returns no host for a contract that the egress proxy refuses, as
// hasNewHost counts no host of such a contract.
func listHosts(appContractJSON string) []string {
	appContract, err := egressproxy.LoadContract(strings.NewReader(appContractJSON))
	if err != nil {
		return nil
	}
	return appContract.Hosts()
}

// refuseFailedStatusRead writes the log line of a status that polder-server could not
// read, and returns the refusal that answers the request. The line holds appName and err.
func (s appService) refuseFailedStatusRead(appName string, err error) *refusal {
	s.logger.Error(failedStatusReadLogMessage, "app_name", appName, "error", err)
	// Security: the answer leaves out the cluster's error, as the answer of a publish
	// does.
	return &refusal{statusCode: http.StatusBadGateway, sentence: failedStatusReadSentence}
}
