package deploy

import (
	"context"
	"fmt"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// The kinds of object that ListAppNames and ReadAppSpec ask Kubernetes for, beside the
// Deployments.
var (
	namespacesResource = schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}
	configMapsResource = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
)

// ListAppNames returns the names of the apps that the cluster holds, sorted. It finds them
// by their namespaces. It changes nothing in the cluster. An app whose publish stopped
// halfway is in the list, though it has no Deployment.
func (d *KubernetesDeployer) ListAppNames(ctx context.Context) ([]string, error) {
	listOptions := metav1.ListOptions{
		LabelSelector: managedByLabelName + "=" + namespaceManagerName,
	}
	namespaces, err := d.kubernetesClient.Resource(namespacesResource).List(ctx, listOptions)
	if err != nil {
		return nil, fmt.Errorf("listing the namespaces of apps: %w", err)
	}
	var appNames []string
	for _, namespace := range namespaces.Items {
		// A person with rights on the cluster can put the label on any namespace. A
		// namespace whose name does not start with the prefix is not an app's.
		appName, isAppNamespace := strings.CutPrefix(namespace.GetName(), appNamespaceNamePrefix)
		if isAppNamespace {
			appNames = append(appNames, appName)
		}
	}
	slices.Sort(appNames)
	return appNames, nil
}

// ReadAppSpec returns what was published for the app called appName: the image digest,
// read from the app's Deployment, and the contract, read from its ConfigMap. It changes
// nothing in the cluster. A Deployment or a ConfigMap that is missing is an error.
func (d *KubernetesDeployer) ReadAppSpec(ctx context.Context, appName string) (AppSpec, error) {
	appNamespaceName := appNamespaceNamePrefix + appName
	imageDigest, err := d.readImageDigest(ctx, appNamespaceName)
	if err != nil {
		return AppSpec{}, fmt.Errorf("reading what was published for the app %q: %w", appName, err)
	}
	contractJSON, err := d.readContractJSON(ctx, appNamespaceName)
	if err != nil {
		return AppSpec{}, fmt.Errorf("reading what was published for the app %q: %w", appName, err)
	}
	return AppSpec{Name: appName, ImageDigest: imageDigest, ContractJSON: contractJSON}, nil
}

// readImageDigest returns the digest of the image that the app's Deployment names, in the
// namespace called appNamespaceName. The digest follows the "@" of the image's name.
func (d *KubernetesDeployer) readImageDigest(
	ctx context.Context,
	appNamespaceName string,
) (string, error) {
	deployment, err := d.kubernetesClient.Resource(deploymentsResource).
		Namespace(appNamespaceName).Get(ctx, appDeploymentName, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("reading the Deployment %q: %w", appDeploymentName, err)
	}
	// The app's pod has one container, the app's.
	containers, _, _ := unstructured.NestedSlice(
		deployment.Object, "spec", "template", "spec", "containers")
	var appImageName string
	if len(containers) > 0 {
		appImageName, _, _ = unstructured.NestedString(
			containers[0].(map[string]any), "image")
	}
	_, imageDigest, found := strings.Cut(appImageName, "@")
	if !found {
		return "", fmt.Errorf("the Deployment %q names no image digest: %q",
			appDeploymentName, appImageName)
	}
	return imageDigest, nil
}

// readContractJSON returns the text of the app's contract, from the ConfigMap in the
// namespace called appNamespaceName.
func (d *KubernetesDeployer) readContractJSON(
	ctx context.Context,
	appNamespaceName string,
) (string, error) {
	contractConfigMap, err := d.kubernetesClient.Resource(configMapsResource).
		Namespace(appNamespaceName).Get(ctx, contractConfigMapName, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("reading the ConfigMap %q: %w", contractConfigMapName, err)
	}
	contractJSON, found, _ := unstructured.NestedString(
		contractConfigMap.Object, "data", contractFilename)
	if !found {
		return "", fmt.Errorf("the ConfigMap %q holds no key %q",
			contractConfigMapName, contractFilename)
	}
	return contractJSON, nil
}
