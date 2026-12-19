package egressproxy

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

// maxHostNameLength is the length of the longest host name that DNS accepts,
// in characters.
const maxHostNameLength = 253

// A Contract holds the hosts that an app may call.
// It stores them in lower case, each one once, sorted.
type Contract struct {
	allowedHosts []string
}

// hostPattern matches a host name in lower case: labels of letters, digits and
// hyphens, separated by dots. A label neither starts nor ends with a hyphen.
var hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// isValidHostName reports whether hostName is a host name in lower case: it
// has at most maxHostNameLength characters, and it matches hostPattern.
func isValidHostName(hostName string) bool {

	if len(hostName) > maxHostNameLength {
		return false
	}

	if !hostPattern.MatchString(hostName) {
		return false
	}

	return true

}

// NewContract returns a Contract that allows rawHosts.
// It ignores their case, and it keeps each host once.
// It returns an error if one of them is not a host name.
func NewContract(rawHosts []string) (Contract, error) {
	allowedHosts := make([]string, 0, len(rawHosts))
	for _, rawHost := range rawHosts {
		host := strings.ToLower(rawHost)
		if !isValidHostName(host) {
			return Contract{}, fmt.Errorf("%q is not a valid host", rawHost)
		}
		allowedHosts = append(allowedHosts, host)

	}
	slices.Sort(allowedHosts)
	allowedHosts = slices.Compact(allowedHosts)
	return Contract{allowedHosts: allowedHosts}, nil

}

// Allows reports whether the app may call host.
// The match is exact. It ignores the case of host.
func (c Contract) Allows(host string) bool {
	return slices.Contains(c.allowedHosts, strings.ToLower(host))
}

// Hosts returns the hosts that the app may call, in lower case and sorted.
// It returns a copy, so that a caller cannot change the contract.
func (c Contract) Hosts() []string {
	return slices.Clone(c.allowedHosts)
}

// contractFile mirrors the JSON file of a contract.
type contractFile struct {
	SchemaVersion int `json:"schema_version"`
	Egress        []struct {
		Destination string `json:"destination"`
	} `json:"egress"`
}

// LoadContract reads a contract in JSON from r.
// It returns an error if r does not hold exactly one well-formed contract:
// broken JSON, a key that the egress proxy does not know, a key written twice, or
// text after the contract. It also returns an error if the schema version
// is not 1, or if a host is not a host name.
func LoadContract(r io.Reader) (Contract, error) {
	var file contractFile
	err := json.UnmarshalRead(r, &file, json.RejectUnknownMembers(true))
	if err != nil {
		return Contract{}, fmt.Errorf("reading the contract: %w", err)
	}
	if file.SchemaVersion != 1 {
		return Contract{}, fmt.Errorf("schema version %d is not supported", file.SchemaVersion)
	}

	rawHosts := make([]string, 0, len(file.Egress))
	for _, egressItem := range file.Egress {
		rawHosts = append(rawHosts, egressItem.Destination)
	}
	return NewContract(rawHosts)
}
