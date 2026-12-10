// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package constants

const (
	// KeyInjectStatus is the key of the annotation that is added to
	// a pod after an injection is done.
	KeyInjectStatus = "consul.hashicorp.com/connect-inject-status"

	// KeyTransparentProxyStatus is the key of the annotation that is added to
	// a pod when transparent proxy is done.
	KeyTransparentProxyStatus = "consul.hashicorp.com/transparent-proxy-status"

	// KeyManagedBy is the key of the label that is added to pods managed
	// by the Endpoints controller. This is to support upgrading from consul-k8s
	// without Endpoints controller to consul-k8s with Endpoints controller
	// without disrupting services managed the old way.
	KeyManagedBy = "consul.hashicorp.com/connect-inject-managed-by"

	// AnnotationInject is the key of the annotation that controls whether
	// injection is explicitly enabled or disabled for a pod. This should
	// be set to a truthy or falsy value, as parseable by strconv.ParseBool.
	AnnotationInject = "consul.hashicorp.com/connect-inject"

	// AnnotationGatewayKind is the key of the annotation that indicates pods
	// that represent Consul Connect Gateways. This should be set to a
	// value that is either "mesh-gateway", "ingress-gateway", "terminating-gateway",
	// or "api-gateway".
	AnnotationGatewayKind = "consul.hashicorp.com/gateway-kind"

	// AnnotationGatewayConsulServiceName is the key of the annotation whose value
	// is the service name with which the mesh gateway is registered.
	AnnotationGatewayConsulServiceName = "consul.hashicorp.com/gateway-consul-service-name"

	// AnnotationMeshGatewayContainerPort is the key of the annotation whose value is
	// used as the port and also registered as the LAN port when the mesh-gateway
	// service is registered.
	AnnotationMeshGatewayContainerPort = "consul.hashicorp.com/mesh-gateway-container-port"

	// AnnotationInferenceGatewayPort is the Consul catalog service port for an
	// inference-gateway pod. Stamped by InferenceGatewayController from
	// spec.service.ports[0] (defaulting to 8443) so createGatewayRegistrations
	// can read the correct port from the pod without accessing the CRD.
	AnnotationInferenceGatewayPort = "consul.hashicorp.com/inference-gateway-port"

	// AnnotationGatewayWANSource is the key of the annotation that determines which
	// source to use to determine the wan address and wan port for the mesh-gateway
	// service registration.
	AnnotationGatewayWANSource = "consul.hashicorp.com/gateway-wan-address-source"

	// AnnotationGatewayWANAddress is the key of the annotation that when the source
	// of the mesh-gateway is 'Static', is the value of the WAN address for the gateway.
	AnnotationGatewayWANAddress = "consul.hashicorp.com/gateway-wan-address-static"

	// AnnotationGatewayWANPort is the key of the annotation whose value is the
	// WAN port for the mesh-gateway service registration.
	AnnotationGatewayWANPort = "consul.hashicorp.com/gateway-wan-port"

	// AnnotationGatewayNamespace is the key of the annotation that indicates the
	// Consul namespace where a Terminating or Ingress Gateway pod is deployed.
	AnnotationGatewayNamespace = "consul.hashicorp.com/gateway-namespace"

	// AnnotationInjectMountVolumes is the key of the annotation that controls whether
	// the data volume that connect inject uses to store data including the Consul ACL token
	// is mounted to other containers in the pod. It is a comma-separated list of container names
	// to mount the volume on. It will be mounted at the path `/consul/connect-inject`.
	AnnotationInjectMountVolumes = "consul.hashicorp.com/connect-inject-mount-volume"

	// AnnotationService is the name of the service to proxy.
	// This defaults to the name of the Kubernetes service associated with the pod.
	AnnotationService = "consul.hashicorp.com/connect-service"

	// AnnotationKubernetesService is the name of the Kubernetes service to register.
	// This allows a pod to specify what Kubernetes service should trigger a Consul
	// service registration in the case of multiple services referencing a deployment.
	AnnotationKubernetesService = "consul.hashicorp.com/kubernetes-service"

	// AnnotationPort is the name or value of the port to proxy incoming
	// connections to.
	AnnotationPort = "consul.hashicorp.com/connect-service-port"

	// AnnotationDefaultPort is the name or value of the service port that should
	// be marked as default in Consul service registration when multiple ports are
	// registered.
	AnnotationDefaultPort = "consul.hashicorp.com/connect-service-default-port"

	// AnnotationProxyConfigMap allows for default values to be set in the opaque config map
	// during proxy registration. The value for this annotation is expected to be valid json.
	// Other annotations / configuration may overwrite the values in the map.
	AnnotationProxyConfigMap = "consul.hashicorp.com/proxy-config-map"

	// AnnotationUpstreams is a list of upstreams to register with the
	// proxy in the format of `<service-name>:<local-port>,...`. The
	// service name should map to a Consul service name and the local port
	// is the local port in the pod that the listener will bind to. It can
	// be a named port.
	AnnotationUpstreams = "consul.hashicorp.com/connect-service-upstreams"

	// AnnotationTags is a list of tags to register with the service
	// this is specified as a comma separated list e.g. abc,123.
	AnnotationTags = "consul.hashicorp.com/service-tags"

	// AnnotationMeta is a list of metadata key/value pairs to add to the service
	// registration. This is specified in the format `<key>:<value>`
	// e.g. consul.hashicorp.com/service-meta-foo:bar.
	AnnotationMeta = "consul.hashicorp.com/service-meta-"

	// AnnotationUseProxyHealthCheck creates a readiness listener on the sidecar proxy and
	// queries this instead of the application health check for the status of the application.
	// Enable this only if the application does not support health checks.
	AnnotationUseProxyHealthCheck = "consul.hashicorp.com/use-proxy-health-check"

	// AnnotationSidecarProxyStartupFailureSeconds configures how long the k8s startup probe will wait for
	// success before the proxy is considered to be unhealthy and the container is restarted.
	AnnotationSidecarProxyStartupFailureSeconds = "consul.hashicorp.com/sidecar-proxy-startup-failure-seconds"

	// AnnotationSidecarProxyLivenessFailureSeconds configures how long the k8s liveness probe will wait for
	// before the proxy is considered to be unhealthy and the container is restarted.
	AnnotationSidecarProxyLivenessFailureSeconds = "consul.hashicorp.com/sidecar-proxy-liveness-failure-seconds"

	// annotations for sidecar proxy resource limits.
	AnnotationSidecarProxyCPULimit      = "consul.hashicorp.com/sidecar-proxy-cpu-limit"
	AnnotationSidecarProxyCPURequest    = "consul.hashicorp.com/sidecar-proxy-cpu-request"
	AnnotationSidecarProxyMemoryLimit   = "consul.hashicorp.com/sidecar-proxy-memory-limit"
	AnnotationSidecarProxyMemoryRequest = "consul.hashicorp.com/sidecar-proxy-memory-request"

	// annotations for sidecar proxy lifecycle configuration.
	AnnotationEnableSidecarProxyLifecycle                       = "consul.hashicorp.com/enable-sidecar-proxy-lifecycle"
	AnnotationEnableSidecarProxyLifecycleShutdownDrainListeners = "consul.hashicorp.com/enable-sidecar-proxy-lifecycle-shutdown-drain-listeners"
	AnnotationSidecarProxyLifecycleShutdownGracePeriodSeconds   = "consul.hashicorp.com/sidecar-proxy-lifecycle-shutdown-grace-period-seconds"
	AnnotationSidecarProxyLifecycleStartupGracePeriodSeconds    = "consul.hashicorp.com/sidecar-proxy-lifecycle-startup-grace-period-seconds"
	AnnotationSidecarProxyLifecycleGracefulPort                 = "consul.hashicorp.com/sidecar-proxy-lifecycle-graceful-port"
	AnnotationSidecarProxyLifecycleGracefulShutdownPath         = "consul.hashicorp.com/sidecar-proxy-lifecycle-graceful-shutdown-path"
	AnnotationSidecarProxyLifecycleGracefulStartupPath          = "consul.hashicorp.com/sidecar-proxy-lifecycle-graceful-startup-path"

	// annotations for sidecar volumes.
	AnnotationConsulSidecarUserVolume      = "consul.hashicorp.com/consul-sidecar-user-volume"
	AnnotationConsulSidecarUserVolumeMount = "consul.hashicorp.com/consul-sidecar-user-volume-mount"

	// annotations for sidecar concurrency.
	AnnotationEnvoyProxyConcurrency = "consul.hashicorp.com/consul-envoy-proxy-concurrency"

	// annotations for metrics to configure where Prometheus scrapes
	// metrics from, whether to run a merged metrics endpoint on the consul
	// sidecar, and configure the connect service metrics.
	AnnotationEnableMetrics        = "consul.hashicorp.com/enable-metrics"
	AnnotationEnableMetricsMerging = "consul.hashicorp.com/enable-metrics-merging"
	AnnotationMergedMetricsPort    = "consul.hashicorp.com/merged-metrics-port"
	AnnotationPrometheusScrapePort = "consul.hashicorp.com/prometheus-scrape-port"
	AnnotationPrometheusScrapePath = "consul.hashicorp.com/prometheus-scrape-path"
	AnnotationServiceMetricsPort   = "consul.hashicorp.com/service-metrics-port"
	AnnotationServiceMetricsPath   = "consul.hashicorp.com/service-metrics-path"

	// AnnotationServiceMetricsEndpoints allows a single container to expose
	// metrics on more than one port. It is a comma-separated list of
	// "port:path" pairs, where port may be a port number or the name of a
	// container port, and the ":path" suffix is optional and defaults to
	// /metrics. For example:
	//
	//	consul.hashicorp.com/service-metrics-endpoints: "8080:/metrics,admin:/admin/metrics,9090"
	//
	// When set, this annotation takes precedence over service-metrics-port and
	// service-metrics-path.
	AnnotationServiceMetricsEndpoints = "consul.hashicorp.com/service-metrics-endpoints"

	// annotations for configuring TLS for Prometheus.
	AnnotationPrometheusCAFile   = "consul.hashicorp.com/prometheus-ca-file"
	AnnotationPrometheusCAPath   = "consul.hashicorp.com/prometheus-ca-path"
	AnnotationPrometheusCertFile = "consul.hashicorp.com/prometheus-cert-file"
	AnnotationPrometheusKeyFile  = "consul.hashicorp.com/prometheus-key-file"

	// AnnotationEnvoyExtraArgs is a space-separated list of arguments to be passed to the
	// envoy binary. See list of args here: https://www.envoyproxy.io/docs/envoy/latest/operations/cli
	// e.g. consul.hashicorp.com/envoy-extra-args: "--log-level debug --disable-hot-restart"
	// The arguments passed in via this annotation will take precendence over arguments
	// passed via the -envoy-extra-args flag.
	AnnotationEnvoyExtraArgs = "consul.hashicorp.com/envoy-extra-args"

	// AnnotationConsulNamespace is the Consul namespace the service is registered into.
	AnnotationConsulNamespace = "consul.hashicorp.com/consul-namespace"

	// KeyConsulDNS enables or disables Consul DNS for a given pod. It can also be set as a label
	// on a namespace to define the default behaviour for connect-injected pods which do not otherwise override this setting
	// with their own annotation.
	// This annotation/label takes a boolean value (true/false).
	KeyConsulDNS = "consul.hashicorp.com/consul-dns"

	// KeyTransparentProxy enables or disables transparent proxy for a given pod. It can also be set as a label
	// on a namespace to define the default behaviour for connect-injected pods which do not otherwise override this setting
	// with their own annotation.
	// This annotation/label takes a boolean value (true/false).
	KeyTransparentProxy = "consul.hashicorp.com/transparent-proxy"

	// AnnotationTProxyExcludeInboundPorts is a comma-separated list of inbound ports to exclude from traffic redirection.
	AnnotationTProxyExcludeInboundPorts = "consul.hashicorp.com/transparent-proxy-exclude-inbound-ports"

	// AnnotationTProxyExcludeOutboundPorts is a comma-separated list of outbound ports to exclude from traffic redirection.
	AnnotationTProxyExcludeOutboundPorts = "consul.hashicorp.com/transparent-proxy-exclude-outbound-ports"

	// AnnotationTProxyExcludeOutboundCIDRs is a comma-separated list of outbound CIDRs to exclude from traffic redirection.
	AnnotationTProxyExcludeOutboundCIDRs = "consul.hashicorp.com/transparent-proxy-exclude-outbound-cidrs"

	// AnnotationTProxyExcludeUIDs is a comma-separated list of additional user IDs to exclude from traffic redirection.
	AnnotationTProxyExcludeUIDs = "consul.hashicorp.com/transparent-proxy-exclude-uids"

	// AnnotationTransparentProxyOverwriteProbes controls whether the Kubernetes probes should be overwritten
	// to point to the Envoy proxy when running in Transparent Proxy mode.
	AnnotationTransparentProxyOverwriteProbes = "consul.hashicorp.com/transparent-proxy-overwrite-probes"

	// AnnotationRedirectTraffic stores nftables.Config information so that the CNI plugin can use it to apply
	// nft traffic redirection rules.
	AnnotationRedirectTraffic = "consul.hashicorp.com/redirect-traffic-config"

	// AnnotationDualStack stores if pod need to run in dualstack mode.
	AnnotationDualStack = "consul.hashicorp.com/dual-stack"

	// KeyResidentMesh enables or disables the resident mesh (node-level proxy, no sidecar) for a pod.
	// It can also be set as a label on a namespace to define the default for all pods in that
	// namespace. The pod annotation takes precedence over the namespace label.
	KeyResidentMesh = "consul.hashicorp.com/resident-mesh"

	// LabelResidentMeshEnabled is the value of the KeyResidentMesh pod label set by the webhook on
	// pods enrolled in the resident mesh. The node proxy selects pods by this label.
	LabelResidentMeshEnabled = "enabled"

	// KeyResidentMeshStatus is set to "waiting" by the webhook on pods enrolled in the resident mesh
	// and set to "complete" by the CNI plugin once traffic redirection is applied.
	KeyResidentMeshStatus = "consul.hashicorp.com/resident-mesh-status"

	// AnnotationResidentRedirectConfig stores the resident traffic redirection configuration used by
	// the CNI plugin.
	AnnotationResidentRedirectConfig = "consul.hashicorp.com/resident-redirect-config"

	// AnnotationResidentNetNS is written by the CNI plugin with the pod network namespace path.
	AnnotationResidentNetNS = "consul.hashicorp.com/resident-netns"

	// ResidentMeshStatusWaiting and ResidentMeshStatusComplete are the values of KeyResidentMeshStatus.
	ResidentMeshStatusWaiting  = "waiting"
	ResidentMeshStatusComplete = "complete"

	// LabelResidentMeshName is set by the ResidentMesh controller on every node-proxy pod it manages,
	// with the name of the owning ResidentMesh as its value.
	LabelResidentMeshName = "consul.hashicorp.com/resident-mesh-name"

	// LabelResidentMeshSlot is the replica slot ("0".."N-1") of a ResidentMesh node-proxy pod.
	LabelResidentMeshSlot = "consul.hashicorp.com/resident-mesh-slot"

	// LabelResidentMeshNodeHash is a hash of the node name of a ResidentMesh node-proxy
	// pod, as 8 lowercase hex characters.
	LabelResidentMeshNodeHash = "consul.hashicorp.com/resident-mesh-node-hash"

	// LabelResidentMeshRevision is the template revision hash of a ResidentMesh node-proxy pod.
	LabelResidentMeshRevision = "consul.hashicorp.com/resident-mesh-revision"

	// AnnotationResidentMeshNode is the name of the node a ResidentMesh node-proxy pod is pinned to.
	AnnotationResidentMeshNode = "consul.hashicorp.com/resident-mesh-node"

	// EnvResidentMeshSlot passes the replica slot to the node-proxy container.
	EnvResidentMeshSlot = "RESIDENT_MESH_SLOT"
	// EnvResidentMeshDrainDelay passes the pre-drain delay to the node-proxy container.
	EnvResidentMeshDrainDelay = "RESIDENT_MESH_DRAIN_DELAY"
	// EnvResidentMeshUpstreamResilience passes the JSON of spec.upstreamResilience to the
	// node-proxy container (consul-resident-dataplane -upstream-resilience).
	EnvResidentMeshUpstreamResilience = "RESIDENT_MESH_UPSTREAM_RESILIENCE"
	// FlagUpstreamResilience is the consul-resident-dataplane flag that would override
	// EnvResidentMeshUpstreamResilience; templates must not set it.
	FlagUpstreamResilience = "upstream-resilience"

	// AnnotationOriginalPod is the value of the pod before being overwritten by the consul
	// webhook/meshWebhook.
	AnnotationOriginalPod = "consul.hashicorp.com/original-pod"

	// AnnotationPeeringVersion is the version of the peering resource and can be utilized
	// to explicitly perform the peering operation again.
	AnnotationPeeringVersion = "consul.hashicorp.com/peering-version"

	// LegacyAnnotationConsulK8sVersion is the current version of this binary.
	// TODO: remove this annotation in a future release.
	LegacyAnnotationConsulK8sVersion = "consul.hashicorp.com/connect-k8s-version"

	// AnnotationConsulK8sVersion is the current version of this binary.
	AnnotationConsulK8sVersion = "consul.hashicorp.com/consul-k8s-version"

	// LabelServiceIgnore is a label that can be added to a service to prevent it from being
	// registered with Consul.
	LabelServiceIgnore = "consul.hashicorp.com/service-ignore"

	// LabelPeeringToken is a label that can be added to a secret to allow it to be watched
	// by the peering controllers.
	LabelPeeringToken = "consul.hashicorp.com/peering-token"

	// LabelTelemetryCollector is a label signaling the pod is associated with the deployment of a Consul Telemetry
	// Collector. If this is set, during connect-inject, the endpoints-controller ensures the deployed Namespace exists in Consul and create it if it does not.
	// This is only meant to be used by Deployment/consul-telemetry-collector.
	LabelTelemetryCollector = "consul.hashicorp.com/telemetry-collector"

	// AnnotationAIRole is the key of the annotation that identifies the AI role of a pod.
	// When set to "mcp-server", the webhook injects the MCP server sidecar container.
	AnnotationAIRole = "consul.hashicorp.com/ai-role"

	// AnnotationAIAgentConfig selects the AgentConfig resource used for pod defaults.
	// The resource is resolved in the pod's namespace.
	AnnotationAIAgentConfig = "consul.hashicorp.com/ai-agent-config"

	// AnnotationAIMCPServerPort overrides the MCP interceptor port for a specific pod.
	// Falls back to McpServerConfig CRD defaults when not set.
	AnnotationAIMCPServerPort = "consul.hashicorp.com/ai-mcp-server-interceptor-port"

	// AnnotationAIMCPServerTransport overrides the MCP wire transport for a specific pod.
	// Falls back to McpServerConfig CRD defaults when not set.
	AnnotationAIMCPServerTransport = "consul.hashicorp.com/ai-mcp-server-transport"

	// AnnotationAIMCPServerPath overrides the MCP HTTP path for a specific pod.
	// Falls back to McpServerConfig CRD defaults when not set.
	AnnotationAIMCPServerPath = "consul.hashicorp.com/ai-mcp-server-path"

	// AnnotationAIMCPServerProtocolVersion overrides the MCP protocol version for a specific pod.
	// Falls back to McpServerConfig CRD defaults when not set.
	AnnotationAIMCPServerProtocolVersion = "consul.hashicorp.com/ai-mcp-server-protocol-version"

	// AnnotationAIAgentInterceptorPort overrides the agent interceptor port for a specific pod.
	// Falls back to AgentConfig CRD defaults when not set.
	AnnotationAIAgentInterceptorPort = "consul.hashicorp.com/ai-agent-interceptor-port"

	// AnnotationAIAgentMCPPort overrides the agent MCP connectivity port for a specific pod.
	// Falls back to AgentConfig CRD defaults when not set.
	AnnotationAIAgentMCPPort = "consul.hashicorp.com/ai-agent-mcp-port"

	// AnnotationAIAgentHITLPort overrides the HITL approval server port for a specific pod.
	// Falls back to AgentConfig CRD defaults when not set.
	AnnotationAIAgentHITLPort = "consul.hashicorp.com/ai-agent-hitl-port"

	// AnnotationAIAgentHITLApprovalTimeout overrides the HITL approval timeout for a specific pod.
	// Falls back to AgentConfig CRD defaults when not set.
	AnnotationAIAgentHITLApprovalTimeout = "consul.hashicorp.com/ai-agent-hitl-approval-timeout"

	// AnnotationAIAgentAddr switches consul-mcp-sc's MCP listener from the UDS to
	// TCP. Use :port or a loopback host:port; only the port is used, and it must
	// match the resolved AI agent interceptor port. The listener always binds
	// 127.0.0.1 (--mcp-addr on consul-mcp-sc).
	// Only useful in local development or environments where a shared UDS volume is unavailable.
	// e.g. consul.hashicorp.com/ai-agent-addr: ":21101".
	AnnotationAIAgentAddr = "consul.hashicorp.com/ai-agent-addr"

	// AnnotationAIAgentChildBinary sets the path to a child binary supervised by consul-mcp-gateway.
	// When set, the mcp-gateway container launches this binary alongside the ext_proc server
	// with a shared lifecycle. Maps to the --child flag on consul-mcp-gateway.
	// e.g. consul.hashicorp.com/ai-agent-child-binary: "/app/consul-ai-agent".
	AnnotationAIAgentChildBinary = "consul.hashicorp.com/ai-agent-child-binary"

	// AnnotationAIAgentChildArgs passes space-separated arguments to the child binary.
	// Only used when AnnotationAIAgentChildBinary is also set.
	// Maps to the --child-args flag on consul-mcp-gateway.
	// e.g. consul.hashicorp.com/ai-agent-child-args: "--port=8080 --log-level=debug".
	AnnotationAIAgentChildArgs = "consul.hashicorp.com/ai-agent-child-args"

	// AnnotationAIInferenceModelProtocol sets the wire protocol for an inference-model
	// service registration. Valid values: openai | anthropic | passthrough.
	// Stamped on the Consul service's AI.InferenceModel.Protocol field.
	// e.g. consul.hashicorp.com/ai-inference-model-protocol: "openai".
	AnnotationAIInferenceModelProtocol = "consul.hashicorp.com/ai-inference-model-protocol"

	// AnnotationAIInferenceModelPath sets the base URL path for an inference-model
	// service registration (e.g. "/v1"). Stamped on AI.InferenceModel.Path.
	// e.g. consul.hashicorp.com/ai-inference-model-path: "/v1".
	AnnotationAIInferenceModelPath = "consul.hashicorp.com/ai-inference-model-path"

	// Injected is used as the annotation value for keyInjectStatus and annotationInjected.
	Injected = "injected"

	// Enabled is used as the annotation value for keyTransparentProxyStatus.
	Enabled = "enabled"

	// ManagedByValue is the value for keyManagedBy.
	//TODO(zalimeni) rename this to ManagedByLegacyEndpointsValue.
	ManagedByValue = "consul-k8s-endpoints-controller"

	AnnotationEnableConsulDataplaneAsSidecar       = "consul.hashicorp.com/enable-consul-dataplane-as-sidecar"
	AnnotationSidecarInitialProbeCheckDelaySeconds = "consul.hashicorp.com/sidecar-initial-probe-check-delay-seconds"
	AnnotationSidecarProbePeriodSeconds            = "consul.hashicorp.com/sidecar-probe-period-seconds"
	AnnotationSidecarProbeFailureThreshold         = "consul.hashicorp.com/sidecar-probe-failure-threshold"
	AnnotationSidecarProbeCheckTimeoutSeconds      = "consul.hashicorp.com/sidecar-probe-check-timeout-seconds"

	// annotations for sidecar access volumes.
	AnnotationConsulSidecarAccessLogEnabled = "consul.hashicorp.com/consul-sidecar-access-log-enabled"
	AnnotationConsulSidecarAccessLogPath    = "consul.hashicorp.com/consul-sidecar-access-log-path"
)

// Annotations used by Prometheus.
const (
	AnnotationPrometheusScrape = "prometheus.io/scrape"
	AnnotationPrometheusPath   = "prometheus.io/path"
	AnnotationPrometheusPort   = "prometheus.io/port"
)

// Annotations used by OpenShift.
const (
	AnnotationOpenShiftGroups   = "openshift.io/sa.scc.supplemental-groups"
	AnnotationOpenShiftUIDRange = "openshift.io/sa.scc.uid-range"
)
