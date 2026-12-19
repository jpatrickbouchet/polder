package deploy

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
)

// newFakePublishRequestsClient returns a client of a fake cluster that holds no object,
// and that can list PublishRequest objects. The fake cluster names a new object as
// Kubernetes does, with a fixed end: the start that the object asks for, then "x7k2p".
func newFakePublishRequestsClient() *dynamicfake.FakeDynamicClient {
	// The fake client must be told the kind of each list that it returns.
	listKinds := map[schema.GroupVersionResource]string{
		publishRequestsResource: "PublishRequestList",
	}
	kubernetesClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(), listKinds)
	// The fake client calls this function before it stores a new object.
	kubernetesClient.PrependReactor("create", "*",
		func(action clienttesting.Action) (bool, runtime.Object, error) {
			newObject := action.(clienttesting.CreateAction).GetObject().(*unstructured.Unstructured)
			newObject.SetName(newObject.GetGenerateName() + "x7k2p")
			return false, nil, nil
		})
	return kubernetesClient
}

// CreatePublishRequest must return the name that the cluster gave to the object, and
// ReadPublishRequest must give back what was stored: the app's name, the image digest and
// the contract, with its quotes and line breaks. Otherwise a request would hold another
// publish than the one that was asked for.
func TestCreatePublishRequestThenReadIt(t *testing.T) {
	deployer := &KubernetesDeployer{kubernetesClient: newFakePublishRequestsClient()}

	publishRequestID, err := deployer.CreatePublishRequest(context.Background(), hello)
	if err != nil {
		t.Fatal(err)
	}
	if publishRequestID != "hello-x7k2p" {
		t.Errorf("got the ID %q, want %q", publishRequestID, "hello-x7k2p")
	}
	publishRequest, found, err := deployer.ReadPublishRequest(context.Background(), publishRequestID)
	if err != nil {
		t.Fatal(err)
	}
	wantPublishRequest := PublishRequest{ID: "hello-x7k2p", AppSpec: hello}
	if !found || publishRequest != wantPublishRequest {
		t.Errorf("got the request %+v and found %t, want %+v", publishRequest, found, wantPublishRequest)
	}
}

// ListPublishRequests must return every request, sorted by ID. Otherwise a request that
// waits would be missing from the list, or two calls would give two orders.
func TestListPublishRequests(t *testing.T) {
	deployer := &KubernetesDeployer{kubernetesClient: newFakePublishRequestsClient()}
	zeta := AppSpec{Name: "zeta", ImageDigest: hello.ImageDigest, ContractJSON: `{"hosts":[]}`}
	for _, appSpec := range []AppSpec{zeta, hello} {
		if _, err := deployer.CreatePublishRequest(context.Background(), appSpec); err != nil {
			t.Fatal(err)
		}
	}

	publishRequests, err := deployer.ListPublishRequests(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantPublishRequests := []PublishRequest{
		{ID: "hello-x7k2p", AppSpec: hello},
		{ID: "zeta-x7k2p", AppSpec: zeta},
	}
	if !slices.Equal(publishRequests, wantPublishRequests) {
		t.Errorf("got the requests %+v, want %+v", publishRequests, wantPublishRequests)
	}
}

// DeletePublishRequest must delete the request, and must succeed a second time. Otherwise
// one of two callers that delete the same request would get an error for a request that
// is deleted. ReadPublishRequest must then report the request as not found, with no
// error. Otherwise a caller could not tell a request that is gone from a failure of the
// cluster.
func TestDeletePublishRequest(t *testing.T) {
	deployer := &KubernetesDeployer{kubernetesClient: newFakePublishRequestsClient()}
	publishRequestID, err := deployer.CreatePublishRequest(context.Background(), hello)
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := deployer.DeletePublishRequest(context.Background(), publishRequestID); err != nil {
			t.Fatal(err)
		}
	}
	publishRequest, found, err := deployer.ReadPublishRequest(context.Background(), publishRequestID)
	if err != nil {
		t.Fatal(err)
	}
	if found || publishRequest != (PublishRequest{}) {
		t.Errorf("got the request %+v and found %t, want no request", publishRequest, found)
	}
}

// Each of the four methods must return the error of the cluster, with the words that say
// what failed. Otherwise a failure of the cluster would look like a request that does not
// exist, or like a delete that succeeded.
func TestPublishRequestMethodsReturnAnErrorFromTheCluster(t *testing.T) {
	kubernetesClient := newFakePublishRequestsClient()
	// The fake client calls this function in place of the cluster, for every request.
	kubernetesClient.PrependReactor("*", "*",
		func(clienttesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("the fake cluster is down")
		})
	deployer := &KubernetesDeployer{kubernetesClient: kubernetesClient}

	_, createError := deployer.CreatePublishRequest(context.Background(), hello)
	_, _, readError := deployer.ReadPublishRequest(context.Background(), "hello-x7k2p")
	_, listError := deployer.ListPublishRequests(context.Background())
	deleteError := deployer.DeletePublishRequest(context.Background(), "hello-x7k2p")

	cases := []struct {
		err       error
		wantError string
	}{
		{
			err:       createError,
			wantError: `creating a PublishRequest for the app "hello": the fake cluster is down`,
		},
		{
			err:       readError,
			wantError: `reading the PublishRequest "hello-x7k2p": the fake cluster is down`,
		},
		{
			err:       listError,
			wantError: "listing the PublishRequests: the fake cluster is down",
		},
		{
			err:       deleteError,
			wantError: `deleting the PublishRequest "hello-x7k2p": the fake cluster is down`,
		},
	}
	for _, c := range cases {
		if c.err == nil || c.err.Error() != c.wantError {
			t.Errorf("got the error %v, want %q", c.err, c.wantError)
		}
	}
}

// IsValidPublishRequestID must accept the longest ID that CreatePublishRequest returns, at
// 63 characters, and refuse an ID that is one character longer. The test fails when the
// pattern accepts a longer ID, or refuses an ID of that length.
func TestIsValidPublishRequestID(t *testing.T) {
	longestID := strings.Repeat("a", 63)
	cases := []struct {
		name             string
		publishRequestID string
		wantValid        bool
	}{
		{name: "an ID that Kubernetes gave", publishRequestID: "hello-x7k2p", wantValid: true},
		{name: "one character", publishRequestID: "a", wantValid: true},
		{name: "the longest ID", publishRequestID: longestID, wantValid: true},
		{name: "one character more than the longest ID", publishRequestID: longestID + "a"},
		{name: "no character", publishRequestID: ""},
		{name: "a capital letter", publishRequestID: "Hello-x7k2p"},
		{name: "a dot", publishRequestID: "hello.x7k2p"},
		{name: "a slash", publishRequestID: "hello/x7k2p"},
		{name: "a hyphen first", publishRequestID: "-hello-x7k2p"},
		{name: "a hyphen last", publishRequestID: "hello-"},
		{name: "a line break at the end", publishRequestID: "hello-x7k2p\n"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsValidPublishRequestID(c.publishRequestID); got != c.wantValid {
				t.Errorf("IsValidPublishRequestID(%q) is %t, want %t",
					c.publishRequestID, got, c.wantValid)
			}
		})
	}
}
