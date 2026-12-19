package deploy

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
)

// deployToFakeCluster deploys the app hello with a client that talks to no cluster, and
// returns the objects that the client sent. The fake cluster accepts every object and
// gives the address serviceAddress to a Service. It refuses an object of refusedKind.
func deployToFakeCluster(serviceAddress, refusedKind string) ([]*unstructured.Unstructured, error) {
	var sentObjects []*unstructured.Unstructured
	kubernetesClient := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	// The fake client calls this function for each object that Deploy sends.
	kubernetesClient.PrependReactor("patch", "*", func(action clienttesting.Action) (bool, runtime.Object, error) {
		patch := action.(clienttesting.PatchActionImpl)
		if patch.PatchType != types.ApplyPatchType || patch.PatchOptions.FieldManager != "polder" || !*patch.PatchOptions.Force {
			return true, nil, errors.New("the request is not a forced server-side apply by polder")
		}
		object := &unstructured.Unstructured{}
		if err := object.UnmarshalJSON(patch.Patch); err != nil {
			return true, nil, err
		}
		if object.GetKind() == refusedKind {
			return true, nil, errors.New("the fake cluster refuses this kind")
		}
		sentObjects = append(sentObjects, object)
		if object.GetKind() == "Service" {
			err := unstructured.SetNestedField(object.Object, serviceAddress, "spec", "clusterIP")
			if err != nil {
				return true, nil, err
			}
		}
		return true, object, nil
	})

	// A real cluster lists its kinds. This mapper knows the kinds of the three manifests.
	resourceMapper := meta.NewDefaultRESTMapper(nil)
	resourceMapper.Add(schema.GroupVersionKind{Version: "v1", Kind: "Namespace"}, meta.RESTScopeRoot)
	resourceMapper.Add(schema.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicy"}, meta.RESTScopeNamespace)
	resourceMapper.Add(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, meta.RESTScopeNamespace)
	resourceMapper.Add(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, meta.RESTScopeNamespace)
	resourceMapper.Add(schema.GroupVersionKind{Version: "v1", Kind: "Service"}, meta.RESTScopeNamespace)
	resourceMapper.Add(
		schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"},
		meta.RESTScopeNamespace,
	)

	deployer := &KubernetesDeployer{
		kubernetesClient:     kubernetesClient,
		resourceMapper:       resourceMapper,
		egressProxyImageName: "polder-egress-proxy:1",
		gatewayURL:           &url.URL{Scheme: "http", Host: "localhost:8901"},
	}
	err := deployer.Deploy(context.Background(), hello)
	return sentObjects, err
}

func TestDeploy(t *testing.T) {
	sentObjects, err := deployToFakeCluster("10.96.7.7", "")
	if err != nil {
		t.Fatal(err)
	}

	// The namespace comes first. The four network rules come before the egress proxy and the app.
	want := []string{
		`Namespace "app-hello"`,
		`NetworkPolicy "app-reaches-only-its-egress-proxy" in namespace "app-hello"`,
		`NetworkPolicy "app-is-reached-only-by-the-gateway" in namespace "app-hello"`,
		`NetworkPolicy "egress-proxy-reaches-only-public-addresses" in namespace "app-hello"`,
		`NetworkPolicy "egress-proxy-is-reached-only-by-the-app" in namespace "app-hello"`,
		`ConfigMap "contract" in namespace "app-hello"`,
		`Deployment "egress-proxy" in namespace "app-hello"`,
		`Service "egress-proxy" in namespace "app-hello"`,
		`Deployment "app" in namespace "app-hello"`,
		`Service "app" in namespace "app-hello"`,
		`HTTPRoute "app" in namespace "app-hello"`,
	}
	var got []string
	for _, object := range sentObjects {
		got = append(got, describe(object))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got the objects %q, want %q", got, want)
	}
	// Check that the app's HTTPS_PROXY is set to the egress proxy's address.
	wantProxy := "[name:HTTPS_PROXY value:http://10.96.7.7:3128]"
	if appText := fmt.Sprint(sentObjects[8].Object); !strings.Contains(appText, wantProxy) {
		t.Errorf("the app's object has no %s: %s", wantProxy, appText)
	}
}

func TestBuildAppURL(t *testing.T) {
	cases := []struct {
		name       string
		gatewayURL string
		wantAppURL string
	}{
		{
			name:       "a gateway with a port",
			gatewayURL: "http://localhost:8901",
			wantAppURL: "http://hello.localhost:8901",
		},
		{
			name:       "a gateway without a port",
			gatewayURL: "https://apps.example.com",
			wantAppURL: "https://hello.apps.example.com",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gatewayURL, err := url.Parse(c.gatewayURL)
			if err != nil {
				t.Fatal(err)
			}
			if got := BuildAppURL(gatewayURL, "hello").String(); got != c.wantAppURL {
				t.Errorf("got the URL %q, want %q", got, c.wantAppURL)
			}
			if got := gatewayURL.String(); got != c.gatewayURL {
				t.Errorf("BuildAppURL changed the gateway's URL to %q", got)
			}
		})
	}
}

func TestDeployStopsAtAnError(t *testing.T) {
	cases := []struct {
		name           string
		serviceAddress string
		refusedKind    string
		wantError      string
		wantSent       int
	}{
		{
			name: "the cluster refuses the network rule", serviceAddress: "10.96.7.7", refusedKind: "NetworkPolicy", wantSent: 1,
			wantError: `applying NetworkPolicy "app-reaches-only-its-egress-proxy" ` +
				`in namespace "app-hello": the fake cluster refuses this kind`,
		},
		{
			name: "the egress proxy's Service has no IP address", serviceAddress: "None", wantSent: 8,
			wantError: `the cluster gave no IP address to the egress proxy's Service of the app "hello"`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sentObjects, err := deployToFakeCluster(c.serviceAddress, c.refusedKind)
			if err == nil || err.Error() != c.wantError {
				t.Errorf("got the error %v, want %q", err, c.wantError)
			}
			if len(sentObjects) != c.wantSent {
				t.Errorf("the cluster accepted %d objects, want %d", len(sentObjects), c.wantSent)
			}
		})
	}
}
