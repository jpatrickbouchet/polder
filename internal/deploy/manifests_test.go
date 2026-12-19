package deploy

import (
	"net/netip"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/yaml"
)

// hello is an app with a contract as a person writes one: with quotes and line breaks.
var hello = AppSpec{
	Name:         "hello",
	ImageDigest:  "sha256:2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae",
	ContractJSON: "{\n  \"schema_version\": 1,\n  \"egress\": [{ \"destination\": \"api.github.com\" }]\n}\n",
}

func TestBuildAppNamespaceManifest(t *testing.T) {
	manifest, err := BuildAppNamespaceManifest(hello)
	if err != nil {
		t.Fatal(err)
	}

	wantLines := []string{
		`  name: "app-hello"`,
		`  namespace: "app-hello"`,
		`    app.kubernetes.io/managed-by: "polder"`,
		`          port: 3128`,
	}
	for _, want := range wantLines {
		if !hasLine(manifest, want) {
			t.Errorf("the manifest of the app's namespace has no line %q", want)
		}
	}
	// Five objects: the namespace and the four network rules.
	if got := countObjects(manifest); got != 5 {
		t.Errorf("the manifest of the app's namespace has %d objects, want 5", got)
	}
}

func TestBuildAppEgressProxyManifest(t *testing.T) {
	manifest, err := BuildAppEgressProxyManifest(hello, "polder-egress-proxy:1")
	if err != nil {
		t.Fatal(err)
	}

	wantLines := []string{
		`  namespace: "app-hello"`,
		`  contract.json: "{\n  \"schema_version\": 1,\n  \"egress\": [{ \"destination\": \"api.github.com\" }]\n}\n"`,
		`        contract-sha256: "095b0cd569663d9badd66861a7ae1827b6d1e5ce6d6d636aa64f5cfabd707997"`,
		`          image: "polder-egress-proxy:1"`,
		`              mountPath: "/etc/polder"`,
		`    - port: 3128`,
	}
	for _, want := range wantLines {
		if !hasLine(manifest, want) {
			t.Errorf("the manifest of the app's egress proxy has no line %q", want)
		}
	}
	// Three objects: the contract, the egress proxy and its Service.
	if got := countObjects(manifest); got != 3 {
		t.Errorf("the manifest of the app's egress proxy has %d objects, want 3", got)
	}
}

// Security: the manifest of the app's namespace lets only the gateway's pod reach the
// app's pod, on the app's port.
func TestAppNamespaceManifestLetsOnlyTheGatewayReachTheApp(t *testing.T) {
	manifest, err := BuildAppNamespaceManifest(hello)
	if err != nil {
		t.Fatal(err)
	}

	wantRule := `  name: app-is-reached-only-by-the-gateway
  namespace: "app-hello"
spec:
  podSelector:
    matchLabels:
      role: app
  policyTypes:
    - Ingress
  ingress:
    - from:
        # The gateway's pod, as kind-cluster/gateway.yaml names it.
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: "polder-gateway"
          podSelector:
            matchLabels:
              role: "gateway"
      ports:
        - protocol: TCP
          port: 8080
`
	if !strings.Contains(manifest, wantRule) {
		t.Errorf("the manifest of the app's namespace does not hold the rule:\n%s\n"+
			"The manifest:\n%s", wantRule, manifest)
	}
}

// Security: the manifest of the app's namespace lets the egress proxy's pod open a
// connection to a public address only, and only on TCP port 443.
func TestAppNamespaceManifestLetsTheEgressProxyReachOnlyPublicAddresses(t *testing.T) {
	manifest, err := BuildAppNamespaceManifest(hello)
	if err != nil {
		t.Fatal(err)
	}

	// The fields of a network rule that the test reads.
	type networkRule struct {
		Metadata struct{ Name string }
		Spec     struct {
			Egress []struct {
				To []struct {
					IPBlock *struct {
						CIDR   string
						Except []string
					}
				}
				Ports []struct {
					Protocol string
					Port     int
				}
			}
		}
	}
	var publicAddressesRule networkRule
	decoder := yaml.NewYAMLToJSONDecoder(strings.NewReader(manifest))
	for publicAddressesRule.Metadata.Name != "egress-proxy-reaches-only-public-addresses" {
		publicAddressesRule = networkRule{}
		if err := decoder.Decode(&publicAddressesRule); err != nil {
			t.Fatalf("looking for the rule in the manifest of the app's namespace: %v", err)
		}
	}
	if got := len(publicAddressesRule.Spec.Egress); got != 2 {
		t.Fatalf("the rule has %d destinations, want 2: the cluster's DNS and an address", got)
	}
	destination := publicAddressesRule.Spec.Egress[1]
	if len(destination.Ports) != 1 ||
		destination.Ports[0].Protocol != "TCP" || destination.Ports[0].Port != 443 {
		t.Errorf("the rule opens the ports %v, want TCP port 443 only", destination.Ports)
	}
	addressBlock := destination.To[0].IPBlock
	isOpen := func(address string) bool {
		if !netip.MustParsePrefix(addressBlock.CIDR).Contains(netip.MustParseAddr(address)) {
			return false
		}
		for _, exceptedBlock := range addressBlock.Except {
			if netip.MustParsePrefix(exceptedBlock).Contains(netip.MustParseAddr(address)) {
				return false
			}
		}
		return true
	}

	closedAddresses := []string{
		"10.96.0.1",       // the cluster's API, on the cluster of kind-cluster/create.sh
		"10.244.0.5",      // a pod of that cluster
		"172.18.0.2",      // a container on a Docker network, as a kind node is
		"192.168.1.10",    // a computer on a private network
		"100.64.0.1",      // the shared address space, which some clusters give to pods
		"127.0.0.1",       // the egress proxy's pod itself
		"169.254.169.254", // the metadata service of a cloud provider
		"0.0.0.0",
		"224.0.0.1",
		"255.255.255.255",
	}
	for _, address := range closedAddresses {
		if isOpen(address) {
			t.Errorf("the rule lets the egress proxy's pod reach %s, which is not public", address)
		}
	}
	// Each address is just outside a private block: 10.0.0.0/8, 100.64.0.0/10,
	// 172.16.0.0/12 and 192.168.0.0/16.
	publicAddresses := []string{
		"11.0.0.1",
		"100.128.0.1",
		"172.32.0.1",
		"192.169.0.1",
	}
	for _, address := range publicAddresses {
		if !isOpen(address) {
			t.Errorf("the rule keeps the egress proxy's pod from %s, which is public", address)
		}
	}
}

// Security: the manifest of the app's namespace lets only the app's pod reach the egress
// proxy's pod, on the egress proxy's port.
func TestAppNamespaceManifestLetsOnlyTheAppReachTheEgressProxy(t *testing.T) {
	manifest, err := BuildAppNamespaceManifest(hello)
	if err != nil {
		t.Fatal(err)
	}

	wantRule := `  name: egress-proxy-is-reached-only-by-the-app
  namespace: "app-hello"
spec:
  podSelector:
    matchLabels:
      role: egress-proxy
  policyTypes:
    - Ingress
  ingress:
    - from:
        - podSelector:
            matchLabels:
              role: app
      ports:
        - protocol: TCP
          port: 3128
`
	if !strings.HasSuffix(manifest, wantRule) {
		t.Errorf("the manifest of the app's namespace does not end with the rule:\n%s\n"+
			"The manifest:\n%s", wantRule, manifest)
	}
}

func TestBuildAppManifest(t *testing.T) {
	cases := []struct {
		name               string
		egressProxyAddress string
		wantProxy          string
	}{
		{name: "an IPv4 address", egressProxyAddress: "10.96.7.7", wantProxy: `"http://10.96.7.7:3128"`},
		{name: "an IPv6 address", egressProxyAddress: "fd00::7", wantProxy: `"http://[fd00::7]:3128"`},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			manifest, err := BuildAppManifest(hello, c.egressProxyAddress, "hello.localhost")
			if err != nil {
				t.Fatal(err)
			}

			wantLines := []string{
				`  namespace: "app-hello"`,
				// Security: the app's image is named by its digest, in Polder's registry.
				`          image: "registry.polder-system.svc:5000/apps/hello@` + hello.ImageDigest + `"`,
				`            - containerPort: 8080`,
				`              value: ` + c.wantProxy,
				`    - port: 8080`,
				`    - "hello.localhost"`,
				`    - name: "apps"`,
				`      namespace: "polder-gateway"`,
				`          port: 8080`,
			}
			for _, want := range wantLines {
				if !hasLine(manifest, want) {
					t.Errorf("the app's manifest has no line %q", want)
				}
			}
			// Three objects: the app, its Service and its route.
			if got := countObjects(manifest); got != 3 {
				t.Errorf("the app's manifest has %d objects, want 3", got)
			}
		})
	}
}

// Security: checks that a text that tries to start a new object stays one value of each
// manifest. A caller could otherwise add an object of its own to the cluster, such as a
// pod with other settings. The test fails if a manifest holds one object more.
func TestManifestsKeepHostileTextAsOneValue(t *testing.T) {
	hostile := "x\"\n---\nkind: Pod\n"
	appSpec := AppSpec{Name: hostile, ImageDigest: hostile, ContractJSON: hostile}

	appNamespaceManifest, err := BuildAppNamespaceManifest(appSpec)
	if err != nil {
		t.Fatal(err)
	}
	if got := countObjects(appNamespaceManifest); got != 5 {
		t.Errorf("the manifest of the app's namespace has %d objects, want 5", got)
	}

	appEgressProxyManifest, err := BuildAppEgressProxyManifest(appSpec, hostile)
	if err != nil {
		t.Fatal(err)
	}
	if got := countObjects(appEgressProxyManifest); got != 3 {
		t.Errorf("the manifest of the app's egress proxy has %d objects, want 3", got)
	}

	appManifest, err := BuildAppManifest(appSpec, hostile, hostile)
	if err != nil {
		t.Fatal(err)
	}
	if got := countObjects(appManifest); got != 3 {
		t.Errorf("the app's manifest has %d objects, want 3", got)
	}
}

// hasLine reports whether one line of manifest is exactly want.
func hasLine(manifest, want string) bool {
	return strings.Contains("\n"+manifest, "\n"+want+"\n")
}

// countObjects counts the objects of manifest. A line "---" separates two objects.
func countObjects(manifest string) int {
	return strings.Count(manifest, "\n---\n") + 1
}

// IsValidAppName must accept the longest name whose namespace name Kubernetes accepts, at
// 63 characters, and refuse a name that is one character longer. The test fails when the
// prefix of the namespace name changes and the pattern does not.
func TestIsValidAppName(t *testing.T) {
	longestAppName := strings.Repeat("a", 63-len(appNamespaceNamePrefix))
	cases := []struct {
		name      string
		appName   string
		wantValid bool
	}{
		{name: "letters", appName: "hello", wantValid: true},
		{name: "one character", appName: "a", wantValid: true},
		{name: "a digit first, and hyphens", appName: "3-holiday-planner", wantValid: true},
		{name: "the longest name", appName: longestAppName, wantValid: true},
		{name: "one character more than the longest name", appName: longestAppName + "a"},
		{name: "no character", appName: ""},
		{name: "a capital letter", appName: "Hello"},
		{name: "an underscore", appName: "hello_world"},
		{name: "a dot", appName: "hello.world"},
		{name: "a slash", appName: "hello/world"},
		{name: "a hyphen first", appName: "-hello"},
		{name: "a hyphen last", appName: "hello-"},
		{name: "a letter with an accent", appName: "héllo"},
		{name: "a line break at the end", appName: "hello\n"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsValidAppName(c.appName); got != c.wantValid {
				t.Errorf("IsValidAppName(%q) is %t, want %t", c.appName, got, c.wantValid)
			}
		})
	}
}
