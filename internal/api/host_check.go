package api

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// refusedHostSentence refuses a request whose Host header holds a name that polder-server
// does not answer at.
const refusedHostSentence = "Polder is not set up to answer at this host name. Its option " +
	"-allowed-host-names lists the names that it answers at."

// newHostCheckMiddleware returns the middleware that refuses, with 403, a request whose
// Host header holds a name that polder-server does not answer at. A request passes when
// its Host header holds an IP address, localhost or one of allowedHostNames.
func newHostCheckMiddleware(allowedHostNames []string, next http.Handler) http.Handler {
	// A host name has no case, so the names are compared in lower case.
	lowerCaseAllowedHostNames := make([]string, 0, len(allowedHostNames))
	for _, allowedHostName := range allowedHostNames {
		lowerCaseAllowedHostNames = append(
			lowerCaseAllowedHostNames, strings.ToLower(allowedHostName))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Security: protection against DNS rebinding. A hostile site can point its own
		// name at the address of polder-server. A browser then sends the requests of that
		// site's page here as requests of the same origin, which the cross-origin
		// protection lets pass, and the page reads the console and publishes apps. The
		// Host header of such a request still holds the name of the hostile site. No site
		// can take an IP address or localhost as its name, so these two pass.
		if !isAllowedHost(r.Host, lowerCaseAllowedHostNames) {
			http.Error(w, refusedHostSentence, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isAllowedHost says whether hostHeader, the Host header of a request, holds an IP
// address, localhost or one of lowerCaseAllowedHostNames. The port of the header does
// not count.
func isAllowedHost(hostHeader string, lowerCaseAllowedHostNames []string) bool {
	hostName := hostHeader
	if hostWithoutPort, _, err := net.SplitHostPort(hostHeader); err == nil {
		hostName = hostWithoutPort
	}
	// An IPv6 address with no port keeps its brackets, as in [::1].
	hostName = strings.TrimSuffix(strings.TrimPrefix(hostName, "["), "]")
	if _, err := netip.ParseAddr(hostName); err == nil {
		return true
	}
	hostName = strings.ToLower(hostName)
	return hostName == "localhost" || slices.Contains(lowerCaseAllowedHostNames, hostName)
}
