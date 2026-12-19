package deploy

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// The names that kind-cluster/custom-resource-definitions.yaml gives to the kind
// PublishRequest, and to the three fields under the "spec" of a PublishRequest object.
const (
	publishRequestKind                  = "PublishRequest"
	publishRequestAppNameFieldName      = "appName"
	publishRequestImageDigestFieldName  = "imageDigest"
	publishRequestContractJSONFieldName = "contractJSON"
)

// publishRequestsResource is the API resource of the kind PublishRequest, with the group
// and the version that kind-cluster/custom-resource-definitions.yaml gives to it.
var publishRequestsResource = schema.GroupVersionResource{
	Group:    "polder.jpbouchet.com",
	Version:  "v1alpha1",
	Resource: "publishrequests",
}

// publishRequestIDPattern matches a valid ID of a PublishRequest: at most 63 lower-case
// letters, digits and hyphens, with a letter or a digit at each end. An ID is a name that
// Kubernetes built from an app's name, and Kubernetes builds no name of more than 63
// characters.
var publishRequestIDPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// IsValidPublishRequestID reports whether publishRequestID is a valid ID of a
// PublishRequest.
func IsValidPublishRequestID(publishRequestID string) bool {
	return publishRequestIDPattern.MatchString(publishRequestID)
}

// A PublishRequest holds a publish that waits for a person's approval. Nothing of that
// publish is deployed. The cluster stores it as an object of the kind PublishRequest.
type PublishRequest struct {
	// ID identifies the request. It is the name that Kubernetes gave to the object: the
	// app's name and a hyphen, cut after 58 characters, then five characters that
	// Kubernetes chooses.
	ID string
	// AppSpec is what the publish asks for.
	AppSpec AppSpec
}

// CreatePublishRequest stores appSpec in the cluster as a new PublishRequest object, and
// returns the request's ID. It deploys nothing. Each call creates a request with a new ID,
// also for an app that already has one.
func (d *KubernetesDeployer) CreatePublishRequest(
	ctx context.Context,
	appSpec AppSpec,
) (string, error) {
	publishRequestObject := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": publishRequestsResource.GroupVersion().String(),
		"kind":       publishRequestKind,
		"metadata":   map[string]any{"generateName": appSpec.Name + "-"},
		"spec": map[string]any{
			publishRequestAppNameFieldName:      appSpec.Name,
			publishRequestImageDigestFieldName:  appSpec.ImageDigest,
			publishRequestContractJSONFieldName: appSpec.ContractJSON,
		},
	}}
	createOptions := metav1.CreateOptions{FieldManager: fieldManagerName}
	storedPublishRequestObject, err := d.kubernetesClient.Resource(publishRequestsResource).
		Create(ctx, publishRequestObject, createOptions)
	if err != nil {
		return "", fmt.Errorf("creating a PublishRequest for the app %q: %w", appSpec.Name, err)
	}
	return storedPublishRequestObject.GetName(), nil
}

// ReadPublishRequest returns the request whose ID is publishRequestID. The found result
// reports whether the cluster holds that request. It changes nothing in the cluster.
func (d *KubernetesDeployer) ReadPublishRequest(
	ctx context.Context,
	publishRequestID string,
) (publishRequest PublishRequest, found bool, err error) {
	publishRequestObject, err := d.kubernetesClient.Resource(publishRequestsResource).
		Get(ctx, publishRequestID, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return PublishRequest{}, false, nil
	}
	if err != nil {
		return PublishRequest{}, false,
			fmt.Errorf("reading the PublishRequest %q: %w", publishRequestID, err)
	}
	return convertToPublishRequest(publishRequestObject), true, nil
}

// ListPublishRequests returns the requests that the cluster holds, sorted by ID. It
// changes nothing in the cluster.
func (d *KubernetesDeployer) ListPublishRequests(ctx context.Context) ([]PublishRequest, error) {
	publishRequestObjects, err := d.kubernetesClient.Resource(publishRequestsResource).
		List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing the PublishRequests: %w", err)
	}
	var publishRequests []PublishRequest
	for _, publishRequestObject := range publishRequestObjects.Items {
		publishRequests = append(publishRequests, convertToPublishRequest(&publishRequestObject))
	}
	slices.SortFunc(publishRequests,
		func(firstPublishRequest, secondPublishRequest PublishRequest) int {
			return strings.Compare(firstPublishRequest.ID, secondPublishRequest.ID)
		})
	return publishRequests, nil
}

// DeletePublishRequest deletes the request whose ID is publishRequestID. It changes no app.
// A request that the cluster does not hold is not an error, so that a second delete of
// the same request succeeds.
func (d *KubernetesDeployer) DeletePublishRequest(
	ctx context.Context,
	publishRequestID string,
) error {
	err := d.kubernetesClient.Resource(publishRequestsResource).
		Delete(ctx, publishRequestID, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("deleting the PublishRequest %q: %w", publishRequestID, err)
	}
	return nil
}

// convertToPublishRequest returns the request that publishRequestObject holds, as the
// cluster stored it.
func convertToPublishRequest(publishRequestObject *unstructured.Unstructured) PublishRequest {
	// Reads the three fields with no check that each one is there. The cluster's API
	// stores a PublishRequest object only when its "spec" holds the three fields, as texts.
	spec, _, _ := unstructured.NestedStringMap(publishRequestObject.Object, "spec")
	return PublishRequest{
		ID: publishRequestObject.GetName(),
		AppSpec: AppSpec{
			Name:         spec[publishRequestAppNameFieldName],
			ImageDigest:  spec[publishRequestImageDigestFieldName],
			ContractJSON: spec[publishRequestContractJSONFieldName],
		},
	}
}
