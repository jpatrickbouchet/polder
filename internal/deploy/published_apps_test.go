package deploy

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
)

// buildFakeNamespace builds a namespace of a fake cluster. With managed set, it carries the
// label that Polder puts on the namespace of an app.
func buildFakeNamespace(namespaceName string, managed bool) *unstructured.Unstructured {
	namespace := &unstructured.Unstructured{}
	namespace.SetAPIVersion("v1")
	namespace.SetKind("Namespace")
	namespace.SetName(namespaceName)
	if managed {
		namespace.SetLabels(map[string]string{managedByLabelName: namespaceManagerName})
	}
	return namespace
}

// newFakeNamespacesClient returns a client of a fake cluster that holds clusterObjects, and
// that can list namespaces.
func newFakeNamespacesClient(clusterObjects ...runtime.Object) *dynamicfake.FakeDynamicClient {
	// The fake client must be told the kind of each list that it returns.
	listKinds := map[schema.GroupVersionResource]string{namespacesResource: "NamespaceList"}
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(), listKinds, clusterObjects...)
}

// ListAppNames must return the apps sorted by name. It must leave out a namespace without
// Polder's label, and a namespace whose name does not start with "app-" although it has
// the label. Otherwise a namespace that is not an app's would be taken for an app.
func TestListAppNames(t *testing.T) {
	kubernetesClient := newFakeNamespacesClient(
		buildFakeNamespace("app-zeta", true),
		buildFakeNamespace("app-alpha", true),
		buildFakeNamespace("app-not-managed", false),
		buildFakeNamespace("kube-system", true),
	)

	deployer := &KubernetesDeployer{kubernetesClient: kubernetesClient}
	appNames, err := deployer.ListAppNames(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantAppNames := []string{"alpha", "zeta"}
	if !slices.Equal(appNames, wantAppNames) {
		t.Errorf("got the app names %q, want %q", appNames, wantAppNames)
	}
}

func TestListAppNamesReturnsAnErrorFromTheCluster(t *testing.T) {
	kubernetesClient := newFakeNamespacesClient()
	// The fake client calls this function in place of the cluster, for every request.
	kubernetesClient.PrependReactor("*", "*",
		func(clienttesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("the fake cluster is down")
		})

	deployer := &KubernetesDeployer{kubernetesClient: kubernetesClient}
	_, err := deployer.ListAppNames(context.Background())
	wantError := "listing the namespaces of apps: the fake cluster is down"
	if err == nil || err.Error() != wantError {
		t.Errorf("got the error %v, want %q", err, wantError)
	}
}

// buildPublishedHello returns two of the objects that Deploy sends for the app hello, as
// the manifests describe them: the app's Deployment and the ConfigMap of its contract.
func buildPublishedHello(t *testing.T) (*unstructured.Unstructured, *unstructured.Unstructured) {
	t.Helper()
	appEgressProxyManifest, err := BuildAppEgressProxyManifest(hello, "polder-egress-proxy:1")
	if err != nil {
		t.Fatal(err)
	}
	appManifest, err := BuildAppManifest(hello, "10.96.7.7", "hello.localhost")
	if err != nil {
		t.Fatal(err)
	}
	var appDeployment, contractConfigMap *unstructured.Unstructured
	for _, manifest := range []string{appEgressProxyManifest, appManifest} {
		decoder := yaml.NewYAMLToJSONDecoder(strings.NewReader(manifest))
		for {
			object := &unstructured.Unstructured{}
			err := decoder.Decode(object)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			switch describe(object) {
			case `Deployment "app" in namespace "app-hello"`:
				appDeployment = object
			case `ConfigMap "contract" in namespace "app-hello"`:
				contractConfigMap = object
			}
		}
	}
	return appDeployment, contractConfigMap
}

// ReadAppSpec must give back what Deploy sent: the image digest and the contract, with
// its quotes and line breaks.
func TestReadAppSpec(t *testing.T) {
	appDeployment, contractConfigMap := buildPublishedHello(t)
	kubernetesClient := dynamicfake.NewSimpleDynamicClient(
		runtime.NewScheme(), appDeployment, contractConfigMap)

	deployer := &KubernetesDeployer{kubernetesClient: kubernetesClient}
	appSpec, err := deployer.ReadAppSpec(context.Background(), "hello")
	if err != nil {
		t.Fatal(err)
	}
	if appSpec != hello {
		t.Errorf("got the AppSpec %+v, want %+v", appSpec, hello)
	}
}

// ReadAppSpec must return an error when the app's Deployment or the ConfigMap of its
// contract is missing, or holds no digest or no contract. Otherwise a caller would show an
// empty image digest or an empty contract for the app.
func TestReadAppSpecReturnsAnError(t *testing.T) {
	appDeployment, contractConfigMap := buildPublishedHello(t)
	// A Deployment that names the app's image by a tag, and not by a digest.
	taggedAppDeployment := appDeployment.DeepCopy()
	containersPath := []string{"spec", "template", "spec", "containers"}
	containers, _, _ := unstructured.NestedSlice(taggedAppDeployment.Object, containersPath...)
	containers[0].(map[string]any)["image"] = "registry.polder-system.svc:5000/apps/hello:1"
	err := unstructured.SetNestedSlice(taggedAppDeployment.Object, containers, containersPath...)
	if err != nil {
		t.Fatal(err)
	}
	// A ConfigMap without its data.
	emptyContractConfigMap := contractConfigMap.DeepCopy()
	unstructured.RemoveNestedField(emptyContractConfigMap.Object, "data")

	cases := []struct {
		name           string
		clusterObjects []runtime.Object
		wantError      string
	}{
		{
			name:           "no Deployment",
			clusterObjects: []runtime.Object{contractConfigMap},
			wantError: `reading what was published for the app "hello": ` +
				`reading the Deployment "app": deployments.apps "app" not found`,
		},
		{
			name:           "an image named by a tag",
			clusterObjects: []runtime.Object{taggedAppDeployment, contractConfigMap},
			wantError: `reading what was published for the app "hello": ` +
				`the Deployment "app" names no image digest: ` +
				`"registry.polder-system.svc:5000/apps/hello:1"`,
		},
		{
			name:           "no ConfigMap",
			clusterObjects: []runtime.Object{appDeployment},
			wantError: `reading what was published for the app "hello": ` +
				`reading the ConfigMap "contract": configmaps "contract" not found`,
		},
		{
			name:           "a ConfigMap without the contract",
			clusterObjects: []runtime.Object{appDeployment, emptyContractConfigMap},
			wantError: `reading what was published for the app "hello": ` +
				`the ConfigMap "contract" holds no key "contract.json"`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kubernetesClient := dynamicfake.NewSimpleDynamicClient(
				runtime.NewScheme(), c.clusterObjects...)

			deployer := &KubernetesDeployer{kubernetesClient: kubernetesClient}
			_, err := deployer.ReadAppSpec(context.Background(), "hello")
			if err == nil || err.Error() != c.wantError {
				t.Errorf("got the error %v, want %q", err, c.wantError)
			}
		})
	}
}
