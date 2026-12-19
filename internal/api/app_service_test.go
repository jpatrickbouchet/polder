package api

import (
	"bytes"
	"errors"
	"testing"

	"github.com/jpatrickbouchet/polder/internal/deploy"
)

// Security: checks that hasNewHost fails closed. It reports a new host when the egress
// proxy refuses the published contract, and it returns the cluster's error when a read of
// the cluster fails. With an answer of no new host in these cases, a publish would give
// the app a host that no person approved. The test also checks the plain cases: a host
// that the published contract does not hold is new, every host of an app that is not
// published is new, and a contract with no host holds no new host. The test fails when
// hasNewHost gives another answer or another error than those of its case.
func TestHasNewHost(t *testing.T) {
	const (
		contractWithNoHost   = `{"schema_version": 1, "egress": []}`
		contractWithOneHost  = `{"schema_version": 1, "egress": [{"destination": "example.org"}]}`
		contractWithTwoHosts = `{"schema_version": 1, "egress": [
			{"destination": "api.github.com"}, {"destination": "example.org"}]}`
		contractWithAnotherHost = `{"schema_version": 1, "egress": [
			{"destination": "api.github.com"}, {"destination": "www.example.org"}]}`
	)
	clusterError := errors.New("the fake cluster is down")
	cases := []struct {
		name string
		// appPhase and publishedContract say what the fake cluster holds for the app
		// hello.
		appPhase          deploy.AppPhase
		publishedContract string
		readError         error
		specReadError     error
		requestedContract string
		wantNewHost       bool
		// wantErrorText is the text of the error. It is empty for no error.
		wantErrorText string
	}{
		{
			name:              "an app that is not published",
			appPhase:          deploy.AppPhaseDoesNotExist,
			requestedContract: contractWithOneHost,
			wantNewHost:       true,
		},
		{
			name:              "an app that is not published, with a contract that holds no host",
			appPhase:          deploy.AppPhaseDoesNotExist,
			requestedContract: contractWithNoHost,
		},
		{
			name:              "a published app, with the same hosts",
			appPhase:          deploy.AppPhaseRunning,
			publishedContract: contractWithTwoHosts,
			requestedContract: contractWithTwoHosts,
		},
		{
			name:              "a published app, with one host more",
			appPhase:          deploy.AppPhaseRunning,
			publishedContract: contractWithOneHost,
			requestedContract: contractWithTwoHosts,
			wantNewHost:       true,
		},
		{
			name:              "a published app, with one host less",
			appPhase:          deploy.AppPhaseRunning,
			publishedContract: contractWithTwoHosts,
			requestedContract: contractWithOneHost,
		},
		{
			name:              "a published app, with as many hosts and another last host",
			appPhase:          deploy.AppPhaseRunning,
			publishedContract: contractWithTwoHosts,
			requestedContract: contractWithAnotherHost,
			wantNewHost:       true,
		},
		{
			name:              "a published app that cannot start, with one host more",
			appPhase:          deploy.AppPhaseCannotStart,
			publishedContract: contractWithNoHost,
			requestedContract: contractWithOneHost,
			wantNewHost:       true,
		},
		{
			name:              "a published app whose contract the egress proxy refuses",
			appPhase:          deploy.AppPhaseRunning,
			publishedContract: contractWithAPath,
			requestedContract: contractWithOneHost,
			wantNewHost:       true,
		},
		{
			name:              "a contract that the egress proxy refuses",
			appPhase:          deploy.AppPhaseRunning,
			requestedContract: contractWithAPath,
			wantErrorText:     `"api.github.com/users" is not a valid host`,
		},
		{
			name:              "the cluster does not give the status of the app",
			readError:         clusterError,
			requestedContract: contractWithOneHost,
			wantErrorText:     clusterError.Error(),
		},
		{
			name:              "the cluster does not give what was published for the app",
			appPhase:          deploy.AppPhaseRunning,
			specReadError:     clusterError,
			requestedContract: contractWithOneHost,
			wantErrorText:     clusterError.Error(),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			publishedAppSpec := deploy.AppSpec{ContractJSON: c.publishedContract}
			fake := &fakeDeployer{
				appStatuses:   map[string]deploy.AppStatus{"hello": {Phase: c.appPhase}},
				appSpecs:      map[string]deploy.AppSpec{"hello": publishedAppSpec},
				readError:     c.readError,
				specReadError: c.specReadError,
			}
			if c.appPhase == deploy.AppPhaseDoesNotExist {
				// Makes the fake's ReadAppSpec fail for an app that is not published, as
				// the ReadAppSpec of a KubernetesDeployer does. The test then fails when
				// hasNewHost reads what was published for such an app.
				fake.specReadError = errors.New("the app is not published")
			}
			appServiceUnderTest := newTestAppService(fake, &bytes.Buffer{})
			appSpec := deploy.AppSpec{Name: "hello", ContractJSON: c.requestedContract}
			gotNewHost, err := appServiceUnderTest.hasNewHost(t.Context(), appSpec)

			gotErrorText := ""
			if err != nil {
				gotErrorText = err.Error()
			}
			if gotErrorText != c.wantErrorText {
				t.Errorf("got the error %q, want %q", gotErrorText, c.wantErrorText)
			}
			if gotNewHost != c.wantNewHost {
				t.Errorf("got a new host: %t, want %t", gotNewHost, c.wantNewHost)
			}
			if fake.receivedAppSpec != (deploy.AppSpec{}) || len(fake.publishRequests) != 0 {
				t.Errorf("hasNewHost changed the fake cluster")
			}
		})
	}
}
