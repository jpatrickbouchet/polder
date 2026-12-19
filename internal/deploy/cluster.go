package deploy

import (
	"errors"
	"fmt"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// clusterRequestTimeout is the longest time that one request to a cluster's API may take.
const clusterRequestTimeout = 10 * time.Second

// unlimitedRequestsPerSecond is the number of requests per second that turns off the
// limit that the Kubernetes client puts on its own requests.
const unlimitedRequestsPerSecond = -1

// LoadKubeconfigContext reads the kubeconfig and returns how to reach the cluster of the
// context called contextName. It finds the kubeconfig as kubectl does: the files that
// the variable KUBECONFIG lists, or else the file .kube/config of the home directory.
//
// It returns an error if contextName is empty. The kubeconfig's current context is
// never used, so that Polder only changes a cluster that was named.
func LoadKubeconfigContext(contextName string) (*rest.Config, error) {
	if contextName == "" {
		return nil, errors.New("the name of a kubeconfig context is required")
	}
	kubeconfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{CurrentContext: contextName},
	)
	rawKubeconfig, err := kubeconfig.RawConfig()
	if err != nil {
		return nil, fmt.Errorf("reading the kubeconfig: %w", err)
	}
	if _, found := rawKubeconfig.Contexts[contextName]; !found {
		return nil, fmt.Errorf("the kubeconfig has no context %q", contextName)
	}
	clusterConfig, err := kubeconfig.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("reading the context %q of the kubeconfig: %w", contextName, err)
	}
	setRequestLimits(clusterConfig)
	return clusterConfig, nil
}

// LoadInClusterConfig returns how to reach the cluster that the program runs in. It
// reads what Kubernetes gives to a pod: the address of the cluster's API, and the token
// and the certificate of the pod's service account.
//
// It returns an error if the program does not run in a pod.
func LoadInClusterConfig() (*rest.Config, error) {
	clusterConfig, err := rest.InClusterConfig()
	if errors.Is(err, rest.ErrNotInCluster) {
		return nil, errors.New("the program does not run in a pod")
	}
	if err != nil {
		return nil, fmt.Errorf("reading the service account of the pod: %w", err)
	}
	setRequestLimits(clusterConfig)
	return clusterConfig, nil
}

// setRequestLimits sets the longest time of one request, and turns off the limit that the
// Kubernetes client puts on its own requests.
func setRequestLimits(clusterConfig *rest.Config) {
	clusterConfig.Timeout = clusterRequestTimeout
	// The client sends each request at once. With its default limit of 5 requests per
	// second, a page of the console that reads several apps takes seconds, and a publish
	// waits behind it. The cluster's API limits the requests of each caller itself, with
	// API Priority and Fairness.
	clusterConfig.QPS = unlimitedRequestsPerSecond
}
