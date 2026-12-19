package deploy

import (
	"context"
	"fmt"
	"strconv"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// An AppPhase is the name of one of the five phases that an app can be in. These phases
// are specific to Polder. Kubernetes does not have them. Polder works four of them out
// from what Kubernetes reports on the pods of the app and of its egress proxy, and the
// fifth from the PublishRequests.
//
// The phase of an app changes when:
//   - Deploy sends a new version of the app or of its egress proxy.
//   - The pods of that version become ready.
//   - One of those pods gets stuck on an error.
//   - A PublishRequest that names the app is created or deleted, while the cluster does
//     not have the app.
type AppPhase string

const (
	// AppPhaseDoesNotExist means that the cluster does not have the app, or not its egress
	// proxy.
	AppPhaseDoesNotExist AppPhase = "does not exist"
	// AppPhaseStarting means that a new version is not ready yet, with nothing wrong so far.
	AppPhaseStarting AppPhase = "starting"
	// AppPhaseRunning means that the egress proxy and the app are both ready, in their latest
	// version.
	AppPhaseRunning AppPhase = "running"
	// AppPhaseCannotStart means that the latest version of the egress proxy or of the app
	// is stuck on an error.
	AppPhaseCannotStart AppPhase = "cannot start"
	// AppPhaseWaitingForApproval means that the cluster does not have the app, and that a
	// PublishRequest names it. ReadAppStatus never reports that phase, because it does
	// not read the PublishRequests.
	AppPhaseWaitingForApproval AppPhase = "waiting for approval"
)

// An AppStatus is what ReadAppStatus reports about an app: its phase, and the reason.
type AppStatus struct {
	Phase AppPhase
	// Reason says why the app is in that phase, in the words of the person who publishes.
	// It is empty when the app runs, and when it does not exist.
	Reason string
}

// The names of the two Deployments that Polder creates for an app: the app itself, and
// its egress proxy.
const (
	appDeploymentName         = "app"
	egressProxyDeploymentName = "egress-proxy"
)

// deploymentPlainNames holds the words that name each Deployment in a sentence, such as
// "the latest version of the egress proxy is not ready yet".
var deploymentPlainNames = map[string]string{
	appDeploymentName:         "app",
	egressProxyDeploymentName: "egress proxy",
}

// The reasons that Kubernetes gives for a container that waits and cannot start. Each
// one is a fixed word of the kubelet.
const (
	errImagePullWaitingReason      = "ErrImagePull"
	imagePullBackOffWaitingReason  = "ImagePullBackOff"
	invalidImageNameWaitingReason  = "InvalidImageName"
	errImageNeverPullWaitingReason = "ErrImageNeverPull"
	crashLoopBackOffWaitingReason  = "CrashLoopBackOff"
	runContainerErrorWaitingReason = "RunContainerError"
)

// The sentences that say why an app cannot start. They hold the words of the person who
// publishes, and no word of the cluster.
const (
	appImageNotPulledSentence = "Polder could not get the app's image: push the image " +
		"under the app's name, and publish with the digest that the push gave"
	appProgramStopsSentence = "the app's program stops right after it starts"
	appCannotStartSentence  = "Polder could not start the app"
	// The egress proxy is Polder's own, and the person who publishes can correct nothing
	// in it. So it has one sentence, whatever the cause.
	egressProxyCannotStartSentence = "Polder could not start the app's egress proxy"
)

// The three kinds of objects that ReadAppStatus asks Kubernetes for.
var (
	deploymentsResource = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	replicaSetsResource = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "replicasets"}
	podsResource        = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
)

// ReadAppStatus asks Kubernetes which phase the app called appName is in. It changes
// nothing in the cluster. An app that does not exist is a phase, and not an error.
func (d *KubernetesDeployer) ReadAppStatus(ctx context.Context, appName string) (AppStatus, error) {
	appStatus := AppStatus{Phase: AppPhaseRunning}
	appNamespaceName := appNamespaceNamePrefix + appName
	// The app comes first: without its Deployment, there is no app to speak of.
	for _, deploymentName := range []string{appDeploymentName, egressProxyDeploymentName} {
		deploymentStatus, err := d.readDeploymentStatus(ctx, appNamespaceName, deploymentName)
		if err != nil {
			return AppStatus{}, fmt.Errorf("reading the status of the app %q: %w", appName, err)
		}
		switch deploymentStatus.Phase {
		case AppPhaseDoesNotExist, AppPhaseCannotStart:
			return deploymentStatus, nil
		case AppPhaseStarting:
			appStatus = deploymentStatus
		}
	}
	return appStatus, nil
}

// readDeploymentStatus asks Kubernetes which phase the app or its egress proxy is in.
// deploymentName is appDeploymentName or egressProxyDeploymentName.
func (d *KubernetesDeployer) readDeploymentStatus(ctx context.Context, namespaceName, deploymentName string) (AppStatus, error) {
	deployment, err := d.kubernetesClient.Resource(deploymentsResource).Namespace(namespaceName).Get(ctx, deploymentName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return AppStatus{Phase: AppPhaseDoesNotExist}, nil
	}
	if err != nil {
		return AppStatus{}, fmt.Errorf("reading the Deployment %q: %w", deploymentName, err)
	}
	// readNumber reads one number of the Deployment. A missing number reads as zero.
	readNumber := func(fields ...string) int64 {
		number, _, _ := unstructured.NestedInt64(deployment.Object, fields...)
		return number
	}
	desiredReplicas := readNumber("spec", "replicas")
	updatedReplicas := readNumber("status", "updatedReplicas")
	totalReplicas := readNumber("status", "replicas")
	availableReplicas := readNumber("status", "availableReplicas")
	plainName := deploymentPlainNames[deploymentName]
	startingReason := fmt.Sprintf("the latest version of the %s is not ready yet", plainName)
	starting := AppStatus{Phase: AppPhaseStarting, Reason: startingReason}
	// The Deployment was just changed, and Kubernetes has not processed the change yet.
	if readNumber("status", "observedGeneration") < deployment.GetGeneration() {
		return starting, nil
	}
	// The same three checks as "kubectl rollout status".
	if updatedReplicas == desiredReplicas && totalReplicas == desiredReplicas && availableReplicas == desiredReplicas {
		return AppStatus{Phase: AppPhaseRunning}, nil
	}
	stuckWaitingReason, err := d.findStuckWaitingReason(ctx, namespaceName, deploymentName)
	if err != nil {
		return AppStatus{}, err
	}
	if stuckWaitingReason == "" {
		return starting, nil
	}
	reason := egressProxyCannotStartSentence
	if deploymentName == appDeploymentName {
		reason = chooseAppStuckSentence(stuckWaitingReason)
	}
	if availableReplicas > 0 {
		// The stuck pod is not ready, so the pod that is ready is of the version before.
		reason = fmt.Sprintf(
			"the new version of the %s cannot start, and the version before still runs: %s",
			plainName, reason)
	}
	return AppStatus{Phase: AppPhaseCannotStart, Reason: reason}, nil
}

// chooseAppStuckSentence returns what Polder says for an app whose container waits and
// cannot start. waitingReason is the reason that Kubernetes gives for it.
func chooseAppStuckSentence(waitingReason string) string {
	switch waitingReason {
	case errImagePullWaitingReason, imagePullBackOffWaitingReason,
		invalidImageNameWaitingReason, errImageNeverPullWaitingReason:
		return appImageNotPulledSentence
	case crashLoopBackOffWaitingReason, runContainerErrorWaitingReason:
		return appProgramStopsSentence
	default:
		return appCannotStartSentence
	}
}

// findStuckWaitingReason returns the reason that Kubernetes gives for a container of the
// latest version that waits and cannot start, such as "CrashLoopBackOff". It returns an
// empty text when none is stuck.
func (d *KubernetesDeployer) findStuckWaitingReason(
	ctx context.Context,
	namespaceName, deploymentName string,
) (string, error) {
	// In the manifests, the pods of a Deployment carry its name in the label "role".
	listOptions := metav1.ListOptions{LabelSelector: "role=" + deploymentName}
	replicaSets, err := d.kubernetesClient.Resource(replicaSetsResource).Namespace(namespaceName).List(ctx, listOptions)
	if err != nil {
		return "", fmt.Errorf("listing the ReplicaSets of the Deployment %q: %w", deploymentName, err)
	}
	pods, err := d.kubernetesClient.Resource(podsResource).Namespace(namespaceName).List(ctx, listOptions)
	if err != nil {
		return "", fmt.Errorf("listing the pods of the Deployment %q: %w", deploymentName, err)
	}
	// The ReplicaSet with the highest revision holds the pods of the latest version.
	latestRevision, latestReplicaSet := 0, unstructured.Unstructured{}
	for _, replicaSet := range replicaSets.Items {
		revision, _ := strconv.Atoi(replicaSet.GetAnnotations()["deployment.kubernetes.io/revision"])
		if revision > latestRevision {
			latestRevision, latestReplicaSet = revision, replicaSet
		}
	}
	for _, pod := range pods.Items {
		// Only the pods of the latest version count.
		if !metav1.IsControlledBy(&pod, &latestReplicaSet) {
			continue
		}
		containerStatuses, _, _ := unstructured.NestedSlice(pod.Object, "status", "containerStatuses")
		for _, containerStatus := range containerStatuses {
			waiting, _, _ := unstructured.NestedStringMap(containerStatus.(map[string]any), "state", "waiting")
			// These two reasons are normal while a container starts. Any other is an error.
			if waiting["reason"] != "" && waiting["reason"] != "ContainerCreating" && waiting["reason"] != "PodInitializing" {
				// Security: the message that Kubernetes gives beside the reason is never
				// read. It is free text of the cluster, which names its registry and can
				// hold a text that the app's image chose. A caller could otherwise read
				// how the cluster is built, and put a text of its own in the console.
				return waiting["reason"], nil
			}
		}
	}
	return "", nil
}
