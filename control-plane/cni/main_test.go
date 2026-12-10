// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/containernetworking/cni/pkg/skel"
	"github.com/hashicorp/consul-k8s/control-plane/cni/config"
	"github.com/hashicorp/consul/sdk/nftables"
	"github.com/hashicorp/go-hclog"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/hashicorp/consul-k8s/control-plane/cni/nftlock"
)

const (
	defaultPodName   = "fakePod"
	defaultNamespace = "default"
)

type fakeNftablesProvider struct {
	rules    []string
	applyErr error
}

func (f *fakeNftablesProvider) AddRule(name string, args ...string) {
	var rule []string
	rule = append(rule, name)
	rule = append(rule, args...)

	f.rules = append(f.rules, strings.Join(rule, " "))
}

func (f *fakeNftablesProvider) ApplyRules(command string) error {
	return f.applyErr
}

func (f *fakeNftablesProvider) Rules() []string {
	return f.rules
}

func (f *fakeNftablesProvider) ClearAllRules() {
	f.rules = nil
}

func Test_cmdAdd(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		cmd           *Command
		podName       string
		stdInData     string
		cmdArgs       *skel.CmdArgs
		configuredPod func(*corev1.Pod, *Command) *corev1.Pod
		expectedRules bool
		expectedErr   error
	}{
		{
			name:      "K8S_POD_NAME missing from CNI args, should throw error",
			cmd:       &Command{},
			podName:   "",
			stdInData: goodStdinData,
			configuredPod: func(pod *corev1.Pod, cmd *Command) *corev1.Pod {
				return pod
			},
			expectedErr:   fmt.Errorf("not running in a pod, namespace and pod should have values"),
			expectedRules: false, // Rules won't be applied because the command will throw an error first
		},
		{
			name: "Missing IPs in prevResult in stdin data, should throw error",
			cmd: &Command{
				client: fake.NewSimpleClientset(),
			},
			podName:   "corrupt-prev-result",
			stdInData: missingIPsStdinData,
			configuredPod: func(pod *corev1.Pod, cmd *Command) *corev1.Pod {
				_, err := cmd.client.CoreV1().Pods(defaultNamespace).Create(context.Background(), pod, metav1.CreateOptions{})
				require.NoError(t, err)

				return pod
			},
			expectedErr:   fmt.Errorf("got no container IPs"),
			expectedRules: false, // Rules won't be applied because the command will throw an error first
		},
		{
			name: "Pod with incorrect traffic redirection annotation, should throw error",
			cmd: &Command{
				client: fake.NewSimpleClientset(),
			},
			podName:   "pod-with-incorrect-annotation",
			stdInData: goodStdinData,
			configuredPod: func(pod *corev1.Pod, cmd *Command) *corev1.Pod {
				pod.Annotations[keyInjectStatus] = "true"
				pod.Annotations[keyTransparentProxyStatus] = "enabled"
				pod.Annotations[annotationRedirectTraffic] = "{foo}"
				_, err := cmd.client.CoreV1().Pods(defaultNamespace).Create(context.Background(), pod, metav1.CreateOptions{})
				require.NoError(t, err)

				return pod
			},
			expectedErr:   fmt.Errorf("could not unmarshal %s annotation for %s pod", annotationRedirectTraffic, "pod-with-incorrect-annotation"),
			expectedRules: false, // Rules won't be applied because the command will throw an error first
		},
		{
			name: "Pod with correct annotations, should create redirect traffic rules",
			cmd: &Command{
				client:           fake.NewSimpleClientset(),
				nftablesProvider: &fakeNftablesProvider{},
			},
			podName:   "pod-no-proxy-outbound-port",
			stdInData: goodStdinData,
			configuredPod: func(pod *corev1.Pod, cmd *Command) *corev1.Pod {
				pod.Annotations[keyInjectStatus] = "true"
				pod.Annotations[keyTransparentProxyStatus] = "enabled"
				cfg := nftables.Config{
					ProxyUserID:      "123",
					ProxyInboundPort: 20000,
				}
				nftCfgJSON, err := json.Marshal(&cfg)
				require.NoError(t, err)
				pod.Annotations[annotationRedirectTraffic] = string(nftCfgJSON)
				pod.Annotations[annotationDualStack] = "consul.hashicorp.com/dual-stack"
				_, err = cmd.client.CoreV1().Pods(defaultNamespace).Create(context.Background(), pod, metav1.CreateOptions{})
				require.NoError(t, err)

				return pod
			},
			expectedErr:   nil,
			expectedRules: true, // Rules will be applied
		},
		{
			name: "Pod with correct annotations, using projected tokens should create redirect traffic rules",
			cmd: &Command{
				client:           fake.NewSimpleClientset(),
				nftablesProvider: &fakeNftablesProvider{},
			},
			podName:   "pod-no-proxy-outbound-port",
			stdInData: goodStdinDataWithProjectedToken,
			configuredPod: func(pod *corev1.Pod, cmd *Command) *corev1.Pod {
				pod.Annotations[keyInjectStatus] = "true"
				pod.Annotations[keyTransparentProxyStatus] = "enabled"
				cfg := nftables.Config{
					ProxyUserID:      "123",
					ProxyInboundPort: 20000,
				}
				nftCfgJSON, err := json.Marshal(&cfg)
				require.NoError(t, err)
				pod.Annotations[annotationRedirectTraffic] = string(nftCfgJSON)
				pod.Annotations[annotationDualStack] = "consul.hashicorp.com/dual-stack"
				_, err = cmd.client.CoreV1().Pods(defaultNamespace).Create(context.Background(), pod, metav1.CreateOptions{})
				require.NoError(t, err)

				return pod
			},
			expectedErr:   nil,
			expectedRules: true, // Rules will be applied
		},
		{
			name: "Parsing nft config from CNI_ARGs as in Nomad",
			cmd: &Command{
				client:           fake.NewSimpleClientset(),
				nftablesProvider: &fakeNftablesProvider{},
			},
			cmdArgs: &skel.CmdArgs{ContainerID: "some-container-id",
				IfName: "eth0",
				Args:   fmt.Sprintf("CONSUL_IPTABLES_CONFIG=%s", minimalNftCfgJSON(t)),
				Path:   "/some/bin/path",
			},
			stdInData:     nomadStdinData,
			expectedErr:   nil,
			expectedRules: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.cmdArgs != nil {
				c.cmdArgs.StdinData = []byte(c.stdInData)
				err := c.cmd.cmdAdd(c.cmdArgs)
				require.Equal(t, c.expectedErr, err)
			} else {
				_ = c.configuredPod(minimalPod(c.podName), c.cmd)
				err := c.cmd.cmdAdd(minimalSkelArgs(c.podName, defaultNamespace, c.stdInData))
				require.Equal(t, c.expectedErr, err)
			}

			// Check to see that rules have been generated
			if c.expectedErr == nil && c.expectedRules {
				require.NotEmpty(t, c.cmd.nftablesProvider.Rules())
			}
		})
	}
}

func Test_cmdAdd_NftBundleHint(t *testing.T) {
	t.Parallel()

	nftNotFound := fmt.Errorf("nft binary not found: %w", &exec.Error{Name: "nft", Err: exec.ErrNotFound})
	nftTooOld := errors.New(`failed to apply nftables rules: exit status 1, output: Error: Could not open file "-"`)
	nftRuleRejected := errors.New("failed to apply nftables rules: exit status 1, output: Error: syntax error")

	cases := []struct {
		name       string
		applyErr   error
		nomad      bool
		expectHint bool
	}{
		{name: "node nft missing", applyErr: nftNotFound, expectHint: true},
		{name: "node nft too old", applyErr: nftTooOld, expectHint: true},
		{name: "nft rejected a rule", applyErr: nftRuleRejected, expectHint: false},
		{name: "node nft missing on Nomad", applyErr: nftNotFound, nomad: true, expectHint: false},
		{name: "node nft too old on Nomad", applyErr: nftTooOld, nomad: true, expectHint: false},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cmd := &Command{
				client:           fake.NewSimpleClientset(),
				nftablesProvider: &fakeNftablesProvider{applyErr: c.applyErr},
			}

			var err error
			if c.nomad {
				err = cmd.cmdAdd(&skel.CmdArgs{
					ContainerID: "some-container-id",
					IfName:      "eth0",
					Args:        fmt.Sprintf("CONSUL_IPTABLES_CONFIG=%s", minimalNftCfgJSON(t)),
					Path:        "/some/bin/path",
					StdinData:   []byte(nomadStdinData),
				})
			} else {
				podName := "pod-nft-hint"
				pod := minimalPod(podName)
				pod.Annotations[keyInjectStatus] = "true"
				pod.Annotations[keyTransparentProxyStatus] = "enabled"
				nftCfgJSON, jsonErr := json.Marshal(&nftables.Config{ProxyUserID: "123", ProxyInboundPort: 20000})
				require.NoError(t, jsonErr)
				pod.Annotations[annotationRedirectTraffic] = string(nftCfgJSON)
				pod.Annotations[annotationDualStack] = "consul.hashicorp.com/dual-stack"
				_, createErr := cmd.client.CoreV1().Pods(defaultNamespace).Create(context.Background(), pod, metav1.CreateOptions{})
				require.NoError(t, createErr)
				err = cmd.cmdAdd(minimalSkelArgs(podName, defaultNamespace, goodStdinData))
			}

			require.Error(t, err)
			require.ErrorIs(t, err, c.applyErr)
			if c.expectHint {
				require.Contains(t, err.Error(), nftBundleHint)
			} else {
				require.NotContains(t, err.Error(), "installNftBundle")
			}
		})
	}
}

func writeKubeconfig(t *testing.T, dir string, valid bool) string {
	t.Helper()

	var data string
	if valid {
		data = `
apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: https://127.0.0.1:6443
contexts:
- name: test
  context:
    cluster: test
    user: test
current-context: test
users:
- name: test
  user:
    token: fake-token
`
	} else {
		data = `
apiVersion: v1
kind: Config
clusters:
- name: test
  cluster: {}
`
	}

	path := filepath.Join(dir, "kubeconfig")

	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatalf("failed to write kubeconfig: %v", err)
	}

	return path
}

// TestResolveKubeconfigPath tests the resolveKubeconfigPath function
func TestResolveKubeconfigPath(t *testing.T) {
	now := time.Now()
	older := now.Add(-time.Hour)

	writeFile := func(t *testing.T, path string, mtime time.Time) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte("kubeconfig"), 0600))
		require.NoError(t, os.Chtimes(path, mtime, mtime))
	}

	tests := []struct {
		name                  string
		base                  string
		setup                 func(t *testing.T, dir string)
		wantSuffix            string
		expectError           bool
		expectedErrorContains error
	}{
		{
			name: "stable kubeconfig exists",
			base: "kubeconfig",
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "kubeconfig"), now)
			},
			wantSuffix: "kubeconfig",
		},
		{
			name: "stable path is directory, fallback to versioned",
			base: "kubeconfig",
			setup: func(t *testing.T, dir string) {
				require.NoError(t, os.Mkdir(
					filepath.Join(dir, "kubeconfig"), 0755,
				))
				writeFile(t, filepath.Join(dir, "kubeconfig-1"), now)
			},
			wantSuffix: "kubeconfig-1",
		},
		{
			name: "single versioned kubeconfig",
			base: "kubeconfig",
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "kubeconfig-123"), now)
			},
			wantSuffix: "kubeconfig-123",
		},
		{
			name: "multiple versioned kubeconfigs, newest chosen",
			base: "kubeconfig",
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "kubeconfig-old"), older)
				writeFile(t, filepath.Join(dir, "kubeconfig-new"), now)
			},
			wantSuffix: "kubeconfig-new",
		},
		{
			name: "no kubeconfig files",
			base: "kubeconfig",
			setup: func(t *testing.T, dir string) {
				// Nothing created.
			},
			expectError:           true,
			expectedErrorContains: fmt.Errorf("no kubeconfig found"),
		},
		{
			name: "older legacy with newer versioned kubeconfig",
			base: config.DefaultKubeconfig,
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig), older)
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig+"-123"), now)
			},
			wantSuffix: config.DefaultKubeconfig + "-123",
		},
		{
			name: "newer legacy with older versioned kubeconfig",
			base: config.DefaultKubeconfig,
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig), now)
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig+"-123"), older)
			},
			wantSuffix: config.DefaultKubeconfig,
		},
		{
			name: "equal modification times prefer exact path",
			base: config.DefaultKubeconfig,
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig), now)
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig+"-123"), now)
			},
			wantSuffix: config.DefaultKubeconfig,
		},
		{
			name: "legacy kubeconfig only",
			base: config.DefaultKubeconfig,
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig), older)
			},
			wantSuffix: config.DefaultKubeconfig,
		},
		{
			name: "versioned kubeconfig only",
			base: config.DefaultKubeconfig,
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig+"-123"), now)
			},
			wantSuffix: config.DefaultKubeconfig + "-123",
		},
		{
			name: "custom kubeconfig preserves exact path precedence",
			base: "custom-kubeconfig",
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "custom-kubeconfig"), older)
				writeFile(t, filepath.Join(dir, "custom-kubeconfig-123"), now)
			},
			wantSuffix: "custom-kubeconfig",
		},
		{
			name: "explicit installation-specific kubeconfig preserves exact path",
			base: config.DefaultKubeconfig + "-123",
			setup: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig+"-123"), older)
				writeFile(t, filepath.Join(dir, config.DefaultKubeconfig+"-123-456"), now)
			},
			wantSuffix: config.DefaultKubeconfig + "-123",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)

			got, err := resolveKubeconfigPath(dir, tc.base)

			if tc.expectError {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expectedErrorContains.Error())
				return
			}

			require.NoError(t, err)
			require.True(t, filepath.IsAbs(got))
			require.Equal(t, filepath.Join(dir, tc.wantSuffix), got)
		})
	}
}

func TestCreateK8sClient(t *testing.T) {
	t.Parallel()
	logger := hclog.NewNullLogger()

	tests := []struct {
		setup                 func(t *testing.T) *PluginConf
		expectedErrorContains error
		expectedError         bool
		expectClient          bool
		name                  string
	}{
		{
			name: "Client success",
			setup: func(t *testing.T) *PluginConf {
				dir := t.TempDir()
				writeKubeconfig(t, dir, true)
				return &PluginConf{
					CNINetDir:  dir,
					Kubeconfig: "kubeconfig",
				}
			},
			expectedError: false,
			expectClient:  true,
		},
		{
			name: "No Kubeconfig found",
			setup: func(t *testing.T) *PluginConf {
				dir := t.TempDir()
				return &PluginConf{
					CNINetDir:  dir,
					Kubeconfig: "",
				}
			},
			expectedErrorContains: fmt.Errorf("failed to load kubeconfig"),
			expectedError:         true,
			expectClient:          false,
		},
		{
			name: "error from BuildConfigFromFlags",
			setup: func(t *testing.T) *PluginConf {
				dir := t.TempDir()
				writeKubeconfig(t, dir, false) // invalid content
				return &PluginConf{
					CNINetDir:  dir,
					Kubeconfig: "kubeconfig", // ALWAYS this
				}
			},
			expectedErrorContains: fmt.Errorf("failed to load kubeconfig"),
			expectedError:         true,
			expectClient:          false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.setup(t)
			cmd := &Command{}
			err := cmd.createK8sClient(cfg, logger)
			if tt.expectedError {
				require.Contains(t, err.Error(), tt.expectedErrorContains.Error())
				t.Logf("✅ expected error occurred: %v", err)
			} else {
				require.NoError(t, err)
				require.NotNil(t, cmd.client)
				t.Log("✅ client created successfully")
			}
		})
	}
}
func TestCreateK8sClientWithStaleLegacyKubeconfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	base := config.DefaultKubeconfig
	logger := hclog.NewNullLogger()

	legacy := filepath.Join(dir, base)
	versioned := filepath.Join(dir, base+"-123456789")

	// Generate a complete, valid kubeconfig using the existing helper.
	path := writeKubeconfig(t, dir, true)
	data, err := os.ReadFile(path)
	require.NoError(t, err)

	// Remove the helper's original kubeconfig file.
	require.NoError(t, os.Remove(path))

	// Simulate the malformed server URL observed in the customer incident.
	legacyData := strings.Replace(
		string(data),
		"https://127.0.0.1:6443",
		`https\://[30.128.0.1]:443`,
		1,
	)

	require.NotEqual(t, string(data), legacyData)
	require.NoError(t, os.WriteFile(legacy, []byte(legacyData), 0600))

	now := time.Now()
	older := now.Add(-time.Hour)

	require.NoError(t, os.Chtimes(legacy, older, older))

	cfg := &PluginConf{
		CNINetDir:  dir,
		Kubeconfig: base,
	}

	// Confirm that the legacy kubeconfig alone causes client initialization
	// to fail.
	cmd := &Command{}
	err = cmd.createK8sClient(cfg, logger)
	require.Error(t, err)
	require.Nil(t, cmd.client)

	t.Logf("Legacy kubeconfig initialization error: %v", err)

	// Simulate a newer installation writing a valid kubeconfig.
	require.NoError(t, os.WriteFile(versioned, data, 0600))
	require.NoError(t, os.Chtimes(versioned, now, now))

	// Verify that Kubernetes client initialization now succeeds.
	cmd = &Command{}
	require.NoError(t, cmd.createK8sClient(cfg, logger))
	require.NotNil(t, cmd.client)

	t.Log("Kubernetes client successfully initialized using newer kubeconfig")
}

func TestSkipTrafficRedirection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		annotatedPod func(*corev1.Pod) *corev1.Pod
		expectedSkip bool
	}{
		{
			name: "Pod with both annotations correctly set",
			annotatedPod: func(pod *corev1.Pod) *corev1.Pod {
				pod.Annotations[keyInjectStatus] = "foo"
				pod.Annotations[keyTransparentProxyStatus] = "bar"
				return pod
			},
			expectedSkip: false,
		},
		{
			name: "Pod with v2 annotations correctly set",
			annotatedPod: func(pod *corev1.Pod) *corev1.Pod {
				pod.Annotations[keyMeshInjectStatus] = "foo"
				pod.Annotations[keyTransparentProxyStatus] = "bar"
				return pod
			},
			expectedSkip: false,
		},
		{
			name: "Pod without annotations, will timeout waiting",
			annotatedPod: func(pod *corev1.Pod) *corev1.Pod {
				return pod
			},
			expectedSkip: true,
		},
		{
			name: "Pod only with connect-inject-status annotation will skip because missing other annotation",
			annotatedPod: func(pod *corev1.Pod) *corev1.Pod {
				pod.Annotations[keyInjectStatus] = "foo"
				return pod
			},
			expectedSkip: true,
		},
		{
			name: "Pod with only transparent-proxy-status annotation will skip because missing other annotation",
			annotatedPod: func(pod *corev1.Pod) *corev1.Pod {
				pod.Annotations[keyTransparentProxyStatus] = "foo"
				return pod
			},
			expectedSkip: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			actual := skipTrafficRedirection(*c.annotatedPod(minimalPod(defaultPodName)))
			require.Equal(t, c.expectedSkip, actual)
		})
	}
}

func TestParseAnnotation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		annotation   string
		configurePod func(*corev1.Pod) *corev1.Pod
		expected     nftables.Config
		err          error
	}{
		{
			name:       "Pod with nftables.Config annotation",
			annotation: annotationRedirectTraffic,
			configurePod: func(pod *corev1.Pod) *corev1.Pod {
				// Use nftables.Config so that if the Config struct ever changes that the test is still valid
				cfg := nftables.Config{ProxyUserID: "1234"}
				j, err := json.Marshal(&cfg)
				if err != nil {
					t.Fatalf("could not marshal nft config: %v", err)
				}
				pod.Annotations[annotationRedirectTraffic] = string(j)
				return pod
			},
			expected: nftables.Config{
				ProxyUserID: "1234",
			},
			err: nil,
		},
		{
			name:       "Pod without nftables.Config annotation",
			annotation: annotationRedirectTraffic,
			configurePod: func(pod *corev1.Pod) *corev1.Pod {
				return pod
			},
			expected: nftables.Config{},
			err:      fmt.Errorf("could not find %s annotation for %s pod", annotationRedirectTraffic, defaultPodName),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			actual, err := parseAnnotation(*c.configurePod(minimalPod(defaultPodName)), c.annotation)
			require.Equal(t, c.expected, actual)
			require.Equal(t, c.err, err)
		})
	}
}

func minimalPod(podName string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:   defaultNamespace,
			Name:        podName,
			Annotations: map[string]string{},
		},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name: "web",
				},
				{
					Name: "web-side",
				},
			},
		},
	}
}

func minimalSkelArgs(podName, namespace, stdinData string) *skel.CmdArgs {
	return &skel.CmdArgs{
		ContainerID: "some-container-id",
		Netns:       "/some/netns/path",
		IfName:      "eth0",
		Args:        fmt.Sprintf("K8S_POD_NAME=%s;K8S_POD_NAMESPACE=%s", podName, namespace),
		Path:        "/some/bin/path",
		StdinData:   []byte(stdinData),
	}
}

const goodStdinData = `{
    "cniVersion": "0.3.1",
	"name": "kindnet",
	"type": "kindnet",
    "capabilities": {
        "testCapability": false
    },
    "ipam": {
        "type": "host-local"
    },
    "dns": {
        "nameservers": ["nameserver"],
        "domain": "domain",
        "search": ["search"],
        "options": ["option"]
    },
    "prevResult": {
        "cniversion": "0.3.1",
        "interfaces": [
            {
                "name": "eth0",
                "sandbox": "/tmp"
            }
        ],
        "ips": [
            {
                "version": "4",
                "address": "10.0.0.2/24",
                "gateway": "10.0.0.1",
                "interface": 0
            }
        ],
        "routes": []

    },
    "cni_bin_dir": "/opt/cni/bin",
    "cni_net_dir": "/etc/cni/net.d",
    "kubeconfig": "ZZZ-consul-cni-kubeconfig",
    "log_level": "info",
	"cni_host_token_path":"",
	"cni_token_path": "/var/run/secrets/kubernetes.io/serviceaccount/token",
	"autorotate_token": false,
    "multus": false,
    "name": "consul-cni",
    "type": "consul-cni"
}`

const goodStdinDataWithProjectedToken = `{
    "cniVersion": "0.3.1",
	"name": "kindnet",
	"type": "kindnet",
    "capabilities": {
        "testCapability": false
    },
    "ipam": {
        "type": "host-local"
    },
    "dns": {
        "nameservers": ["nameserver"],
        "domain": "domain",
        "search": ["search"],
        "options": ["option"]
    },
    "prevResult": {
        "cniversion": "0.3.1",
        "interfaces": [
            {
                "name": "eth0",
                "sandbox": "/tmp"
            }
        ],
        "ips": [
            {
                "version": "4",
                "address": "10.0.0.2/24",
                "gateway": "10.0.0.1",
                "interface": 0
            }
        ],
        "routes": []

    },
    "cni_bin_dir": "/opt/cni/bin",
    "cni_net_dir": "/etc/cni/net.d",
    "kubeconfig": "ZZZ-consul-cni-kubeconfig",
    "log_level": "info",
	"cni_token_path": "/var/run/secrets/kubernetes.io/serviceaccount/token",
	"cni_host_token_path": "/etc/cni/net.d/cni-host-token",
	"autorotate_token": true,
    "multus": false,
    "name": "consul-cni",
    "type": "consul-cni"
}`

const missingIPsStdinData = `{
    "cniVersion": "0.3.1",
	"name": "kindnet",
	"type": "kindnet",
    "capabilities": {
        "testCapability": false
    },
    "ipam": {
        "type": "host-local"
    },
    "dns": {
        "nameservers": ["nameserver"],
        "domain": "domain",
        "search": ["search"],
        "options": ["option"]
    },
    "prevResult": {
        "cniversion": "0.3.1",
        "interfaces": [
            {
                "name": "eth0",
                "sandbox": "/tmp"
            }
        ],
        "routes": []

    },
    "cni_bin_dir": "/opt/cni/bin",
    "cni_net_dir": "/etc/cni/net.d",
    "kubeconfig": "ZZZ-consul-cni-kubeconfig",
    "log_level": "info",
	"cni_host_token_path":"",
	"cni_token_path": "/var/run/secrets/kubernetes.io/serviceaccount/token",
	"autorotate_token": false,
    "multus": false,
    "name": "consul-cni",
    "type": "consul-cni"
}`

const nomadStdinData = `{
    "cniVersion": "0.4.0",
    "dns": {},
    "prevResult": {
        "cniversion": "0.4.0",
        "interfaces": [
            {
                "name": "eth0",
                "mac": "aa:bb:cc:dd:ee:ff",
                "sandbox": "/var/rum/netns/16c"
            }
        ],
        "ips": [
            {
                "version": "4",
                "address": "10.0.0.2/24",
                "gateway": "10.0.0.1",
                "interface": 0
            }
        ],
        "routes": []

    },
    "cni_bin_dir": "/opt/cni/bin",
    "cni_net_dir": "/etc/cni/net.d",
    "log_level": "info",
	"cni_host_token_path":"",
	"cni_token_path": "/var/run/secrets/kubernetes.io/serviceaccount/token",
	"autorotate_token": false,
    "name": "nomad",
    "type": "consul-cni"
}
`

func minimalNftCfgJSON(t *testing.T) string {
	cfg := nftables.Config{
		ConsulDNSIP:          "127.0.0.1",
		ConsulDNSPort:        8600,
		ProxyUserID:          "101",
		ProxyInboundPort:     20000,
		ProxyOutboundPort:    15001,
		ExcludeInboundPorts:  []string{"9000"},
		ExcludeOutboundPorts: []string{"15002"},
		ExcludeOutboundCIDRs: []string{"10.0.0.0/24"},
		ExcludeUIDs:          []string{"1", "42"},
		NetNS:                "/some/netns/path",
	}
	buf, err := json.Marshal(cfg)
	require.NoError(t, err)
	return string(buf)
}

func Test_cmdAdd_Resident(t *testing.T) {
	t.Parallel()

	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
		Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{
			{Type: corev1.NodeHostName, Address: "node-1"},
			{Type: corev1.NodeInternalIP, Address: "10.0.0.5"},
		}},
	}
	pod := minimalPod(defaultPodName)
	pod.Spec.NodeName = "node-1"
	pod.Annotations[keyInjectStatus] = "injected"
	pod.Annotations[keyResidentMeshStatus] = waiting
	pod.Annotations[annotationResidentRedirectConfig] = `{"InboundPort":15006,"OutboundPort":15001,"ProxyMark":1337,"ConsulDNSPort":8600,"ProbePorts":["8080"]}`

	provider := &fakeNftablesProvider{}
	cmd := &Command{client: fake.NewSimpleClientset(node, pod), nftablesProvider: provider}

	require.NoError(t, cmd.cmdAdd(minimalSkelArgs(defaultPodName, defaultNamespace, goodStdinData)))

	updated, err := cmd.client.CoreV1().Pods(defaultNamespace).Get(context.Background(), defaultPodName, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, complete, updated.Annotations[keyResidentMeshStatus])
	require.Equal(t, "/some/netns/path", updated.Annotations[annotationResidentNetNS])
	_, hasTproxyStatus := updated.Annotations[keyTransparentProxyStatus]
	require.False(t, hasTproxyStatus, "resident pods must not go through the sidecar redirection path")

	rules := provider.Rules()
	require.Contains(t, rules, "nft add rule inet consul_resident CONSUL_RESIDENT_NAT_OUTPUT meta mark 0x539 return")
	require.Contains(t, rules, "nft add rule inet consul_resident CONSUL_RESIDENT_INBOUND ip saddr 10.0.0.5 tcp dport 8080 return")
	require.Contains(t, rules, "nft add rule inet consul_resident CONSUL_RESIDENT_DNS ip daddr 127.0.0.1 udp dport 53 dnat to 127.0.0.1:8600")
	for _, r := range rules {
		require.NotContains(t, r, "consul_tproxy")
	}
}

func Test_cmdAdd_ResidentMissingConfig(t *testing.T) {
	t.Parallel()

	pod := minimalPod(defaultPodName)
	pod.Annotations[keyInjectStatus] = "injected"
	pod.Annotations[keyResidentMeshStatus] = waiting
	cmd := &Command{client: fake.NewSimpleClientset(pod), nftablesProvider: &fakeNftablesProvider{}}

	err := cmd.cmdAdd(minimalSkelArgs(defaultPodName, defaultNamespace, goodStdinData))
	require.ErrorContains(t, err, annotationResidentRedirectConfig)
}
func notFound(string) (string, error) { return "", exec.ErrNotFound }

// writeBundle creates <binDir>/consul-nft as a symlink to a versioned bundle directory, mirroring what
// install-cni does, and returns the resolved bundle directory. The fake ld.so writes its arguments and
// stdin to <bundle>/out.
func writeBundle(t *testing.T, binDir string, loaderScript string) string {
	t.Helper()
	bundle := filepath.Join(binDir, ".consul-nft-v-test")
	require.NoError(t, os.MkdirAll(filepath.Join(bundle, "lib"), 0o755))
	if loaderScript == "" {
		out := filepath.Join(bundle, "out")
		loaderScript = "#!/bin/sh\necho \"$@\" > " + out + "\nfor a; do f=$a; done\ncat \"$f\" >> " + out + "\n"
	}
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "ld.so"), []byte(loaderScript), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "nft"), []byte("nft"), 0o755))
	require.NoError(t, os.Symlink(filepath.Base(bundle), filepath.Join(binDir, bundledNftName)))
	require.NoError(t, os.WriteFile(filepath.Join(binDir, nftlock.FileName), nil, 0o644))
	resolved, err := filepath.EvalSymlinks(bundle)
	require.NoError(t, err)
	return resolved
}

func TestNftProvider_RulesAndClear(t *testing.T) {
	p := newNftProvider(nil, "")
	p.AddRule("nft", "add", "table", "inet", "consul")
	p.AddRule("nft", "add", "chain", "inet", "consul", "PREROUTING")
	require.Equal(t, []string{
		"nft add table inet consul",
		"nft add chain inet consul PREROUTING",
	}, p.Rules())

	p.ClearAllRules()
	require.Empty(t, p.Rules())
}

func TestNftProvider_NftCommand(t *testing.T) {
	hostNft := func(string) (string, error) { return "/usr/sbin/nft", nil }

	t.Run("falls back to host nft without bundle", func(t *testing.T) {
		p := newNftProvider(nil, "", t.TempDir())
		p.lookPath = hostNft
		cmd, release, err := p.nftCommand()
		require.NoError(t, err)
		release()
		require.Equal(t, []string{"/usr/sbin/nft"}, cmd)
	})

	t.Run("prefers bundle through its loader over host nft", func(t *testing.T) {
		empty, dir := t.TempDir(), t.TempDir()
		bundle := writeBundle(t, dir, "")
		p := newNftProvider(nil, "", "", empty, dir)
		p.lookPath = hostNft
		cmd, release, err := p.nftCommand()
		require.NoError(t, err)
		require.Equal(t, []string{
			filepath.Join(bundle, "ld.so"), "--library-path", filepath.Join(bundle, "lib"), filepath.Join(bundle, "nft"),
		}, cmd)

		// The bundle stays locked until release so the installer cannot remove it while nft runs.
		_, err = nftlock.Exclusive(dir, 50*time.Millisecond)
		require.ErrorContains(t, err, "timed out")
		release()
		unlock, err := nftlock.Exclusive(dir, time.Second)
		require.NoError(t, err)
		unlock()
	})

	t.Run("ignores bundle without lock file", func(t *testing.T) {
		dir := t.TempDir()
		writeBundle(t, dir, "")
		require.NoError(t, os.Remove(filepath.Join(dir, nftlock.FileName)))
		p := newNftProvider(nil, "", dir)
		p.lookPath = hostNft
		cmd, release, err := p.nftCommand()
		require.NoError(t, err)
		release()
		require.Equal(t, []string{"/usr/sbin/nft"}, cmd)
	})

	t.Run("falls back to host nft when the bundle stays locked by the installer", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("locking is a no-op on Windows")
		}
		dir := t.TempDir()
		writeBundle(t, dir, "")
		unlock, err := nftlock.Exclusive(dir, time.Second)
		require.NoError(t, err)
		defer unlock()
		p := newNftProvider(nil, "", dir)
		p.lookPath = hostNft
		p.lockTimeout = 50 * time.Millisecond
		cmd, release, err := p.nftCommand()
		require.NoError(t, err)
		release()
		require.Equal(t, []string{"/usr/sbin/nft"}, cmd)
	})

	t.Run("fails when the bundle stays locked and there is no host nft", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("locking is a no-op on Windows")
		}
		dir := t.TempDir()
		writeBundle(t, dir, "")
		unlock, err := nftlock.Exclusive(dir, time.Second)
		require.NoError(t, err)
		defer unlock()
		p := newNftProvider(nil, "", dir)
		p.lookPath = notFound
		p.lockTimeout = 50 * time.Millisecond
		_, _, err = p.nftCommand()
		require.ErrorContains(t, err, "nft binary not found in PATH")
		require.ErrorContains(t, err, "could not lock bundled")
		require.ErrorContains(t, err, "timed out")
	})

	t.Run("ignores incomplete bundle", func(t *testing.T) {
		dir := t.TempDir()
		bundle := writeBundle(t, dir, "")
		require.NoError(t, os.Chmod(filepath.Join(bundle, "nft"), 0o644))
		p := newNftProvider(nil, "", dir)
		p.lookPath = notFound
		_, _, err := p.nftCommand()
		require.ErrorContains(t, err, "nft binary not found in PATH")
		require.ErrorContains(t, err, filepath.Join(dir, bundledNftName))
	})

	t.Run("ignores dangling symlink", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Symlink(".consul-nft-v-gone", filepath.Join(dir, bundledNftName)))
		p := newNftProvider(nil, "", dir)
		p.lookPath = notFound
		_, _, err := p.nftCommand()
		require.ErrorContains(t, err, "nft binary not found in PATH")
	})
}

func TestNftProvider_ApplyRules(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake loader")
	}

	t.Run("runs bundled nft with a script file inside the netns", func(t *testing.T) {
		dir, tmp := t.TempDir(), t.TempDir()
		t.Setenv("TMPDIR", tmp)
		bundle := writeBundle(t, dir, "")
		var gotNS string
		p := newNftProvider(nil, "/var/run/netns/pod", dir)
		p.lookPath = notFound
		p.runInNetNS = func(path string, fn func() error) error {
			gotNS = path
			return fn()
		}
		p.AddRule("nft", "add", "table", "inet", "consul")
		p.AddRule("nft", "add", "chain", "inet", "consul", "OUTPUT")

		require.NoError(t, p.ApplyRules("nft"))
		require.Equal(t, "/var/run/netns/pod", gotNS)
		got, err := os.ReadFile(filepath.Join(bundle, "out"))
		require.NoError(t, err)
		require.Regexp(t, "^"+regexp.QuoteMeta("--library-path "+filepath.Join(bundle, "lib")+" "+filepath.Join(bundle, "nft")+
			" -f "+tmp+string(filepath.Separator))+`consul-cni-nft-\d+\.nft\n`+
			regexp.QuoteMeta("add table inet consul\nadd chain inet consul OUTPUT\n")+"$", string(got))
		left, err := os.ReadDir(tmp)
		require.NoError(t, err)
		require.Empty(t, left, "script file must be removed")
	})

	t.Run("no netns runs in current namespace", func(t *testing.T) {
		dir := t.TempDir()
		writeBundle(t, dir, "")
		p := newNftProvider(nil, "", dir)
		p.lookPath = notFound
		p.runInNetNS = func(string, func() error) error { return errors.New("should not be called") }
		p.AddRule("nft", "flush", "ruleset")
		require.NoError(t, p.ApplyRules("nft"))
	})

	t.Run("returns netns error", func(t *testing.T) {
		dir := t.TempDir()
		writeBundle(t, dir, "")
		p := newNftProvider(nil, "/var/run/netns/missing", dir)
		p.lookPath = notFound
		p.runInNetNS = func(string, func() error) error { return errors.New("netns gone") }
		require.ErrorContains(t, p.ApplyRules("nft"), "netns gone")
	})

	t.Run("returns nft failure output", func(t *testing.T) {
		dir, tmp := t.TempDir(), t.TempDir()
		t.Setenv("TMPDIR", tmp)
		writeBundle(t, dir, "#!/bin/sh\necho boom >&2\nexit 1\n")
		p := newNftProvider(nil, "", dir)
		p.lookPath = notFound
		err := p.ApplyRules("nft")
		require.ErrorContains(t, err, "failed to apply nftables rules")
		require.ErrorContains(t, err, "boom")
		left, err := os.ReadDir(tmp)
		require.NoError(t, err)
		require.Empty(t, left, "script file must be removed")
	})

	t.Run("no nft available", func(t *testing.T) {
		p := newNftProvider(nil, "", t.TempDir())
		p.lookPath = notFound
		require.ErrorContains(t, p.ApplyRules("nft"), "nft binary not found")
	})
}

func TestHasNftBundle(t *testing.T) {
	t.Run("no bundle installed", func(t *testing.T) {
		require.False(t, hasNftBundle([]string{"", t.TempDir()}))
	})

	t.Run("bundle installed", func(t *testing.T) {
		dir := t.TempDir()
		writeBundle(t, dir, "")
		require.True(t, hasNftBundle([]string{"", t.TempDir(), dir}))
	})

	t.Run("only lock file present while the bundle is being installed", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, nftlock.FileName), nil, 0o644))
		require.True(t, hasNftBundle([]string{dir}))
	})
}
