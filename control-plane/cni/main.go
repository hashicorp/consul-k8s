// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/containernetworking/cni/pkg/skel"
	"github.com/containernetworking/cni/pkg/types"
	current "github.com/containernetworking/cni/pkg/types/100"
	cniv "github.com/containernetworking/cni/pkg/version"
	"github.com/hashicorp/consul-k8s/control-plane/cni/config"
	"github.com/hashicorp/consul-k8s/version"
	"github.com/hashicorp/consul/sdk/nftables"
	"github.com/hashicorp/go-hclog"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	bv "github.com/containernetworking/plugins/pkg/utils/buildversion"
)

const (
	// These annotations are duplicated from control-plane/connect-inject/annotations_and_labels.go in
	// order to prevent pulling in dependencies.

	// keyInjectStatus is the key of the annotation that is added to
	// a pod after an injection is done.
	keyInjectStatus = "consul.hashicorp.com/connect-inject-status"

	// keyMeshInjectStatus is the mesh v2 key of the annotation that is added to
	// a pod after an injection is done.
	keyMeshInjectStatus = "consul.hashicorp.com/mesh-inject-status"

	// keyTransparentProxyStatus is the key of the annotation that is added to
	// a pod when transparent proxy is done.
	keyTransparentProxyStatus = "consul.hashicorp.com/transparent-proxy-status"

	// waiting is used in conjunction with keyTransparentProxyStatus as a simple way to
	// indicate the status of the CNI plugin.
	waiting = "waiting"

	// complete is used in conjunction with keyTransparentProxyStatus as a simple way to
	// indicate the status of the CNI plugin.
	complete = "complete"

	// annotationRedirectTraffic stores nftables.Config information so that the CNI plugin can use it to apply
	// nft traffic redirection rules.
	annotationRedirectTraffic = "consul.hashicorp.com/redirect-traffic-config"

	// annotationDualStack stores if pod need to run in dualstack mode
	annotationDualStack = "consul.hashicorp.com/dual-stack"

	// keyResidentMeshStatus is set to "waiting" by the webhook for pods enrolled in the resident mesh
	// and set to "complete" by this plugin once redirection rules are applied.
	keyResidentMeshStatus = "consul.hashicorp.com/resident-mesh-status"

	// annotationResidentRedirectConfig stores the residentRedirectConfig JSON written by the webhook.
	annotationResidentRedirectConfig = "consul.hashicorp.com/resident-redirect-config"

	// annotationResidentNetNS is written by this plugin with the pod network namespace path so that
	// the node proxy can create sockets inside the pod network namespace.
	annotationResidentNetNS = "consul.hashicorp.com/resident-netns"
)

// residentRedirectConfig is the webhook-provided part of nftables.ResidentConfig.
type residentRedirectConfig struct {
	InboundPort          int
	OutboundPort         int
	ProxyMark            uint32
	ConsulDNSIP          string
	ConsulDNSPort        int
	ProbePorts           []string
	ExcludeInboundPorts  []string
	ExcludeOutboundPorts []string
	ExcludeOutboundCIDRs []string
	DualStack            bool
}

type Command struct {
	// client is a kubernetes client
	client kubernetes.Interface
	// nftablesProvider is the Provider that will apply nft rules. Used for testing.
	nftablesProvider nftables.Provider
}

type CNIArgs struct {
	// types.CommonArgs are args that are passed as part of the CNI standard.
	types.CommonArgs
	// IP address assigned to the pod from a previous plugin.
	IP net.IP
	// K8S_POD_NAME is the pod that the plugin is running for.
	K8S_POD_NAME types.UnmarshallableString
	// K8S_POD_NAMESPACE is the namespace that the plugin is running for.
	K8S_POD_NAMESPACE types.UnmarshallableString
	// K8S_POD_INFRA_CONTAINER_ID is the runtime container ID that the pod runs under.
	K8S_POD_INFRA_CONTAINER_ID types.UnmarshallableString

	// CONSUL_IPTABLES_CONFIG is the runtime traffic redirection configuration passed by
	// the orchestrator (e.g. the Nomad client agent). The field name is kept as-is for
	// backward compatibility with existing Nomad senders.
	// TODO: rename to CONSUL_NFTABLES_CONFIG once the Nomad sender is updated.
	CONSUL_IPTABLES_CONFIG types.UnmarshallableString
}

// PluginConf is the configuration used by the plugin.
type PluginConf struct {
	// NetConf is the CNI Specification configuration for standard fields like Name, Type,
	// CNIVersion and PrevResult.
	types.NetConf

	// RuntimeConfig is the config passed from the kubelet to plugin at runtime.
	RuntimeConfig *struct{} `json:"runtime_config"`

	// Name of the plugin (consul-cni).
	Name string `json:"name"`
	// Type of plugin (consul-cni).
	Type string `json:"type"`
	// CNIBinDir is the location of the cni config files on the node. Can be set as a cli flag.
	CNIBinDir string `json:"cni_bin_dir"`
	// CNINetDir is the location of the cni plugin on the node. Can be set as a cli flag.
	CNINetDir string `json:"cni_net_dir"`
	// Multus is if the plugin is a multus plugin. Can be set as a cli flag.
	Multus bool `json:"multus"`
	// Kubeconfig file name. Can be set as a cli flag.
	Kubeconfig string `json:"kubeconfig"`
	// LogLevel is the logging level. Can be set as a cli flag.
	LogLevel string `json:"log_level"`
}

// parseConfig parses the supplied CNI configuration (and prevResult) from stdin.
func parseConfig(stdin []byte) (*PluginConf, error) {
	cfg := PluginConf{}

	if err := json.Unmarshal(stdin, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse network configuration: %w", err)
	}

	// The previous result is passed from the previously run plugin to our plugin. We do not
	// do anything with the result but instead just pass it on when our plugin is finished.
	if err := cniv.ParsePrevResult(&cfg.NetConf); err != nil {
		return nil, fmt.Errorf("could not parse prevResult: %w", err)
	}

	return &cfg, nil
}

// cmdAdd is called for ADD requests.
func (c *Command) cmdAdd(args *skel.CmdArgs) error {
	cfg, err := parseConfig(args.StdinData)
	if err != nil {
		return err
	}

	// Get the values of args passed through CNI_ARGS.
	cniArgs := CNIArgs{}
	if err := types.LoadArgs(args.Args, &cniArgs); err != nil {
		return err
	}

	podNamespace := string(cniArgs.K8S_POD_NAMESPACE)
	podName := string(cniArgs.K8S_POD_NAME)
	cniArgsNftCfg := string(cniArgs.CONSUL_IPTABLES_CONFIG)

	// We should never encounter this unless there has been an error in the
	// kubelet. A good safeguard.
	if (podNamespace == "" || podName == "") && cniArgsNftCfg == "" {
		return fmt.Errorf("not running in a pod, namespace and pod should have values")
	}

	logPrefix := fmt.Sprintf("%s/%s", podNamespace, podName)
	logger := hclog.New(&hclog.LoggerOptions{
		Name:  logPrefix,
		Level: hclog.LevelFromString(cfg.LogLevel),
	})

	logger.Debug("consul-cni plugin config", "config", cfg)

	// Only chained plugins have a previous result.
	var result *current.Result

	// Check to see if the plugin is a chained plugin.
	if cfg.PrevResult == nil {
		// The plugin is not chained (ie multus) so create a fake result
		result = &current.Result{
			CNIVersion: "0.3.1",
		}
	} else {
		prevResult, err := current.GetResult(cfg.PrevResult)
		if err != nil {
			return fmt.Errorf("failed to convert prevResult: %w", err)
		}
		if len(prevResult.IPs) == 0 {
			return fmt.Errorf("got no container IPs")
		}
		// Pass the prevResult through this plugin to the next one.
		result = prevResult
	}

	var nftCfg nftables.Config
	dualStack := false
	// If cniArgsNftCfg is populated we're on Nomad, otherwise we're on K8s
	if cniArgsNftCfg != "" {
		var err error
		nftCfg, err = parseNftCfgFromCNIArgs(cniArgsNftCfg)
		if err != nil {
			return err
		}
	} else {
		if c.client == nil {
			if err := c.createK8sClient(cfg, logger); err != nil {
				return err
			}
		}

		ctx := context.Background()
		pod, err := c.client.CoreV1().Pods(podNamespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("error retrieving pod: %s", err)
		}

		if isResidentPod(*pod) {
			if err := c.setupResident(ctx, *pod, args.Netns, logger); err != nil {
				return err
			}
			return types.PrintResult(result, cfg.CNIVersion)
		}

		// Skip traffic redirection if the correct annotations are not on the pod.
		if skipTrafficRedirection(*pod) {
			logger.Debug("skipping traffic redirection because the pod is either not injected or transparent proxy is disabled: %s", pod.Name)
			return types.PrintResult(result, cfg.CNIVersion)
		}

		// We do not throw an error here because kubernetes will often throw a
		// benign error where the pod has been updated in between the get and
		// update of the annotation. Eventually kubernetes will update the
		// annotation
		ok := c.updateTransparentProxyStatusAnnotation(podName, podNamespace, waiting)
		if !ok {
			logger.Info("unable to update %s pod annotation to waiting", keyTransparentProxyStatus)
		}

		// Parse the cni-proxy-config annotation into a traffic redirection Config object.
		nftCfg, err = parseAnnotation(*pod, annotationRedirectTraffic)
		if err != nil {
			return err
		}
		dualStack, err = parseDualStackAnnotation(*pod, annotationDualStack)
		if err != nil {
			return err
		}
	}

	// Set NetNS passed through the CNI.
	nftCfg.NetNS = args.Netns

	// Set the provider to a fake provider in testing. If install-cni installed the bundled consul-nft
	// (-install-nft-bundle, e.g. on GKE), use a provider that prefers it. Otherwise leave the provider unset
	// so that the default provider runs the node's nft.
	usingBundle := false
	if c.nftablesProvider != nil {
		nftCfg.NftablesProvider = c.nftablesProvider
	} else if dirs := bundledNftDirs(cfg.CNIBinDir); hasNftBundle(dirs) {
		logger.Debug("using bundled nft", "dirs", dirs)
		nftCfg.NftablesProvider = newNftProvider(logger, args.Netns, dirs...)
		usingBundle = true
	}

	// Apply the nft rules.
	err = nftables.Setup(nftCfg, dualStack)
	if err != nil {
		// Point Kubernetes users at the bundled nft when the node's own nft could not run at all.
		// Nomad has no Helm values, so the hint does not apply there.
		if !usingBundle && cniArgsNftCfg == "" && nodeNftUnusable(err) {
			return fmt.Errorf("could not apply nftables rules: %w; %s", err, nftBundleHint)
		}
		return fmt.Errorf("could not apply nftables rules: %w", err)
	}

	if cniArgsNftCfg == "" {
		// We do not throw an error here because kubernetes will often throw a
		// benign error where the pod has been updated in between the get and update
		// of the annotation. Eventually kubernetes will update the annotation
		ok := c.updateTransparentProxyStatusAnnotation(podName, podNamespace, complete)
		if !ok {
			logger.Info("unable to update %s pod annotation to complete", keyTransparentProxyStatus)
		}
	}

	logger.Debug("traffic redirect rules applied to pod: %s", podName)

	// Pass through the result for the next plugin even if we are the final
	// plugin in the chain.
	return types.PrintResult(result, cfg.CNIVersion)
}

// cmdDel is called for DELETE requests.
func cmdDel(_ *skel.CmdArgs) error {
	// Nothing to do but this function will still be called as part of the CNI specification.
	return nil
}

// cmdCheck is called for CHECK requests.
func cmdCheck(_ *skel.CmdArgs) error {
	// Nothing to do but this function will still be called as part of the CNI specification.
	return nil
}

func main() {
	c := &Command{}
	bv.BuildVersion = version.GetHumanVersion()
	skel.PluginMain(c.cmdAdd, cmdCheck, cmdDel, cniv.All, bv.BuildString("consul-cni"))
}

func resolveKubeconfigPath(dir, base string) (string, error) {
	stable := filepath.Join(dir, base)

	var newest string
	var newestTime time.Time

	if fi, err := os.Stat(stable); err == nil && !fi.IsDir() {
		// Preserve exact-path precedence for non-default kubeconfig names.
		if base != config.DefaultKubeconfig {
			return stable, nil
		}

		// Include the legacy kubeconfig in the modification-time comparison
		// to prevent stale files from taking precedence over newer
		// installation-specific kubeconfigs following an upgrade.
		newest = stable
		newestTime = fi.ModTime()
	}

	// Find installation-specific kubeconfig files with the given base name.
	pattern := stable + "-*"
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return "", fmt.Errorf("glob failed for %s: %w", pattern, err)
	}

	if len(matches) == 0 && newest == "" {
		return "", fmt.Errorf("no kubeconfig found at %s or %s-*", stable, stable)
	}

	// Select the most recently modified kubeconfig, preferring the
	// exact path when modification times are equal.
	for _, fp := range matches {
		fi, err := os.Stat(fp)
		if err != nil || fi.IsDir() {
			continue
		}

		if newest == "" || fi.ModTime().After(newestTime) {
			newestTime = fi.ModTime()
			newest = fp
		}
	}

	if newest == "" {
		return "", fmt.Errorf("no valid kubeconfig found at %s or %s-*", stable, stable)
	}

	return newest, nil
}

// createK8sClient configures the command's Kubernetes API client if it doesn't
// already exist.
// TODO: remove logger for auth provider details
func (c *Command) createK8sClient(cfg *PluginConf, logger hclog.Logger) error {
	dir := cfg.CNINetDir
	base := cfg.Kubeconfig

	path, err := resolveKubeconfigPath(dir, base)
	if err != nil {
		logger.Warn(
			"kubeconfig not found, falling back to default client-go behavior",
			"dir", dir,
			"base", base,
			"err", err,
		)
		path = ""
	}

	restConfig, err := clientcmd.BuildConfigFromFlags("", path)
	if err != nil {
		return fmt.Errorf("failed to load kubeconfig %q: %w", path, err)
	}
	if restConfig == nil {
		return fmt.Errorf("restConfig is nil for kubeconfig %q", path)
	}
	logger.Info("tokenFile used  - ", restConfig.BearerTokenFile)

	client, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return fmt.Errorf("error initializing Kubernetes client: %w", err)
	}

	c.client = client
	return nil
}

// skipTrafficRedirection looks for annotations on the pod and determines if it should skip traffic redirection.
// The absence of the annotations is the equivalent of "disabled" because it means that the connect-inject mutating
// webhook did not run against the pod.
func skipTrafficRedirection(pod corev1.Pod) bool {
	// If keyInjectStatus exists, then we are dealing with a mesh v1 pod
	// else we have a mesh v2 pod. We need to check for both before we can skip.
	if anno, ok := pod.Annotations[keyInjectStatus]; !ok || anno == "" {
		if anno, ok := pod.Annotations[keyMeshInjectStatus]; !ok || anno == "" {
			return true
		}
	}

	if anno, ok := pod.Annotations[keyTransparentProxyStatus]; !ok || anno == "" {
		return true
	}
	return false
}

func parseNftCfgFromCNIArgs(args string) (nftables.Config, error) {
	cfg := nftables.Config{}
	err := json.Unmarshal([]byte(args), &cfg)
	if err != nil {
		return cfg, fmt.Errorf("could not unmarshal CNI args: %w", err)
	}
	return cfg, nil
}

// parseAnnotation parses the cni-proxy-config annotation into a nftables.Config object.
func parseAnnotation(pod corev1.Pod, annotation string) (nftables.Config, error) {
	anno, ok := pod.Annotations[annotation]
	if !ok {
		return nftables.Config{}, fmt.Errorf("could not find %s annotation for %s pod", annotation, pod.Name)
	}
	cfg := nftables.Config{}
	err := json.Unmarshal([]byte(anno), &cfg)
	if err != nil {
		return nftables.Config{}, fmt.Errorf("could not unmarshal %s annotation for %s pod", annotation, pod.Name)
	}
	return cfg, nil
}

// parseDualStackAnnotation parses if pod dualstack annotation.
func parseDualStackAnnotation(pod corev1.Pod, annotation string) (bool, error) {
	anno, ok := pod.Annotations[annotation]
	if !ok {
		return false, fmt.Errorf("could not find %s annotation for %s pod", annotation, pod.Name)
	}
	if anno == "true" {
		return true, nil
	}
	return false, nil
}

// isResidentPod returns true if the webhook enrolled the pod in the resident mesh.
func isResidentPod(pod corev1.Pod) bool {
	if pod.Annotations[keyInjectStatus] == "" {
		return false
	}
	_, ok := pod.Annotations[keyResidentMeshStatus]
	return ok
}

// setupResident applies resident redirection rules in the pod network namespace and records the
// network namespace path on the pod. Unlike the sidecar path, failing to record the annotations
// is an error: the node proxy and the endpoints controller cannot serve the pod without them.
func (c *Command) setupResident(ctx context.Context, pod corev1.Pod, netNS string, logger hclog.Logger) error {
	anno, ok := pod.Annotations[annotationResidentRedirectConfig]
	if !ok {
		return fmt.Errorf("could not find %s annotation for %s pod", annotationResidentRedirectConfig, pod.Name)
	}
	var redirectCfg residentRedirectConfig
	if err := json.Unmarshal([]byte(anno), &redirectCfg); err != nil {
		return fmt.Errorf("could not unmarshal %s annotation for %s pod: %w", annotationResidentRedirectConfig, pod.Name, err)
	}

	residentCfg := nftables.ResidentConfig{
		NetNS:                netNS,
		ProxyMark:            redirectCfg.ProxyMark,
		InboundPort:          redirectCfg.InboundPort,
		OutboundPort:         redirectCfg.OutboundPort,
		ConsulDNSIP:          redirectCfg.ConsulDNSIP,
		ConsulDNSPort:        redirectCfg.ConsulDNSPort,
		ProbePorts:           redirectCfg.ProbePorts,
		ExcludeInboundPorts:  redirectCfg.ExcludeInboundPorts,
		ExcludeOutboundPorts: redirectCfg.ExcludeOutboundPorts,
		ExcludeOutboundCIDRs: redirectCfg.ExcludeOutboundCIDRs,
		NftablesProvider:     c.nftablesProvider,
	}
	if len(redirectCfg.ProbePorts) > 0 {
		nodeIP, err := c.nodeInternalIP(ctx, pod.Spec.NodeName, redirectCfg.DualStack)
		if err != nil {
			return err
		}
		residentCfg.NodeIP = nodeIP
	}

	if err := nftables.SetupResident(residentCfg, redirectCfg.DualStack); err != nil {
		return fmt.Errorf("could not apply resident nftables rules: %w", err)
	}

	if err := c.updateResidentAnnotations(ctx, pod.Name, pod.Namespace, netNS); err != nil {
		return fmt.Errorf("could not update resident annotations for %s pod: %w", pod.Name, err)
	}
	logger.Debug("resident traffic redirect rules applied", "pod", pod.Name, "netns", netNS)
	return nil
}

// nodeInternalIP returns the node's InternalIP. pod.Status.HostIP is not reliable during CNI ADD
// because the kubelet has not yet reported pod status.
func (c *Command) nodeInternalIP(ctx context.Context, nodeName string, ipv6 bool) (string, error) {
	node, err := c.client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("error retrieving node %q: %w", nodeName, err)
	}
	for _, addr := range node.Status.Addresses {
		if addr.Type != corev1.NodeInternalIP {
			continue
		}
		ip := net.ParseIP(addr.Address)
		if ip == nil {
			continue
		}
		if (ip.To4() == nil) == ipv6 {
			return ip.String(), nil
		}
	}
	return "", fmt.Errorf("node %q has no InternalIP address", nodeName)
}

// updateResidentAnnotations records the network namespace and marks resident redirection complete,
// retrying on update conflicts.
func (c *Command) updateResidentAnnotations(ctx context.Context, podName, namespace, netNS string) error {
	var err error
	for i := 0; i < 5; i++ {
		var pod *corev1.Pod
		pod, err = c.client.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if pod.Annotations == nil {
			pod.Annotations = map[string]string{}
		}
		pod.Annotations[annotationResidentNetNS] = netNS
		pod.Annotations[keyResidentMeshStatus] = complete
		if _, err = c.client.CoreV1().Pods(namespace).Update(ctx, pod, metav1.UpdateOptions{}); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// updateTransparentProxyStatusAnnotation updates the transparent-proxy-status annotation. We use it as a simple inicator of
// CNI status on the pod.  Failing is not fatal.
func (c *Command) updateTransparentProxyStatusAnnotation(podName, namespace, status string) bool {
	// Refresh the pod so that we can update it without problems
	pod, err := c.client.CoreV1().Pods(namespace).Get(context.Background(), podName, metav1.GetOptions{})
	if err != nil {
		return false
	}
	pod.Annotations[keyTransparentProxyStatus] = status
	_, err = c.client.CoreV1().Pods(namespace).Update(context.Background(), pod, metav1.UpdateOptions{})
	return err == nil
}

const nftBundleHint = "the node's own nft is missing or too old (for example on GKE Container-Optimized OS); " +
	"set connectInject.cni.installNftBundle=true so consul-cni uses its bundled nft"

// nodeNftUnusable reports whether the node's nft could not run at all, as opposed to running and
// rejecting a rule.
func nodeNftUnusable(err error) bool {
	// No nft (or nsenter) on PATH, e.g. GKE <= 1.36. The sdk wraps exec.LookPath's error with %w.
	if errors.Is(err, exec.ErrNotFound) {
		return true
	}
	// nft < 0.8.4 can't read a script from stdin, e.g. GKE 1.37 (COS 133 ships nft 0.8).
	return strings.Contains(err.Error(), `Could not open file "-"`)
}
