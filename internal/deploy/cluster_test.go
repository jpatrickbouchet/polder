package deploy

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// A kubeconfig with two contexts. Its current context is "other".
const testKubeconfig = `apiVersion: v1
kind: Config
current-context: other
clusters:
  - name: polder
    cluster:
      server: https://polder.test:6443
  - name: other
    cluster:
      server: https://other.test:6443
users:
  - name: maintainer
    user:
      token: not-a-real-token
contexts:
  - name: kind-polder
    context:
      cluster: polder
      user: maintainer
  - name: other
    context:
      cluster: other
      user: maintainer
`

// writeTestKubeconfig writes testKubeconfig to a file, and makes that file the
// kubeconfig for the time of the test.
func writeTestKubeconfig(t *testing.T) {
	t.Helper()
	kubeconfigFilepath := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(kubeconfigFilepath, []byte(testKubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", kubeconfigFilepath)
}

func TestLoadKubeconfigContext(t *testing.T) {
	writeTestKubeconfig(t)

	clusterConfig, err := LoadKubeconfigContext("kind-polder")
	if err != nil {
		t.Fatal(err)
	}
	wantHost := "https://polder.test:6443"
	if clusterConfig.Host != wantHost {
		t.Errorf("got the host %q, want %q", clusterConfig.Host, wantHost)
	}
	if clusterConfig.Timeout != clusterRequestTimeout {
		t.Errorf("got the timeout %v, want %v", clusterConfig.Timeout, clusterRequestTimeout)
	}
	if clusterConfig.QPS != unlimitedRequestsPerSecond {
		t.Errorf("got %v requests per second, want %v",
			clusterConfig.QPS, unlimitedRequestsPerSecond)
	}
	gatewayURL := &url.URL{Scheme: "http", Host: "localhost:8901"}
	_, err = NewKubernetesDeployer(clusterConfig, "polder-egress-proxy:dev", gatewayURL)
	if err != nil {
		t.Errorf("NewKubernetesDeployer refuses the config: %v", err)
	}
}

func TestLoadKubeconfigContextRefusesAContext(t *testing.T) {
	cases := []struct {
		name        string
		contextName string
		wantError   string
	}{
		{
			name:        "no context name",
			contextName: "",
			wantError:   "the name of a kubeconfig context is required",
		},
		{
			name:        "a context that the kubeconfig does not have",
			contextName: "kind-missing",
			wantError:   `the kubeconfig has no context "kind-missing"`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			writeTestKubeconfig(t)

			_, err := LoadKubeconfigContext(c.contextName)
			if err == nil {
				t.Fatalf("got no error, want %q", c.wantError)
			}
			if err.Error() != c.wantError {
				t.Errorf("got the error %q, want %q", err, c.wantError)
			}
		})
	}
}

func TestLoadInClusterConfigRefusesAProgramOutsideAPod(t *testing.T) {
	// A program finds the cluster's API through these two variables, which only a pod has.
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	_, err := LoadInClusterConfig()
	wantError := "the program does not run in a pod"
	if err == nil {
		t.Fatalf("got no error, want %q", wantError)
	}
	if err.Error() != wantError {
		t.Errorf("got the error %q, want %q", err, wantError)
	}
}
