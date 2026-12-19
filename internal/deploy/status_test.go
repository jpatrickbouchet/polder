package deploy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
)

// The objects of a fake cluster, in JSON. A pod names its ReplicaSet by the "uid".
const (
	fakeDeploymentJSON = `{"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": {"name": %[1]q, "namespace": "app-hello", "generation": %[2]d}, "spec": {"replicas": 1},
		"status": {"observedGeneration": %[2]d, "replicas": %[2]d, "updatedReplicas": 1, "availableReplicas": %[3]d}}`
	fakeReplicaSetJSON = `{"apiVersion": "apps/v1", "kind": "ReplicaSet",
		"metadata": {"name": %[1]q, "namespace": "app-hello", "uid": %[1]q, "labels": {"role": %[2]q},
			"annotations": {"deployment.kubernetes.io/revision": "%[3]d"}}}`
	fakePodJSON = `{"apiVersion": "v1", "kind": "Pod",
		"metadata": {"name": %[1]q, "namespace": "app-hello", "labels": {"role": %[2]q},
			"ownerReferences": [{"controller": true, "uid": %[1]q}]},
		"status": {"containerStatuses": [{"state": %[3]s}]}}`
)

// readFakeObject fills the marks of objectJSON, such as %[1]q, with values and reads the result.
func readFakeObject(objectJSON string, values ...any) *unstructured.Unstructured {
	object := &unstructured.Unstructured{}
	filledJSON := fmt.Appendf(nil, objectJSON, values...)
	if err := object.UnmarshalJSON(filledJSON); err != nil {
		panic(err)
	}
	return object
}

// fakeWaitingMessage is the message that the fake cluster gives beside the reason of a
// container that waits.
const fakeWaitingMessage = "the message of Kubernetes"

// buildFakeDeployment builds the app or its egress proxy in a fake cluster: for each version, the
// oldest first, a ReplicaSet and its pod, and then the Deployment. A pod state is "ready"
// or the reason why the pod's container waits. With no pod state, it builds nothing.
func buildFakeDeployment(deploymentName string, podStates []string) []runtime.Object {
	var objects []runtime.Object
	availableReplicas := 0
	for index, podState := range podStates {
		containerState := fmt.Sprintf(
			`{"waiting": {"reason": %q, "message": %q}}`, podState, fakeWaitingMessage)
		if podState == "ready" {
			availableReplicas++
			containerState = `{"running": {}}`
		}
		versionName := fmt.Sprintf("%s-%d", deploymentName, index+1)
		objects = append(objects, readFakeObject(fakeReplicaSetJSON, versionName, deploymentName, index+1))
		objects = append(objects, readFakeObject(fakePodJSON, versionName, deploymentName, containerState))
	}
	if len(podStates) == 0 {
		return nil
	}
	// Each version is one change to the Deployment, and has one pod.
	return append(objects, readFakeObject(fakeDeploymentJSON, deploymentName, len(podStates), availableReplicas))
}

func TestReadAppStatus(t *testing.T) {
	cases := []struct {
		name string
		// The state of the pod of each version, the oldest first. See buildFakeDeployment.
		egressProxyPodStates []string
		appPodStates         []string
		wantPhase            AppPhase
		wantReason           string
	}{
		{
			name:      "nothing was deployed",
			wantPhase: AppPhaseDoesNotExist,
		},
		{
			name:                 "the app's pod is starting",
			egressProxyPodStates: []string{"ready"},
			appPodStates:         []string{"ContainerCreating"},
			wantPhase:            AppPhaseStarting,
			wantReason:           "the latest version of the app is not ready yet",
		},
		{
			name:                 "the egress proxy and the app run",
			egressProxyPodStates: []string{"ready"},
			appPodStates:         []string{"ready"},
			wantPhase:            AppPhaseRunning,
		},
		{
			name:                 "the app's image is not pulled",
			egressProxyPodStates: []string{"ready"},
			appPodStates:         []string{"ImagePullBackOff"},
			wantPhase:            AppPhaseCannotStart,
			wantReason:           appImageNotPulledSentence,
		},
		{
			name:                 "the app's program stops",
			egressProxyPodStates: []string{"ready"},
			appPodStates:         []string{"CrashLoopBackOff"},
			wantPhase:            AppPhaseCannotStart,
			wantReason:           appProgramStopsSentence,
		},
		{
			name:                 "a reason of Kubernetes that Polder does not know",
			egressProxyPodStates: []string{"ready"},
			appPodStates:         []string{"CreateContainerConfigError"},
			wantPhase:            AppPhaseCannotStart,
			wantReason:           appCannotStartSentence,
		},
		{
			name:                 "the egress proxy cannot start",
			egressProxyPodStates: []string{"ErrImageNeverPull"},
			appPodStates:         []string{"ready"},
			wantPhase:            AppPhaseCannotStart,
			wantReason:           egressProxyCannotStartSentence,
		},
		{
			name:                 "an update whose new version cannot start",
			egressProxyPodStates: []string{"ready"},
			appPodStates:         []string{"ready", "CrashLoopBackOff"},
			wantPhase:            AppPhaseCannotStart,
			wantReason: "the new version of the app cannot start, and the version before " +
				"still runs: " + appProgramStopsSentence,
		},
		{
			name:                 "an update that replaces a version that could not start",
			egressProxyPodStates: []string{"ready"},
			appPodStates:         []string{"CrashLoopBackOff", "ContainerCreating"},
			wantPhase:            AppPhaseStarting,
			wantReason:           "the latest version of the app is not ready yet",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clusterObjects := append(
				buildFakeDeployment(egressProxyDeploymentName, c.egressProxyPodStates),
				buildFakeDeployment(appDeploymentName, c.appPodStates)...,
			)
			// The fake client must be told the kind of each list that it returns.
			listKinds := map[schema.GroupVersionResource]string{replicaSetsResource: "ReplicaSetList", podsResource: "PodList"}
			kubernetesClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, clusterObjects...)
			// ReadAppStatus needs no resource mapper, and nil stands for none.
			deployer := &KubernetesDeployer{kubernetesClient: kubernetesClient}
			appStatus, err := deployer.ReadAppStatus(context.Background(), "hello")
			if err != nil {
				t.Fatal(err)
			}
			if wantStatus := (AppStatus{Phase: c.wantPhase, Reason: c.wantReason}); appStatus != wantStatus {
				t.Errorf("got the status %+v, want %+v", appStatus, wantStatus)
			}
		})
	}
}

// Security: checks that the reason of an app that cannot start holds neither the message
// nor the reason that Kubernetes gives. The message names the cluster's registry, and can
// hold a text that the app's image chose. A caller could otherwise read how the cluster
// is built, and put a text of its own in the console. The test fails when the reason of
// an app holds one of the two, for a reason of Kubernetes that Polder knows or not.
func TestReadAppStatusGivesNoTextOfKubernetes(t *testing.T) {
	waitingReasons := []string{"ErrImagePull", "CrashLoopBackOff", "AReasonThatPolderDoesNotKnow"}
	for _, waitingReason := range waitingReasons {
		t.Run(waitingReason, func(t *testing.T) {
			clusterObjects := append(
				buildFakeDeployment(egressProxyDeploymentName, []string{"ready"}),
				buildFakeDeployment(appDeploymentName, []string{waitingReason})...,
			)
			listKinds := map[schema.GroupVersionResource]string{
				replicaSetsResource: "ReplicaSetList",
				podsResource:        "PodList",
			}
			kubernetesClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
				runtime.NewScheme(), listKinds, clusterObjects...)
			deployer := &KubernetesDeployer{kubernetesClient: kubernetesClient}
			appStatus, err := deployer.ReadAppStatus(context.Background(), "hello")
			if err != nil {
				t.Fatal(err)
			}

			if appStatus.Phase != AppPhaseCannotStart {
				t.Fatalf("got the phase %q, want %q", appStatus.Phase, AppPhaseCannotStart)
			}
			for _, kubernetesText := range []string{fakeWaitingMessage, waitingReason} {
				if strings.Contains(appStatus.Reason, kubernetesText) {
					t.Errorf("the reason %q holds %q", appStatus.Reason, kubernetesText)
				}
			}
		})
	}
}

// Right after a change, the numbers of a Deployment still describe the version before.
// ReadAppStatus must not take them for the new version.
func TestReadAppStatusWaitsForKubernetesToCountTheNewVersion(t *testing.T) {
	clusterObjects := append(
		buildFakeDeployment(egressProxyDeploymentName, []string{"ready"}),
		buildFakeDeployment(appDeploymentName, []string{"ready"})...,
	)
	// The app's Deployment is the last object. It gets a change that Kubernetes has not
	// counted yet: its generation is 2, and its numbers are those of generation 1.
	appDeployment := clusterObjects[len(clusterObjects)-1].(*unstructured.Unstructured)
	appDeployment.SetGeneration(2)
	kubernetesClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), clusterObjects...)

	deployer := &KubernetesDeployer{kubernetesClient: kubernetesClient}
	appStatus, err := deployer.ReadAppStatus(context.Background(), "hello")
	if err != nil {
		t.Fatal(err)
	}
	wantStatus := AppStatus{Phase: AppPhaseStarting, Reason: "the latest version of the app is not ready yet"}
	if appStatus != wantStatus {
		t.Errorf("got the status %+v, want %+v", appStatus, wantStatus)
	}
}

func TestReadAppStatusReturnsAnErrorFromTheCluster(t *testing.T) {
	kubernetesClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	// The fake client calls this function in place of the cluster, for every request.
	kubernetesClient.PrependReactor("*", "*", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("the fake cluster is down")
	})

	deployer := &KubernetesDeployer{kubernetesClient: kubernetesClient}
	_, err := deployer.ReadAppStatus(context.Background(), "hello")
	wantError := `reading the status of the app "hello": reading the Deployment "app": the fake cluster is down`
	if err == nil || err.Error() != wantError {
		t.Errorf("got the error %v, want %q", err, wantError)
	}
}
