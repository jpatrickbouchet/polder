package egressproxy

import (
	"reflect"
	"strings"
	"testing"
)

func TestNewContract(t *testing.T) {

	cases := []struct {
		name     string
		rawHosts []string
		want     Contract
		wantErr  bool
	}{
		// ok cases
		{
			"valid raw hosts list without upper cases",
			[]string{"api.github.com"},
			Contract{allowedHosts: []string{"api.github.com"}},
			false,
		},
		{
			"valid raw hosts list with upper cases",
			[]string{"API.github.com"},
			Contract{allowedHosts: []string{"api.github.com"}},
			false,
		},
		{
			"empty raw hosts list",
			[]string{},
			Contract{allowedHosts: []string{}},
			false,
		},
		{
			"raw host of 253 characters",
			[]string{strings.Repeat("a", 249) + ".com"},
			Contract{allowedHosts: []string{strings.Repeat("a", 249) + ".com"}},
			false,
		},
		{
			"host written twice",
			[]string{"api.github.com", "api.github.com"},
			Contract{allowedHosts: []string{"api.github.com"}},
			false,
		},
		{
			"same host in two cases",
			[]string{"api.github.com", "API.github.com"},
			Contract{allowedHosts: []string{"api.github.com"}},
			false,
		},
		{
			"two hosts that are not sorted",
			[]string{"example.com", "api.github.com"},
			Contract{allowedHosts: []string{"api.github.com", "example.com"}},
			false,
		},
		// cases raising errors
		{"raw host with a space", []string{"api github.com"}, Contract{}, true},
		{"raw host with an invalid character", []string{"api*github.com"}, Contract{}, true},
		{"raw host with https prefix", []string{"https://api.github.com"}, Contract{}, true},
		{"raw host with port", []string{"api.github.com:443"}, Contract{}, true},
		{"raw host with empty string", []string{""}, Contract{}, true},
		{"raw host of 254 characters", []string{strings.Repeat("a", 254)}, Contract{}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := NewContract(c.rawHosts)
			if (err != nil) != c.wantErr {
				t.Fatalf("got error %v, want an error: %v", err, c.wantErr)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}

}

func TestContractAllows(t *testing.T) {

	cases := []struct {
		name     string
		rawHosts []string
		host     string
		want     bool
	}{
		// allowed cases
		{"allowed host", []string{"api.github.com"}, "api.github.com", true},
		{"host in upper case", []string{"api.github.com"}, "API.GitHub.com", true},
		// refused cases
		{"refused host", []string{"api.github.com"}, "example.com", false},
		{"empty contract", []string{}, "api.github.com", false},
	}

	for _, c := range cases {

		t.Run(c.name, func(t *testing.T) {

			contract, err := NewContract(c.rawHosts)

			if err != nil {
				t.Fatal(err)
			}

			got := contract.Allows(c.host)
			if got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestContractHosts(t *testing.T) {

	contract, err := NewContract([]string{"example.com", "api.github.com"})
	if err != nil {
		t.Fatal(err)
	}

	hosts := contract.Hosts()
	wantedHosts := []string{"api.github.com", "example.com"}

	if !reflect.DeepEqual(hosts, wantedHosts) {
		t.Errorf("got %v, want %v", hosts, wantedHosts)
	}

	hosts[0] = "foo.com"
	if !reflect.DeepEqual(contract.Hosts(), wantedHosts) {
		t.Errorf("got %v, want %v", contract.Hosts(), wantedHosts)
	}

}

func TestLoadContract(t *testing.T) {

	cases := []struct {
		name             string
		input            string
		wantAllowedHosts []string
		wantErr          string
	}{
		{
			"valid contract with multiple hosts",
			`{"schema_version":1, "egress": [{"destination": "api.github.com"}, {"destination": "example.com"}]}`,
			[]string{"api.github.com", "example.com"},
			"",
		},
		{
			"valid contract with upper case in a host",
			`{"schema_version":1, "egress": [{"destination": "API.github.com"}]}`,
			[]string{"api.github.com"},
			"",
		},
		{
			"unsupported schema version",
			`{"schema_version":2, "egress": [{"destination": "api.github.com"}]}`,
			nil,
			"schema version 2 is not supported",
		},
		{
			"missing schema version",
			`{"egress": [{"destination": "api.github.com"}]}`,
			nil,
			"schema version 0 is not supported",
		},
		{
			"bad host",
			`{"schema_version":1, "egress": [{"destination": "api github.com"}]}`,
			nil,
			"is not a valid host",
		},
		{
			"unknown key",
			`{"schema_version":1, "egress": [{"destination": "api.github.com"}], "foo": "bar"}`,
			nil,
			`unknown object member name "foo"`,
		},
		{
			"unknown key in an egress item",
			`{"schema_version":1, "egress": [{"destination": "api.github.com", "methods": ["read"]}]}`,
			nil,
			`unknown object member name "methods" within "/egress/0"`,
		},
		{
			"key written twice",
			`{"schema_version":1, "egress": [{"destination": "api.github.com"}], "egress": [{"destination": "api.github.com"}]}`,
			nil,
			`duplicate object member name "egress"`,
		},
		{
			"broken JSON",
			`{`,
			nil,
			"unexpected EOF",
		},
		{
			"extra content after a valid contract",
			`{"schema_version":1, "egress": [{"destination": "api.github.com"}]}{}`,
			nil,
			"after top-level value",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := LoadContract(strings.NewReader(c.input))

			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("got error %v, want one that contains %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}

			want, err := NewContract(c.wantAllowedHosts)

			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}

}
