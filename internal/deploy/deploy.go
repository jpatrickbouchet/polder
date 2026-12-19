package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
)

// fieldManagerName is the name under which Kubernetes records what Polder sets.
const fieldManagerName = "polder"

// A KubernetesDeployer sends the objects of an app to one Kubernetes cluster, which runs
// the app.
type KubernetesDeployer struct {
	// kubernetesClient talks to the cluster's API.
	kubernetesClient dynamic.Interface
	// resourceMapper finds the API resource of a kind: "deployments" for "Deployment".
	resourceMapper meta.RESTMapper
	// egressProxyImageName is the name of the egress proxy's image, with its tag.
	egressProxyImageName string
	// gatewayURL is the URL at which a browser reaches the cluster's gateway.
	gatewayURL *url.URL
}

// NewKubernetesDeployer returns a KubernetesDeployer for the cluster that clusterConfig
// reaches. It sends no request to that cluster. The image called egressProxyImageName must
// already be in the cluster's node. gatewayURL is the URL at which a browser reaches the
// cluster's gateway. The host name of an app comes from it, as BuildAppURL says.
func NewKubernetesDeployer(
	clusterConfig *rest.Config,
	egressProxyImageName string,
	gatewayURL *url.URL,
) (*KubernetesDeployer, error) {
	kubernetesClient, err := dynamic.NewForConfig(clusterConfig)
	if err != nil {
		return nil, fmt.Errorf("creating the client of the cluster's API: %w", err)
	}
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(clusterConfig)
	if err != nil {
		return nil, fmt.Errorf("creating the client that lists the cluster's kinds: %w", err)
	}
	// The mapper asks the cluster for its kinds at the first deploy, and keeps the answer.
	resourceMapper := restmapper.NewDeferredDiscoveryRESTMapper(
		memory.NewMemCacheClient(discoveryClient),
	)
	return &KubernetesDeployer{
		kubernetesClient:     kubernetesClient,
		resourceMapper:       resourceMapper,
		egressProxyImageName: egressProxyImageName,
		gatewayURL:           gatewayURL,
	}, nil
}

// Deploy sends the objects of the app to Kubernetes, which then runs the app or changes
// the one that runs. The objects come from three manifests, sent in this order:
// app-namespace.yaml, app-egress-proxy.yaml and app.yaml. Deploy returns once Kubernetes
// has accepted the objects, without waiting for the pods. If one object is refused,
// Deploy stops and the objects before it stay. That is safe, because the app comes last.
// Calling Deploy again finishes the work.
func (d *KubernetesDeployer) Deploy(ctx context.Context, appSpec AppSpec) error {
	appNamespaceManifest, err := BuildAppNamespaceManifest(appSpec)
	if err != nil {
		return fmt.Errorf("writing the manifest of the app's namespace: %w", err)
	}
	if _, err := d.applyManifest(ctx, appNamespaceManifest); err != nil {
		return err
	}
	appEgressProxyManifest, err := BuildAppEgressProxyManifest(appSpec, d.egressProxyImageName)
	if err != nil {
		return fmt.Errorf("writing the manifest of the app's egress proxy: %w", err)
	}
	appliedEgressProxyObjects, err := d.applyManifest(ctx, appEgressProxyManifest)
	if err != nil {
		return err
	}
	egressProxyAddress := egressProxyServiceAddress(appliedEgressProxyObjects)
	if egressProxyAddress == "" {
		return fmt.Errorf("the cluster gave no IP address to the egress proxy's Service of the app %q",
			appSpec.Name)
	}
	appHostName := BuildAppURL(d.gatewayURL, appSpec.Name).Hostname()
	appManifest, err := BuildAppManifest(appSpec, egressProxyAddress, appHostName)
	if err != nil {
		return fmt.Errorf("writing the app's manifest: %w", err)
	}
	_, err = d.applyManifest(ctx, appManifest)
	return err
}

// BuildAppURL returns the URL at which a browser opens the app called appName. It is
// gatewayURL with the app's name and a dot before the host name. With the gateway at
// http://localhost:8901, the app "hello" is at http://hello.localhost:8901.
func BuildAppURL(gatewayURL *url.URL, appName string) *url.URL {
	appURL := *gatewayURL
	appURL.Host = appName + "." + gatewayURL.Host
	return &appURL
}

// applyManifest sends each object of manifest to the cluster, in the order of the file.
// It stops at the first error. It returns the objects as the cluster stored them.
func (d *KubernetesDeployer) applyManifest(ctx context.Context, manifest string) ([]*unstructured.Unstructured, error) {
	var appliedObjects []*unstructured.Unstructured
	decoder := yaml.NewYAMLToJSONDecoder(strings.NewReader(manifest))
	for {
		object := &unstructured.Unstructured{}
		err := decoder.Decode(object)
		if errors.Is(err, io.EOF) {
			return appliedObjects, nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading a manifest: %w", err)
		}
		appliedObject, err := d.apply(ctx, object)
		if err != nil {
			return nil, err
		}
		appliedObjects = append(appliedObjects, appliedObject)
	}
}

// apply sends one object and returns it as the cluster stored it. It uses server-side
// apply: Polder sends the fields it wants, and Kubernetes creates the object or changes
// only what differs. A field that Kubernetes set, such as a Service's address, stays.
func (d *KubernetesDeployer) apply(ctx context.Context, object *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	kind := object.GroupVersionKind()
	mapping, err := d.resourceMapper.RESTMapping(kind.GroupKind(), kind.Version)
	if err != nil {
		return nil, fmt.Errorf("finding the resource of %s: %w", describe(object), err)
	}
	// A Namespace object has an empty namespace. The client then uses a cluster-wide path.
	resource := d.kubernetesClient.Resource(mapping.Resource).Namespace(object.GetNamespace())
	// Force makes Polder the manager of a field that another client set to another
	// value. Without it, Kubernetes refuses the object with a conflict.
	options := metav1.ApplyOptions{FieldManager: fieldManagerName, Force: true}
	appliedObject, err := resource.Apply(ctx, object.GetName(), object, options)
	if err != nil {
		return nil, fmt.Errorf("applying %s: %w", describe(object), err)
	}
	return appliedObject, nil
}

// egressProxyServiceAddress returns the IP address that the cluster gave to the egress
// proxy's Service, or an empty text. appliedObjects are the egress proxy's objects, as the
// cluster stored them.
func egressProxyServiceAddress(appliedObjects []*unstructured.Unstructured) string {
	for _, object := range appliedObjects {
		// A missing field gives an empty text, and ParseIP refuses an empty text.
		egressProxyAddress, _, _ := unstructured.NestedString(object.Object, "spec", "clusterIP")
		if object.GetKind() == "Service" && net.ParseIP(egressProxyAddress) != nil {
			return egressProxyAddress
		}
	}
	return ""
}

// describe names an object in an error: Deployment "egress-proxy" in namespace "app-hello".
func describe(object *unstructured.Unstructured) string {
	if object.GetNamespace() == "" {
		return fmt.Sprintf("%s %q", object.GetKind(), object.GetName())
	}
	return fmt.Sprintf("%s %q in namespace %q", object.GetKind(), object.GetName(), object.GetNamespace())
}
