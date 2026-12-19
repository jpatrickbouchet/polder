// Package deploy is the part of Polder's backend that asks Kubernetes to run an app.
//
// It writes the three manifests of an app, sends them to Kubernetes and reads the app's
// status.
package deploy

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"text/template"
)

// What Polder expects from the egress proxy's image:
//
//   - The egress proxy reads its contract from the file /etc/polder/contract.json.
//   - The egress proxy listens on TCP port 3128.
//   - The image names a user that is not root, by number.
const (
	contractDirectory = "/etc/polder"
	contractFilename  = "contract.json"
	egressProxyPort   = 3128
)

// contractConfigMapName is the name of the ConfigMap that holds the app's contract, in the
// namespace of the app. The key contractFilename holds the contract.
const contractConfigMapName = "contract"

// appPort is the port an app listens on.
const appPort = 8080

// What Polder expects from the cluster's gateway, which kind-cluster/gateway.yaml installs:
//
//   - The Gateway object is called "apps", in the namespace "polder-gateway".
//   - The gateway's pod is in that namespace, with the label "role: gateway".
//   - The Gateway takes an HTTPRoute only from a namespace that has the label
//     "app.kubernetes.io/managed-by: polder".
const (
	gatewayName          = "apps"
	gatewayNamespaceName = "polder-gateway"
	gatewayRoleName      = "gateway"
	// namespaceManagerName is the name of the tool that manages the namespace of an
	// app, which is Polder. It is the value of the label managedByLabelName.
	namespaceManagerName = fieldManagerName
	// managedByLabelName is the name of the label that names the tool that manages an
	// object.
	managedByLabelName = "app.kubernetes.io/managed-by"
)

// What Polder expects from the cluster's DNS:
//
//   - Its pods are in the namespace "kube-system", with the label "k8s-app: kube-dns".
const (
	clusterDNSNamespaceName = "kube-system"
	clusterDNSName          = "kube-dns"
)

// What Polder expects from the cluster's registry, which kind-cluster/registry.yaml
// installs:
//
//   - The node pulls an image from the registry under the name
//     registry.polder-system.svc:5000.
//   - The images of an app are in the repository "apps/" followed by the app's name.
const registryName = "registry.polder-system.svc:5000"

// appNamespaceNamePrefix starts the name of the namespace of each app. The app's name
// follows it.
const appNamespaceNamePrefix = "app-"

// appNamePattern matches a valid app name: at most 59 lower-case letters, digits and
// hyphens, with a letter or a digit at each end. An app runs in the namespace "app-"
// followed by its name. Kubernetes allows 63 characters for a namespace name, so 59 are
// left.
var appNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,57}[a-z0-9])?$`)

// IsValidAppName reports whether appName is a valid app name.
func IsValidAppName(appName string) bool {
	return appNamePattern.MatchString(appName)
}

// An AppSpec is what Polder needs to know to run one app.
type AppSpec struct {
	// Name is the app's name. The app runs in the namespace "app-" followed by Name.
	Name string
	// ImageDigest is the digest of the app's image: "sha256:" followed by 64 characters.
	// The image must already be in the registry, in the app's image repository.
	ImageDigest string
	// ContractJSON is the text of the app's contract file, which is JSON.
	ContractJSON string
}

// manifestFiles holds the manifest files, embedded in the program.
//
//go:embed manifests/*.yaml
var manifestFiles embed.FS

// manifestTemplates holds one parsed template per manifest file, found by the file's
// name. A manifest file marks each value to fill in, such as {{.Namespace}}.
var manifestTemplates = template.Must(
	template.New("manifests").
		Funcs(template.FuncMap{"quote": quote}).
		ParseFS(manifestFiles, "manifests/*.yaml"),
)

// BuildAppNamespaceManifest builds one manifest, in YAML, that describes five objects:
// the app's namespace, the two network rules of the app's pod and the two network rules
// of its egress proxy's pod.
func BuildAppNamespaceManifest(appSpec AppSpec) (string, error) {
	return fill("app-namespace.yaml", map[string]any{
		"Namespace":            appNamespaceNamePrefix + appSpec.Name,
		"EgressProxyPort":      egressProxyPort,
		"AppPort":              appPort,
		"ManagedByLabelName":   managedByLabelName,
		"NamespaceManagerName": namespaceManagerName,
		"GatewayNamespace":     gatewayNamespaceName,
		"GatewayRoleName":      gatewayRoleName,
		"ClusterDNSNamespace":  clusterDNSNamespaceName,
		"ClusterDNSName":       clusterDNSName,
	})
}

// BuildAppEgressProxyManifest builds one manifest, in YAML, that describes three objects:
// the ConfigMap that holds the app's contract, the egress proxy's Deployment and the
// egress proxy's Service. egressProxyImageName is the name of the egress proxy's image,
// with its tag. The image must already be in the cluster's node.
func BuildAppEgressProxyManifest(appSpec AppSpec, egressProxyImageName string) (string, error) {
	return fill("app-egress-proxy.yaml", map[string]any{
		"Namespace":             appNamespaceNamePrefix + appSpec.Name,
		"ContractConfigMapName": contractConfigMapName,
		"ContractFilename":      contractFilename,
		"Contract":              appSpec.ContractJSON,
		"ContractHash":          fmt.Sprintf("%x", sha256.Sum256([]byte(appSpec.ContractJSON))),
		"EgressProxyImage":      egressProxyImageName,
		"EgressProxyPort":       egressProxyPort,
		"ContractDirectory":     contractDirectory,
	})
}

// BuildAppManifest builds one manifest, in YAML, that describes three objects: the app's
// Deployment, its Service and its HTTPRoute. egressProxyAddress is the IP address of the
// egress proxy's Service. Kubernetes chooses it when the Service is created, so
// app-egress-proxy.yaml must be applied first. appHostName is the host name that the
// HTTPRoute gives to the gateway. The Deployment names the app's image by the registry's
// name, the app's image repository and the image digest.
func BuildAppManifest(appSpec AppSpec, egressProxyAddress, appHostName string) (string, error) {
	// Security: the image is named by its digest, and not by a tag. A later push to the
	// registry cannot change the image that the app runs.
	appImageName := registryName + "/apps/" + appSpec.Name + "@" + appSpec.ImageDigest
	egressProxyHostAndPort := net.JoinHostPort(egressProxyAddress, strconv.Itoa(egressProxyPort))
	return fill("app.yaml", map[string]any{
		"Namespace":        appNamespaceNamePrefix + appSpec.Name,
		"AppImage":         appImageName,
		"AppPort":          appPort,
		"AppHostName":      appHostName,
		"GatewayName":      gatewayName,
		"GatewayNamespace": gatewayNamespaceName,
		"Proxy":            "http://" + egressProxyHostAndPort,
	})
}

// fill replaces the marks of the manifest file called manifestFilename by values.
func fill(manifestFilename string, values map[string]any) (string, error) {
	var manifest bytes.Buffer
	// A mark with no value is an error, and not an empty text in the manifest.
	filler := manifestTemplates.Lookup(manifestFilename).Option("missingkey=error")
	if err := filler.Execute(&manifest, values); err != nil {
		return "", err
	}
	return manifest.String(), nil
}

// quote writes text as a JSON string, which is also a YAML string.
func quote(text string) (string, error) {
	// Security: a text that a caller chose, such as a contract, stays one value of the
	// manifest. Without the quotes, a text that holds a line break could add an object of
	// its own to the manifest, such as a pod with other settings.
	quoted, err := json.Marshal(text)
	return string(quoted), err
}
