// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package constants

import "os"

const (
	// LegacyConsulCAFile is the location of the Consul CA file inside the injected pod.
	// This is used with the V1 API.
	LegacyConsulCAFile = "/consul/connect-inject/consul-ca.pem"

	// ConsulCAFile is the location of the Consul CA file inside the injected pod.
	// This is used with the V2 API.
	ConsulCAFile = "/consul/mesh-inject/consul-ca.pem"

	// DefaultConsulNS is the default Consul namespace name.
	DefaultConsulNS = "default"

	// DefaultConsulPartition is the default Consul partition name.
	DefaultConsulPartition = "default"

	// DefaultConsulPeer is the name used to refer to resources that are in the same cluster.
	DefaultConsulPeer = "local"

	// ProxyDefaultInboundPort is the default inbound port for the proxy.
	ProxyDefaultInboundPort = 20000

	// ProxyDefaultHealthPort is the default HTTP health check port for the proxy.
	ProxyDefaultHealthPort = 21000

	// MetaGatewayKind is the meta key name for indicating which kind of gateway a Pod is for, if any.
	// The value should be one of "mesh", "api", or "terminating".
	MetaGatewayKind = "gateway-kind"

	// MetaKeyManagedBy is the meta key name for indicating which Kubernetes controller manages a Consul resource.
	MetaKeyManagedBy = "managed-by"

	// MetaKeyKubeNS is the meta key name for Kubernetes namespace used for the Consul services.
	MetaKeyKubeNS = "k8s-namespace"

	// MetaKeyKubeName is the meta key name for Kubernetes object name used for a Consul object.
	MetaKeyKubeName = "k8s-name"

	// MetaKeyDatacenter is the datacenter that this object was registered from.
	MetaKeyDatacenter = "datacenter"

	// MetaKeyKubeServiceName is the meta key name for Kubernetes service name used for the Consul services.
	MetaKeyKubeServiceName = "k8s-service-name"

	// MetaKeyKubeServiceAccountName is the meta key name for Kubernetes service account name used for the Consul
	// v2 workload identity.
	MetaKeyKubeServiceAccountName = "k8s-service-account-name"

	// MetaKeyPodName is the meta key name for Kubernetes pod name used for the Consul services.
	MetaKeyPodName = "pod-name"

	// MetaKeyPodUID is the meta key name for Kubernetes pod uid used for the Consul services.
	MetaKeyPodUID = "pod-uid"

	// MetaKeyResidentMesh marks a proxy registration as served by the node-level resident proxy.
	MetaKeyResidentMesh = "resident-mesh"

	// MetaKeyResidentNode is the Kubernetes node whose resident proxy serves the workload.
	MetaKeyResidentNode = "resident-node"

	// MetaKeyResidentNetNS is the pod network namespace path the resident proxy binds sockets in.
	MetaKeyResidentNetNS = "resident-netns"

	// MetaKeyResidentPodIP is the workload pod IP of an resident proxy registration, whose address
	// is the node proxy's IP.
	MetaKeyResidentPodIP = "resident-pod-ip"

	// MetaKeyResidentWorkload is the UID of the workload pod of an resident proxy registration. Consul
	// uses it to group the registrations of one workload served by several node-proxy replicas.
	MetaKeyResidentWorkload = "resident-workload"

	// MetaKeyResidentReplica is the replica slot of the ResidentMesh node-proxy pod an resident proxy
	// registration points at. It is absent for the legacy DaemonSet node proxy.
	MetaKeyResidentReplica = "resident-replica"

	// MetaKeyResidentNodeProxyPod is the name of the node-proxy pod an resident proxy registration points at.
	MetaKeyResidentNodeProxyPod = "resident-node-proxy-pod"

	// ResidentNodeProxyCheckName is the name of the health check that reflects the readiness of
	// the node-level resident proxy serving a workload.
	ResidentNodeProxyCheckName = "Resident Node Proxy"

	// DefaultGracefulPort is the default port that consul-dataplane uses for graceful shutdown.
	DefaultGracefulPort = 20600

	// DefaultGracefulShutdownPath is the default path that consul-dataplane uses for graceful shutdown.
	DefaultGracefulShutdownPath = "/graceful_shutdown"

	// DefaultGracefulStartupPath is the default path that consul-dataplane uses for graceful startup.
	DefaultGracefulStartupPath = "/graceful_startup"

	// DefaultWANPort is the default port that consul-dataplane uses for WAN.
	DefaultWANPort = 8443

	// ConsulKubernetesCheckType is the type of health check in Consul for Kubernetes readiness status.
	ConsulKubernetesCheckType = "kubernetes-readiness"

	// ConsulKubernetesCheckName is the name of health check in Consul for Kubernetes readiness status.
	ConsulKubernetesCheckName = "Kubernetes Readiness Check"

	KubernetesSuccessReasonMsg = "Kubernetes health checks passing"

	// CredentialVaultAgentContainerName is the Vault Agent sidecar that renders
	// credentials for a credential-injection terminating gateway.
	CredentialVaultAgentContainerName = "camp-vault-agent"

	// CredentialProcessorContainerName is the credential-injection processor
	// container in a terminating gateway pod.
	CredentialProcessorContainerName = "camp-auth-processor"

	// MeshV2VolumePath is the name of the volume that contains the proxy ID.
	MeshV2VolumePath = "/consul/mesh-inject"

	UseTLSEnvVar          = "CONSUL_USE_TLS"
	CACertFileEnvVar      = "CONSUL_CACERT_FILE"
	CACertPEMEnvVar       = "CONSUL_CACERT_PEM"
	TLSServerNameEnvVar   = "CONSUL_TLS_SERVER_NAME"
	ConsulDualStackEnvVar = "CONSUL_DUAL_STACK"

	// AI agent role and port constants.

	// AIAgentRole is the expected value of AnnotationAIRole for an AI agent workload.
	// The webhook injects the mcp-gateway + OBO sidecars and the endpoints controller
	// stamps the AI block on the Consul catalog registration for pods with this role.
	AIAgentRole = "ai-agent"

	// DefaultAIMCPPort is the loopback port the mcp-gateway outbound listener binds
	// to inside the pod (ai.agent.mcp.port in the Consul service registration).
	DefaultAIMCPPort = 15101

	// DefaultAIHITLPort is the loopback port the mcp-gateway HTTP server listens on
	// for human-in-the-loop approval callbacks (ai.agent.mcp.hitl.port).
	DefaultAIHITLPort = 16101

	// DefaultAIInterceptorPort is the loopback port the governance interceptor proxy
	// binds to for inbound MCP traffic inspection (ai.agent.interceptor.port).
	DefaultAIInterceptorPort = 21101

	// ConsulOBOInboundContainerName is the injected container name for consul-obo-inbound.
	ConsulOBOInboundContainerName = "consul-obo-inbound"

	// ConsulOBOOutboundContainerName is the injected container name for consul-obo-outbound.
	ConsulOBOOutboundContainerName = "consul-obo-outbound"

	// DefaultOBOInboundPort is the loopback port for consul-obo-inbound ext_proc
	// (inbound JWT verify + claim projection). Must not collide with
	// DefaultAIInterceptorPort (21101).
	DefaultOBOInboundPort = 21102

	// DefaultOBOOutboundPort is the loopback port for consul-obo-outbound ext_proc
	// (RFC 8693 OBO exchange). Must not collide with 21101 or 21102.
	DefaultOBOOutboundPort = 21103

	// DefaultOBOInboundBinary is the path to consul-obo-inbound inside its image.
	DefaultOBOInboundBinary = "/usr/local/bin/consul-obo-inbound"

	// DefaultOBOOutboundBinary is the path to consul-obo-outbound inside its image.
	DefaultOBOOutboundBinary = "/usr/local/bin/consul-obo-outbound"

	// DefaultEnvoyAdminPort is the loopback port for Envoy admin (/ready) that
	// OBO sidecars poll before opening the envelope UDS.
	DefaultEnvoyAdminPort = 19000
)

// GetNormalizedConsulNamespace returns the default namespace if the passed namespace
// is empty, otherwise returns back the passed in namespace.
func GetNormalizedConsulNamespace(ns string) string {
	if ns == "" {
		ns = DefaultConsulNS
	}

	return ns
}

// GetNormalizedConsulPartition returns the default partition if the passed partition
// is empty, otherwise returns back the passed in partition.
func GetNormalizedConsulPartition(ap string) string {
	if ap == "" {
		ap = DefaultConsulPartition
	}

	return ap
}

// GetNormalizedConsulPeer returns the default peer if the passed peer
// is empty, otherwise returns back the passed in peer.
func GetNormalizedConsulPeer(peer string) string {
	if peer == "" {
		peer = DefaultConsulPeer
	}

	return peer
}

// IsDualStack checks ConsulDualStackEnvVar is set to true for dual stack.
func IsDualStack() bool {
	return os.Getenv(ConsulDualStackEnvVar) == "true"
}

func Getv4orv6Str(v4, v6 string) string {
	if IsDualStack() {
		return v6
	}
	return v4
}
