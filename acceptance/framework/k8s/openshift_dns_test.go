// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package k8s

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRestoredOpenShiftDNSServers(t *testing.T) {
	const testServer = `{"name":"consul-acceptance","zones":["consul"],"forwardPlugin":{"upstreams":["10.0.0.1"]}}`
	const unrelatedServer = `{"name":"unrelated","zones":["example.com"],"forwardPlugin":{"upstreams":["10.0.0.2"]},"unknown":"preserved"}`
	for _, tc := range []struct {
		name     string
		current  string
		original string
		want     string
		wantErr  bool
	}{
		{name: "restore absent servers", current: "[" + testServer + "]", original: "null", want: "null"},
		{name: "restore empty array", current: "[" + testServer + "]", original: "[]", want: "[]"},
		{name: "preserve unrelated updates", current: "[" + testServer + "," + unrelatedServer + "]", original: "null", want: "[" + unrelatedServer + "]"},
		{name: "already restored", current: "[" + unrelatedServer + "]", original: "null", want: "[" + unrelatedServer + "]"},
		{name: "conflicting change", current: "[" + testServer + "]", original: "null", wantErr: true},
		{name: "invalid JSON", current: "{", original: "null", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := "10.0.0.1"
			if tc.name == "conflicting change" {
				upstream = "10.0.0.9"
			}
			result, err := restoredOpenShiftDNSServers(json.RawMessage(tc.current), json.RawMessage(tc.original), upstream)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(result))
		})
	}
}

func TestUpdatedOpenShiftDNSServers(t *testing.T) {
	const testServer = `{"name":"consul-acceptance","zones":["consul"],"forwardPlugin":{"upstreams":["10.0.0.1"]}}`
	const unrelatedServer = `{"name":"unrelated","zones":["example.com"],"forwardPlugin":{"upstreams":["10.0.0.2"]},"unknown":"preserved"}`
	const updatedServer = `{"name":"consul-acceptance","zones":["consul"],"forwardPlugin":{"policy":"Sequential","upstreams":["10.0.0.5:8053"]}}`
	for _, tc := range []struct {
		name     string
		current  string
		previous string
		want     string
		wantErr  bool
	}{
		{name: "update upstream", current: "[" + testServer + "]", previous: "10.0.0.1", want: "[" + updatedServer + "]"},
		{name: "preserve unrelated servers", current: "[" + unrelatedServer + "," + testServer + "]", previous: "10.0.0.1", want: "[" + unrelatedServer + "," + updatedServer + "]"},
		{name: "forwarder changed", current: "[" + testServer + "]", previous: "10.0.0.9", wantErr: true},
		{name: "forwarder missing", current: "[" + unrelatedServer + "]", previous: "10.0.0.1", wantErr: true},
		{name: "invalid JSON", current: "{", previous: "10.0.0.1", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := updatedOpenShiftDNSServers(json.RawMessage(tc.current), tc.previous, "10.0.0.5:8053")
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(result))
		})
	}
}
