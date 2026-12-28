// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package common

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/hashicorp/consul/api"

	"github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
	"github.com/hashicorp/consul-k8s/control-plane/namespaces"
)

// ResourceTranslator handles translating K8s resources into Consul config entries.
type ResourceTranslator struct {
	EnableConsulNamespaces bool
	ConsulDestNamespace    string
	EnableK8sMirroring     bool
	MirroringPrefix        string
	ConsulPartition        string
	Datacenter             string
	// Logger is used to warn about annotation values that are ignored because
	// they are malformed or out of range. The zero value is safe to use and
	// discards all output.
	Logger logr.Logger
}

func (t ResourceTranslator) NonNormalizedConfigEntryReference(kind string, id types.NamespacedName) api.ResourceReference {
	return api.ResourceReference{
		Kind:      kind,
		Name:      id.Name,
		Namespace: t.Namespace(id.Namespace),
		Partition: t.ConsulPartition,
	}
}

func (t ResourceTranslator) ConfigEntryReference(kind string, id types.NamespacedName) api.ResourceReference {
	return NormalizeMeta(t.NonNormalizedConfigEntryReference(kind, id))
}

func (t ResourceTranslator) NormalizedResourceReference(kind, namespace string, ref api.ResourceReference) api.ResourceReference {
	return NormalizeMeta(api.ResourceReference{
		Kind:        kind,
		Name:        ref.Name,
		SectionName: ref.SectionName,
		Namespace:   t.Namespace(namespace),
		Partition:   t.ConsulPartition,
	})
}

func (t ResourceTranslator) Namespace(namespace string) string {
	return namespaces.ConsulNamespace(namespace, t.EnableConsulNamespaces, t.ConsulDestNamespace, t.EnableK8sMirroring, t.MirroringPrefix)
}

// ToAPIGateway translates a kuberenetes API gateway into a Consul APIGateway Config Entry.
func (t ResourceTranslator) ToAPIGateway(gateway gwv1.Gateway, resources *ResourceMap, gwcc *v1alpha1.GatewayClassConfig) *api.APIGatewayConfigEntry {
	namespace := t.Namespace(gateway.Namespace)

	listeners := ConvertSliceFuncIf(gateway.Spec.Listeners, func(listener gwv1.Listener) (api.APIGatewayListener, bool) {
		return t.toAPIGatewayListener(gateway, listener, resources, gwcc)
	})

	return &api.APIGatewayConfigEntry{
		Kind:      api.APIGateway,
		Name:      gateway.Name,
		Namespace: namespace,
		Partition: t.ConsulPartition,
		Meta: t.addDatacenterToMeta(map[string]string{
			constants.MetaKeyKubeNS:   gateway.Namespace,
			constants.MetaKeyKubeName: gateway.Name,
		}),
		Listeners:   listeners,
		TLS:         gatewayTLS(gateway.Annotations),
		FrontendTLS: t.frontendTLS(gateway, resources, gwcc),
		Defaults:    t.translateGatewayDefaults(gateway),
		ExtAuthz:    gatewayExtAuthz(gateway.Annotations),
	}
}

func (t ResourceTranslator) frontendTLS(gateway gwv1.Gateway, resources *ResourceMap, gwcc *v1alpha1.GatewayClassConfig) *api.APIGatewayFrontendTLSConfig {
	if gateway.Spec.TLS == nil || gateway.Spec.TLS.Frontend == nil {
		return nil
	}

	translate := func(validation *gwv1.FrontendTLSValidation) *api.APIGatewayFrontendTLSValidation {
		if validation == nil {
			return nil
		}
		// An unresolved configured policy must never become an absent policy.
		deny := &api.APIGatewayFrontendTLSValidation{Mode: api.APIGatewayFrontendValidationDenyAll}
		mode := FrontendValidationMode(validation)
		if (mode != gwv1.AllowValidOnly && mode != gwv1.AllowInsecureFallback) || len(validation.CACertificateRefs) != 1 {
			return deny
		}
		ref := validation.CACertificateRefs[0]
		if ValidateFrontendCAReference(ref) != nil || !resources.GatewayCanReferenceConfigMap(gateway, ref) {
			return deny
		}
		key := IndexedNamespacedNameWithDefault(ref.Name, ref.Namespace, gateway.Namespace)
		configMap := resources.FrontendCA(key)
		if configMap == nil {
			return deny
		}
		if _, err := ParseFrontendCABundle(*configMap, time.Now()); err != nil {
			return deny
		}
		return &api.APIGatewayFrontendTLSValidation{
			Mode: api.APIGatewayFrontendValidationMode(mode),
			CACertificateRefs: []api.ResourceReference{t.NonNormalizedConfigEntryReference(
				api.FileSystemCertificate,
				types.NamespacedName{
					Namespace: gateway.Namespace,
					Name:      FrontendCAResourceName(client.ObjectKeyFromObject(&gateway), key),
				},
			)},
		}
	}

	config := &api.APIGatewayFrontendTLSConfig{
		Default: translate(gateway.Spec.TLS.Frontend.Default.Validation),
	}
	portMapping := int32(0)
	if gwcc != nil {
		portMapping = gwcc.Spec.MapPrivilegedContainerPorts
	}
	for _, override := range gateway.Spec.TLS.Frontend.PerPort {
		config.PerPort = append(config.PerPort, api.APIGatewayFrontendTLSPortConfig{
			Port:       ToContainerPort(override.Port, portMapping),
			Validation: translate(override.TLS.Validation),
		})
	}
	return config
}

// gatewayTLS translates the gateway-wide tls-enabled annotation into the Consul
// APIGateway gateway-level TLS configuration. When the annotation is set to
// "true" it returns a config with Enabled=true, opting the gateway into
// zero-touch, Connect-leaf TLS termination. Otherwise it returns the zero value
// (Enabled=false), which preserves the prior per-listener-only behavior.
func gatewayTLS(annotations map[string]string) api.GatewayTLSConfig {
	if annotations[AnnotationTLSEnabled] == TLSEnabledValue {
		return api.GatewayTLSConfig{Enabled: true}
	}
	return api.GatewayTLSConfig{}
}

// gatewayExtAuthz translates the gateway-wide ext_authz annotation into the
// Consul APIGateway ExtAuthz toggle. When the annotation is absent (or any
// unrecognized value) it returns nil, which Consul treats as "enabled by
// default".
func gatewayExtAuthz(annotations map[string]string) *api.APIGatewayExtAuthz {
	switch annotations[AnnotationExtAuthz] {
	case ExtAuthzDisabledValue:
		return &api.APIGatewayExtAuthz{Enabled: false}
	case ExtAuthzEnabledValue:
		return &api.APIGatewayExtAuthz{Enabled: true}
	default:
		return nil
	}
}

// routeExtAuthzFromAnnotations translates the per-route ext_authz annotation
// into the Consul http-route ExtAuthz filter. Returns nil when the annotation
// is absent or unrecognized.
func routeExtAuthzFromAnnotations(annotations map[string]string) *api.HTTPRouteExtAuthzFilter {
	switch annotations[AnnotationExtAuthz] {
	case ExtAuthzEnabledValue:
		return &api.HTTPRouteExtAuthzFilter{Enabled: true}
	case ExtAuthzDisabledValue:
		return &api.HTTPRouteExtAuthzFilter{Enabled: false}
	default:
		return nil
	}
}

// Gateway annotations that configure the gateway-wide upstream limit defaults
// (api-gateway Defaults *UpstreamLimits). Any unset annotation leaves the
// corresponding field nil so Envoy falls back to its own default. Annotations
// are not covered by CRD schema validation, so values are range-checked here
// and invalid values are ignored rather than propagated to Consul.
const (
	annotationDefaultMaxConnections        = "api-gateway.consul.hashicorp.com/default-max-connections"
	annotationDefaultMaxPendingRequests    = "api-gateway.consul.hashicorp.com/default-max-pending-requests"
	annotationDefaultMaxConcurrentRequests = "api-gateway.consul.hashicorp.com/default-max-concurrent-requests"

	annotationDefaultPHCInterval              = "api-gateway.consul.hashicorp.com/default-passive-health-check-interval"
	annotationDefaultPHCMaxFailures           = "api-gateway.consul.hashicorp.com/default-passive-health-check-max-failures"
	annotationDefaultPHCEnforcingConsecutive5 = "api-gateway.consul.hashicorp.com/default-passive-health-check-enforcing-consecutive-5xx"
	annotationDefaultPHCMaxEjectionPercent    = "api-gateway.consul.hashicorp.com/default-passive-health-check-max-ejection-percent"
	annotationDefaultPHCBaseEjectionTime      = "api-gateway.consul.hashicorp.com/default-passive-health-check-base-ejection-time"
)

// translateGatewayDefaults reads the gateway-wide upstream limit defaults from
// annotations on the Gateway resource and returns them as an api.UpstreamLimits.
// It returns nil when no relevant annotation is set.
func (t ResourceTranslator) translateGatewayDefaults(gateway gwv1.Gateway) *api.UpstreamLimits {
	annotations := gateway.Annotations
	if len(annotations) == 0 {
		return nil
	}

	limits := &api.UpstreamLimits{}
	set := false

	if n, ok := t.parseNonNegativeInt(annotations, annotationDefaultMaxConnections); ok {
		limits.MaxConnections = &n
		set = true
	}
	if n, ok := t.parseNonNegativeInt(annotations, annotationDefaultMaxPendingRequests); ok {
		limits.MaxPendingRequests = &n
		set = true
	}
	if n, ok := t.parseNonNegativeInt(annotations, annotationDefaultMaxConcurrentRequests); ok {
		limits.MaxConcurrentRequests = &n
		set = true
	}

	if phc := t.translateGatewayDefaultPassiveHealthCheck(annotations); phc != nil {
		limits.PassiveHealthCheck = phc
		set = true
	}

	if !set {
		return nil
	}
	return limits
}

func (t ResourceTranslator) translateGatewayDefaultPassiveHealthCheck(annotations map[string]string) *api.PassiveHealthCheck {
	phc := &api.PassiveHealthCheck{}
	set := false

	if d, ok := t.parseNonNegativeDuration(annotations, annotationDefaultPHCInterval); ok {
		phc.Interval = d
		set = true
	}
	if n, ok := t.parseUint32(annotations, annotationDefaultPHCMaxFailures, maxUint32); ok {
		phc.MaxFailures = n
		set = true
	}
	if n, ok := t.parseUint32(annotations, annotationDefaultPHCEnforcingConsecutive5, maxPercent); ok {
		phc.EnforcingConsecutive5xx = &n
		set = true
	}
	if n, ok := t.parseUint32(annotations, annotationDefaultPHCMaxEjectionPercent, maxPercent); ok {
		phc.MaxEjectionPercent = &n
		set = true
	}
	if d, ok := t.parseNonNegativeDuration(annotations, annotationDefaultPHCBaseEjectionTime); ok {
		phc.BaseEjectionTime = &d
		set = true
	}

	if !set {
		return nil
	}
	return phc
}

const (
	maxPercent = uint64(100)
	maxUint32  = uint64(^uint32(0))
)

// rejectAnnotation warns that an annotation value was ignored. Ignoring rather
// than failing the reconcile keeps a typo in an optional tuning annotation from
// tearing down an otherwise healthy gateway, but the operator still gets a
// signal in the controller logs instead of silently getting Envoy's defaults.
func (t ResourceTranslator) rejectAnnotation(key, value, reason string) {
	t.Logger.Info("ignoring invalid api-gateway annotation value",
		"annotation", key, "value", value, "reason", reason)
}

// parseNonNegativeInt reads an integer annotation. Values that are missing,
// unparseable or negative are ignored so that an operator typo cannot push an
// invalid config entry to Consul (Envoy rejects negative circuit-breaker
// thresholds). The corresponding field is then left unset and Envoy's own
// default applies.
func (t ResourceTranslator) parseNonNegativeInt(annotations map[string]string, key string) (int, bool) {
	v, ok := annotations[key]
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		t.rejectAnnotation(key, v, "value must be an integer")
		return 0, false
	}
	if n < 0 {
		t.rejectAnnotation(key, v, "value must not be negative")
		return 0, false
	}
	return n, true
}

// parseUint32 reads an unsigned integer annotation, ignoring values that are
// unparseable, negative or greater than max.
func (t ResourceTranslator) parseUint32(annotations map[string]string, key string, max uint64) (uint32, bool) {
	v, ok := annotations[key]
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(v, 10, 32)
	if err != nil {
		t.rejectAnnotation(key, v, fmt.Sprintf("value must be an integer between 0 and %d", max))
		return 0, false
	}
	if n > max {
		t.rejectAnnotation(key, v, fmt.Sprintf("value must not be greater than %d", max))
		return 0, false
	}
	return uint32(n), true
}

// parseNonNegativeDuration reads a duration annotation, ignoring values that are
// unparseable or negative.
func (t ResourceTranslator) parseNonNegativeDuration(annotations map[string]string, key string) (time.Duration, bool) {
	v, ok := annotations[key]
	if !ok {
		return 0, false
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		t.rejectAnnotation(key, v, "value must be a duration such as \"10s\"")
		return 0, false
	}
	if d < 0 {
		t.rejectAnnotation(key, v, "duration must not be negative")
		return 0, false
	}
	return d, true
}

// toConsulUpstreamLimits converts a RouteUpstreamLimitsFilter spec into the
// Consul api.UpstreamLimits used on a route service's Limits.
func toConsulUpstreamLimits(spec v1alpha1.RouteUpstreamLimitsFilterSpec) *api.UpstreamLimits {
	limits := &api.UpstreamLimits{
		MaxConnections:        spec.MaxConnections,
		MaxPendingRequests:    spec.MaxPendingRequests,
		MaxConcurrentRequests: spec.MaxConcurrentRequests,
		PassiveHealthCheck:    toConsulPassiveHealthCheck(spec.PassiveHealthCheck),
	}
	return limits
}

func toConsulPassiveHealthCheck(phc *v1alpha1.PassiveHealthCheck) *api.PassiveHealthCheck {
	if phc == nil {
		return nil
	}
	out := &api.PassiveHealthCheck{
		Interval:                phc.Interval.Duration,
		MaxFailures:             phc.MaxFailures,
		EnforcingConsecutive5xx: phc.EnforcingConsecutive5xx,
		MaxEjectionPercent:      phc.MaxEjectionPercent,
	}
	if phc.BaseEjectionTime != nil {
		d := phc.BaseEjectionTime.Duration
		out.BaseEjectionTime = &d
	}
	return out
}

// listenerProtocolMap maps Kubernetes Gateway API listener protocol values to
// the corresponding Consul api-gateway listener protocol strings.
var listenerProtocolMap = map[string]string{
	"https": "http",
	"http":  "http",
	"tcp":   "tcp",
	// http2 and grpc are not standard Gateway API protocol types; they are
	// selected via the ListenerProtocol annotation (see resolveListenerProtocol).
}

// validConsulListenerProtocols is the set of values accepted by Consul's
// APIGatewayListenerProtocol. Used to validate annotation-supplied overrides.
var validConsulListenerProtocols = map[string]bool{
	"http":  true,
	"http2": true,
	"grpc":  true,
	"tcp":   true,
}

// resolveListenerProtocol returns the Consul listener protocol for the given
// listener section. If the Gateway carries the per-section annotation
// "api-gateway.consul.hashicorp.com/listener-<sectionName>-protocol" with a
// valid value, that value takes precedence over the protocol derived from the
// Kubernetes listener.Protocol field.
func resolveListenerProtocol(gateway gwv1.Gateway, listener gwv1.Listener) string {
	annotationKey := ListenerProtocolAnnotationPrefix + string(listener.Name) + ListenerProtocolAnnotationSuffix
	if override, ok := gateway.Annotations[annotationKey]; ok {
		if validConsulListenerProtocols[strings.ToLower(override)] {
			return strings.ToLower(override)
		}
	}
	return listenerProtocolMap[strings.ToLower(string(listener.Protocol))]
}

func (t ResourceTranslator) toAPIGatewayListener(gateway gwv1.Gateway, listener gwv1.Listener, resources *ResourceMap, gwcc *v1alpha1.GatewayClassConfig) (api.APIGatewayListener, bool) {
	namespace := gateway.Namespace

	var certificates []api.ResourceReference
	var cipherSuites []string
	var maxVersion, minVersion string
	var sdsConfig *api.GatewayTLSSDSConfig

	if listener.TLS != nil {
		effectiveSDS := ResolveListenerTLSSDSConfig(gateway, listener, resources)
		sdsConfig = effectiveSDS.Config

		cipherSuitesVal := string(listener.TLS.Options[TLSCipherSuitesAnnotationKey])
		if cipherSuitesVal != "" {
			cipherSuites = strings.Split(cipherSuitesVal, ",")
		}
		maxVersion = string(listener.TLS.Options[TLSMaxVersionAnnotationKey])
		minVersion = string(listener.TLS.Options[TLSMinVersionAnnotationKey])

		for _, ref := range listener.TLS.CertificateRefs {
			if !resources.GatewayCanReferenceSecret(gateway, ref) {
				return api.APIGatewayListener{}, false
			}

			if !NilOrEqual(ref.Group, "") || !NilOrEqual(ref.Kind, "Secret") {
				// only translate the valid types we support
				continue
			}

			ref := IndexedNamespacedNameWithDefault(ref.Name, ref.Namespace, namespace)
			if resources.Certificate(ref) != nil {
				certificates = append(certificates, t.NonNormalizedConfigEntryReference(api.FileSystemCertificate, ref))
			}
		}
	}

	// Grab policy if it exists.
	gatewayPolicyCrd, _ := resources.GetPolicyForGatewayListener(gateway, listener)
	defaultPolicy, overridePolicy := t.translateGatewayPolicy(gatewayPolicyCrd)

	portMapping := int32(0)
	if gwcc != nil {
		portMapping = gwcc.Spec.MapPrivilegedContainerPorts
	}

	return api.APIGatewayListener{
		Name:     string(listener.Name),
		Hostname: DerefStringOr(listener.Hostname, ""),
		Port:     ToContainerPort(listener.Port, portMapping),
		Protocol: resolveListenerProtocol(gateway, listener),
		TLS: api.APIGatewayTLSConfiguration{
			Certificates: certificates,
			SDS:          sdsConfig,
			CipherSuites: cipherSuites,
			MaxVersion:   maxVersion,
			MinVersion:   minVersion,
		},
		Default:  defaultPolicy,
		Override: overridePolicy,
	}, true
}

func ToContainerPort(portNumber gwv1.PortNumber, mapPrivilegedContainerPorts int32) int {
	if portNumber >= 1024 {
		// We don't care about privileged port-mapping, this is a non-privileged port
		return int(portNumber)
	}

	return int(portNumber) + int(mapPrivilegedContainerPorts)
}

func (t ResourceTranslator) translateRouteRetryFilter(routeRetryFilter *v1alpha1.RouteRetryFilter) *api.RetryFilter {
	filter := &api.RetryFilter{
		RetryOn:            routeRetryFilter.Spec.RetryOn,
		RetryOnStatusCodes: routeRetryFilter.Spec.RetryOnStatusCodes,
	}

	if routeRetryFilter.Spec.NumRetries != nil {
		filter.NumRetries = *routeRetryFilter.Spec.NumRetries
	}

	if routeRetryFilter.Spec.RetryOnConnectFailure != nil {
		filter.RetryOnConnectFailure = *routeRetryFilter.Spec.RetryOnConnectFailure
	}

	return filter
}

func (t ResourceTranslator) translateRouteTimeoutFilter(routeTimeoutFilter *v1alpha1.RouteTimeoutFilter) *api.TimeoutFilter {
	return &api.TimeoutFilter{
		RequestTimeout: routeTimeoutFilter.Spec.RequestTimeout.Duration,
		IdleTimeout:    routeTimeoutFilter.Spec.IdleTimeout.Duration,
	}
}

func (t ResourceTranslator) translateRouteJWTFilter(routeJWTFilter *v1alpha1.RouteAuthFilter) *api.JWTFilter {
	if routeJWTFilter.Spec.JWT == nil {
		return nil
	}

	return &api.JWTFilter{
		Providers: ConvertSliceFunc(routeJWTFilter.Spec.JWT.Providers, t.translateJWTProvider),
	}
}

func (t ResourceTranslator) translateRouteExtProcFilter(routeExtProc *v1alpha1.RouteExtProc) api.ExtProcFilter {
	filter := api.ExtProcFilter{
		StatPrefix: routeExtProc.Spec.StatPrefix,
		Mode:       routeExtProc.Spec.Mode,
	}

	if o := routeExtProc.Spec.Overrides; o != nil {
		overrides := &api.ExtProcOverrides{
			// MessageTimeout:   o.MessageTimeout,
			// FailureModeAllow: o.FailureModeAllow,
		}
		if o.Processing != nil {
			overrides.Processing = &api.ExtProcProcessing{
				Request:  translateExtProcProcessingDirection(o.Processing.Request),
				Response: translateExtProcProcessingDirection(o.Processing.Response),
			}
		}
		filter.Overrides = overrides
	}

	return filter
}

func translateExtProcProcessingDirection(d *v1alpha1.RouteExtProcProcessingDirection) *api.ExtProcProcessingDirection {
	if d == nil {
		return nil
	}
	return &api.ExtProcProcessingDirection{
		HeadersMode:  d.HeadersMode,
		BodyMode:     d.BodyMode,
		TrailersMode: d.TrailersMode,
		MaxBodyBytes: d.MaxBodyBytes,
	}
}

// translateRouteExtAuthzFilter translates the ext_authz portion of a
// RouteAuthFilter into the Consul http-route ExtAuthz filter. Returns nil when
// the RouteAuthFilter does not configure ext_authz.
func (t ResourceTranslator) translateRouteExtAuthzFilter(routeAuthFilter *v1alpha1.RouteAuthFilter) *api.HTTPRouteExtAuthzFilter {
	if routeAuthFilter.Spec.ExtAuthz == nil {
		return nil
	}

	return &api.HTTPRouteExtAuthzFilter{
		Enabled: routeAuthFilter.Spec.ExtAuthz.Enabled,
	}
}

func (t ResourceTranslator) translateGatewayPolicy(policy *v1alpha1.GatewayPolicy) (*api.APIGatewayPolicy, *api.APIGatewayPolicy) {
	if policy == nil {
		return nil, nil
	}

	var defaultPolicy, overridePolicy *api.APIGatewayPolicy

	if policy.Spec.Default != nil {
		defaultPolicy = &api.APIGatewayPolicy{
			JWT: t.translateJWTRequirement(policy.Spec.Default.JWT),
		}
	}

	if policy.Spec.Override != nil {
		overridePolicy = &api.APIGatewayPolicy{
			JWT: t.translateJWTRequirement(policy.Spec.Override.JWT),
		}
	}
	return defaultPolicy, overridePolicy
}

func (t ResourceTranslator) translateJWTRequirement(crdRequirement *v1alpha1.GatewayJWTRequirement) *api.APIGatewayJWTRequirement {
	apiRequirement := api.APIGatewayJWTRequirement{}
	providers := ConvertSliceFunc(crdRequirement.Providers, t.translateJWTProvider)
	apiRequirement.Providers = providers
	return &apiRequirement
}

func (t ResourceTranslator) translateJWTProvider(crdProvider *v1alpha1.GatewayJWTProvider) *api.APIGatewayJWTProvider {
	if crdProvider == nil {
		return nil
	}

	apiProvider := api.APIGatewayJWTProvider{
		Name: crdProvider.Name,
	}
	claims := ConvertSliceFunc(crdProvider.VerifyClaims, t.translateVerifyClaims)
	apiProvider.VerifyClaims = claims

	return &apiProvider
}

func (t ResourceTranslator) translateVerifyClaims(crdClaims *v1alpha1.GatewayJWTClaimVerification) *api.APIGatewayJWTClaimVerification {
	if crdClaims == nil {
		return nil
	}
	verifyClaim := api.APIGatewayJWTClaimVerification{
		Path:  crdClaims.Path,
		Value: crdClaims.Value,
	}
	return &verifyClaim
}

func (t ResourceTranslator) ToHTTPRoute(route gwv1.HTTPRoute, resources *ResourceMap) *api.HTTPRouteConfigEntry {
	namespace := t.Namespace(route.Namespace)

	// We don't translate parent refs.

	hostnames := StringLikeSlice(route.Spec.Hostnames)
	rules := ConvertSliceFuncIf(
		route.Spec.Rules,
		func(rule gwv1.HTTPRouteRule) (api.HTTPRouteRule, bool) {
			return t.translateHTTPRouteRule(route, rule, resources)
		})

	configEntry := api.HTTPRouteConfigEntry{
		Kind:      api.HTTPRoute,
		Name:      route.Name,
		Namespace: namespace,
		Partition: t.ConsulPartition,
		Meta: t.addDatacenterToMeta(map[string]string{
			constants.MetaKeyKubeNS:   route.Namespace,
			constants.MetaKeyKubeName: route.Name,
		}),
		Hostnames: hostnames,
		Rules:     rules,
	}

	return &configEntry
}

func (t ResourceTranslator) translateHTTPRouteRule(route gwv1.HTTPRoute, rule gwv1.HTTPRouteRule, resources *ResourceMap) (api.HTTPRouteRule, bool) {
	services := ConvertSliceFuncIf(
		rule.BackendRefs,
		func(ref gwv1.HTTPBackendRef) (api.HTTPService, bool) {
			return t.translateHTTPBackendRef(route, ref, resources)
		})

	if len(services) == 0 {
		return api.HTTPRouteRule{}, false
	}

	// Build the set of header names to invert from a RouteHeaderMatchInvertFilter
	// ExtensionRef, if one is present in this rule's filters.
	invertedHeaders := t.invertedHeaderNamesForRule(rule.Filters, resources, route.Namespace)

	matches := ConvertSliceFunc(rule.Matches, func(m gwv1.HTTPRouteMatch) api.HTTPMatch {
		return t.translateHTTPMatchWithInvert(m, invertedHeaders)
	})
	filters, responseFilters, _ := t.translateHTTPFilters(rule.Filters, resources, route.Namespace, &route)

	// A per-rule ExtAuthz filter (from a RouteAuthFilter ExtensionRef) wins. When
	// no rule-level override is present, fall back to the route-wide ext_authz
	// annotation so it applies to every rule in the route.
	if filters.ExtAuthz == nil {
		filters.ExtAuthz = routeExtAuthzFromAnnotations(route.Annotations)
	}

	return api.HTTPRouteRule{
		Filters:         filters,
		Matches:         matches,
		ResponseFilters: responseFilters,
		Services:        services,
	}, true
}

func (t ResourceTranslator) translateHTTPBackendRef(route gwv1.HTTPRoute, ref gwv1.HTTPBackendRef, resources *ResourceMap) (api.HTTPService, bool) {
	id := types.NamespacedName{
		Name:      string(ref.Name),
		Namespace: DerefStringOr(ref.Namespace, route.Namespace),
	}

	isServiceRef := NilOrEqual(ref.Group, "") && NilOrEqual(ref.Kind, "Service")

	if isServiceRef && resources.HasService(id) && resources.HTTPRouteCanReferenceBackend(route, ref.BackendRef) {
		filters, responseFilters, tlsConfig := t.translateHTTPFilters(ref.Filters, resources, route.Namespace, &route)
		service := resources.Service(id)
		return api.HTTPService{
			Name:            service.Name,
			Namespace:       service.Namespace,
			Partition:       t.ConsulPartition,
			Filters:         filters,
			ResponseFilters: responseFilters,
			TLS:             tlsConfig,
			Weight:          DerefIntOr(ref.Weight, 1),
			Limits:          t.translateBackendRefLimits(ref.Filters, resources, route.Namespace),
		}, true
	}

	isMeshServiceRef := DerefEqual(ref.Group, v1alpha1.ConsulHashicorpGroup) && DerefEqual(ref.Kind, v1alpha1.MeshServiceKind)
	if isMeshServiceRef && resources.HasMeshService(id) && resources.HTTPRouteCanReferenceBackend(route, ref.BackendRef) {
		filters, responseFilters, tlsConfig := t.translateHTTPFilters(ref.Filters, resources, route.Namespace, &route)
		service := resources.MeshService(id)

		return api.HTTPService{
			Name:            service.Name,
			Namespace:       service.Namespace,
			Partition:       t.ConsulPartition,
			Filters:         filters,
			ResponseFilters: responseFilters,
			TLS:             tlsConfig,
			Weight:          DerefIntOr(ref.Weight, 1),
			Limits:          t.translateBackendRefLimits(ref.Filters, resources, route.Namespace),
		}, true
	}

	return api.HTTPService{}, false
}

// translateBackendRefLimits scans a backendRef's filters for a
// RouteUpstreamLimitsFilter extensionRef and, if present, returns the resolved
// per-service upstream limits. It returns nil when no such filter is referenced.
func (t ResourceTranslator) translateBackendRefLimits(filters []gwv1.HTTPRouteFilter, resources *ResourceMap, namespace string) *api.UpstreamLimits {
	for _, filter := range filters {
		if filter.Type != gwv1.HTTPRouteFilterExtensionRef || filter.ExtensionRef == nil {
			continue
		}
		if filter.ExtensionRef.Kind != v1alpha1.RouteUpstreamLimitsFilterKind {
			continue
		}
		crdFilter, exists := resources.GetExternalFilter(*filter.ExtensionRef, namespace)
		if !exists {
			continue
		}
		if limitsFilter, ok := crdFilter.(*v1alpha1.RouteUpstreamLimitsFilter); ok {
			return toConsulUpstreamLimits(limitsFilter.Spec)
		}
	}
	return nil
}

var headerMatchTypeTranslation = map[gwv1.HeaderMatchType]api.HTTPHeaderMatchType{
	gwv1.HeaderMatchExact:             api.HTTPHeaderMatchExact,
	gwv1.HeaderMatchRegularExpression: api.HTTPHeaderMatchRegularExpression,
}

var headerPathMatchTypeTranslation = map[gwv1.PathMatchType]api.HTTPPathMatchType{
	gwv1.PathMatchExact:             api.HTTPPathMatchExact,
	gwv1.PathMatchPathPrefix:        api.HTTPPathMatchPrefix,
	gwv1.PathMatchRegularExpression: api.HTTPPathMatchRegularExpression,
}

var queryMatchTypeTranslation = map[gwv1.QueryParamMatchType]api.HTTPQueryMatchType{
	gwv1.QueryParamMatchExact:             api.HTTPQueryMatchExact,
	gwv1.QueryParamMatchRegularExpression: api.HTTPQueryMatchRegularExpression,
}

// translateHTTPMatchWithInvert translates an HTTPRouteMatch into an api.HTTPMatch,
// honouring invertedHeaders: a set of lowercase header names whose Invert flag
// should be set to true in the translated output.
func (t ResourceTranslator) translateHTTPMatchWithInvert(match gwv1.HTTPRouteMatch, invertedHeaders map[string]struct{}) api.HTTPMatch {
	headers := ConvertSliceFunc(match.Headers, func(h gwv1.HTTPHeaderMatch) api.HTTPHeaderMatch {
		return t.translateHTTPHeaderMatchWithInvert(h, invertedHeaders)
	})
	queries := ConvertSliceFunc(match.QueryParams, t.translateHTTPQueryMatch)

	return api.HTTPMatch{
		Headers: headers,
		Query:   queries,
		Path:    DerefConvertFunc(match.Path, t.translateHTTPPathMatch),
		Method:  api.HTTPMatchMethod(DerefStringOr(match.Method, "")),
	}
}

func (t ResourceTranslator) translateHTTPPathMatch(match gwv1.HTTPPathMatch) api.HTTPPathMatch {
	return api.HTTPPathMatch{
		Match: DerefLookup(match.Type, headerPathMatchTypeTranslation),
		Value: DerefStringOr(match.Value, ""),
	}
}

// translateHTTPHeaderMatchWithInvert translates a single HTTPHeaderMatch,
// setting Invert=true when the header name (lowercased) appears in invertedHeaders.
func (t ResourceTranslator) translateHTTPHeaderMatchWithInvert(match gwv1.HTTPHeaderMatch, invertedHeaders map[string]struct{}) api.HTTPHeaderMatch {
	_, invert := invertedHeaders[strings.ToLower(string(match.Name))]
	return api.HTTPHeaderMatch{
		Name:   string(match.Name),
		Value:  match.Value,
		Match:  DerefLookup(match.Type, headerMatchTypeTranslation),
		Invert: invert,
	}
}

// invertedHeaderNamesForRule scans a rule's filters for a RouteHeaderMatchInvertFilter
// ExtensionRef and returns a lowercase set of the header names it declares.
// Returns nil when no such filter is present.
func (t ResourceTranslator) invertedHeaderNamesForRule(filters []gwv1.HTTPRouteFilter, resources *ResourceMap, namespace string) map[string]struct{} {
	for _, f := range filters {
		if f.Type != gwv1.HTTPRouteFilterExtensionRef || f.ExtensionRef == nil {
			continue
		}
		if string(f.ExtensionRef.Kind) != v1alpha1.RouteHeaderMatchInvertFilterKind {
			continue
		}
		obj, ok := resources.GetExternalFilter(*f.ExtensionRef, namespace)
		if !ok {
			continue
		}
		invertFilter, ok := obj.(*v1alpha1.RouteHeaderMatchInvertFilter)
		if !ok {
			continue
		}
		set := make(map[string]struct{}, len(invertFilter.Spec.HeaderNames))
		for _, name := range invertFilter.Spec.HeaderNames {
			set[strings.ToLower(name)] = struct{}{}
		}
		return set
	}
	return nil
}

func (t ResourceTranslator) translateHTTPQueryMatch(match gwv1.HTTPQueryParamMatch) api.HTTPQueryMatch {
	return api.HTTPQueryMatch{
		Name:  string(match.Name),
		Value: match.Value,
		Match: DerefLookup(match.Type, queryMatchTypeTranslation),
	}
}

func (t ResourceTranslator) translateHTTPFilters(filters []gwv1.HTTPRouteFilter, resourceMap *ResourceMap, namespace string, route *gwv1.HTTPRoute) (api.HTTPFilters, api.HTTPResponseFilters, *api.GatewayServiceTLSConfig) {
	var (
		urlRewrite            *api.URLRewrite
		retryFilter           *api.RetryFilter
		timeoutFilter         *api.TimeoutFilter
		requestHeaderFilters  = []api.HTTPHeaderFilter{}
		responseHeaderFilters = []api.HTTPHeaderFilter{}
		jwtFilter             *api.JWTFilter
		tlsConfig             *api.GatewayServiceTLSConfig
		extProcFilters        []api.ExtProcFilter
		extAuthzFilter        *api.HTTPRouteExtAuthzFilter
	)

	// Convert Gateway API filters to portions of the Consul request and response filters.
	// Multiple filters applying the same or conflicting operations are allowed but may
	// result in unexpected behavior.
	for _, filter := range filters {
		if filter.RequestHeaderModifier != nil {
			newFilter := api.HTTPHeaderFilter{}

			newFilter.Remove = append(newFilter.Remove, filter.RequestHeaderModifier.Remove...)

			if len(filter.RequestHeaderModifier.Add) > 0 {
				newFilter.Add = map[string]string{}
				for _, toAdd := range filter.RequestHeaderModifier.Add {
					newFilter.Add[string(toAdd.Name)] = toAdd.Value
				}
			}

			if len(filter.RequestHeaderModifier.Set) > 0 {
				newFilter.Set = map[string]string{}
				for _, toSet := range filter.RequestHeaderModifier.Set {
					newFilter.Set[string(toSet.Name)] = toSet.Value
				}
			}

			requestHeaderFilters = append(requestHeaderFilters, newFilter)
		}

		if filter.ResponseHeaderModifier != nil {
			newFilter := api.HTTPHeaderFilter{}

			newFilter.Remove = append(newFilter.Remove, filter.ResponseHeaderModifier.Remove...)

			if len(filter.ResponseHeaderModifier.Add) > 0 {
				newFilter.Add = map[string]string{}
				for _, toAdd := range filter.ResponseHeaderModifier.Add {
					newFilter.Add[string(toAdd.Name)] = toAdd.Value
				}
			}

			if len(filter.ResponseHeaderModifier.Set) > 0 {
				newFilter.Set = map[string]string{}
				for _, toSet := range filter.ResponseHeaderModifier.Set {
					newFilter.Set[string(toSet.Name)] = toSet.Value
				}
			}

			responseHeaderFilters = append(responseHeaderFilters, newFilter)
		}

		// we drop any path rewrites that are not prefix matches as we don't support those
		if filter.URLRewrite != nil &&
			filter.URLRewrite.Path != nil &&
			filter.URLRewrite.Path.Type == gwv1.PrefixMatchHTTPPathModifier {
			urlRewrite = &api.URLRewrite{Path: DerefStringOr(filter.URLRewrite.Path.ReplacePrefixMatch, "")}
		}

		if filter.ExtensionRef != nil {
			// get crd from resources map
			crdFilter, exists := resourceMap.GetExternalFilter(*filter.ExtensionRef, namespace)
			if !exists {
				// this should never be the case because we only translate a route if it's actually valid, and if we're missing filters during the validation step, then we won't get here
				continue
			}

			switch filter.ExtensionRef.Kind {
			case v1alpha1.RouteRetryFilterKind:
				retryFilter = t.translateRouteRetryFilter(crdFilter.(*v1alpha1.RouteRetryFilter))
			case v1alpha1.RouteTimeoutFilterKind:
				timeoutFilter = t.translateRouteTimeoutFilter(crdFilter.(*v1alpha1.RouteTimeoutFilter))
			case v1alpha1.RouteAuthFilterKind:
				authFilter := crdFilter.(*v1alpha1.RouteAuthFilter)
				jwtFilter = t.translateRouteJWTFilter(authFilter)
				if ea := t.translateRouteExtAuthzFilter(authFilter); ea != nil {
					extAuthzFilter = ea
				}
			case v1alpha1.RouteTLSSDSFilterKind:
				routeTLSFilter := crdFilter.(*v1alpha1.RouteTLSSDSFilter)
				if routeTLSFilter.Spec.SDS != nil {
					clusterName := routeTLSFilter.Spec.SDS.ClusterName
					if strings.TrimSpace(clusterName) == "" && route != nil && resourceMap != nil {
						if inheritedCluster, inherited := resourceMap.InheritedTLSSDSClusterForHTTPRoute(*route); inherited {
							clusterName = inheritedCluster
						}
					}

					tlsConfig = &api.GatewayServiceTLSConfig{SDS: &api.GatewayTLSSDSConfig{
						ClusterName:  clusterName,
						CertResource: routeTLSFilter.Spec.SDS.CertResource,
					}}
				}
			case v1alpha1.RouteExtProcKind:
				extProcFilters = append(extProcFilters, t.translateRouteExtProcFilter(crdFilter.(*v1alpha1.RouteExtProc)))
			}
		}
	}

	requestFilter := api.HTTPFilters{
		Headers:       requestHeaderFilters,
		URLRewrite:    urlRewrite,
		RetryFilter:   retryFilter,
		TimeoutFilter: timeoutFilter,
		JWT:           jwtFilter,
		ExtAuthz:      extAuthzFilter,
	}

	responseFilter := api.HTTPResponseFilters{
		Headers: responseHeaderFilters,
	}

	return requestFilter, responseFilter, tlsConfig
}

func (t ResourceTranslator) ToTCPRoute(route gwv1.TCPRoute, resources *ResourceMap) *api.TCPRouteConfigEntry {
	namespace := t.Namespace(route.Namespace)

	// we don't translate parent refs

	backendRefs := ConvertSliceFunc(route.Spec.Rules, func(rule gwv1.TCPRouteRule) []gwv1.BackendRef { return rule.BackendRefs })
	flattenedRefs := Flatten(backendRefs)
	services := ConvertSliceFuncIf(flattenedRefs, func(ref gwv1.BackendRef) (api.TCPService, bool) {
		return t.translateTCPRouteRule(route, ref, resources)
	})

	return &api.TCPRouteConfigEntry{
		Kind:      api.TCPRoute,
		Name:      route.Name,
		Namespace: namespace,
		Partition: t.ConsulPartition,
		Meta: t.addDatacenterToMeta(map[string]string{
			constants.MetaKeyKubeNS:   route.Namespace,
			constants.MetaKeyKubeName: route.Name,
		}),
		Services: services,
	}
}

func (t ResourceTranslator) translateTCPRouteRule(route gwv1.TCPRoute, ref gwv1.BackendRef, resources *ResourceMap) (api.TCPService, bool) {
	// we ignore weight for now

	id := types.NamespacedName{
		Name:      string(ref.Name),
		Namespace: DerefStringOr(ref.Namespace, route.Namespace),
	}

	isServiceRef := NilOrEqual(ref.Group, "") && NilOrEqual(ref.Kind, "Service")
	if isServiceRef && resources.HasService(id) && resources.TCPRouteCanReferenceBackend(route, ref) {
		service := resources.Service(id)

		return api.TCPService{
			Name:      service.Name,
			Namespace: service.Namespace,
		}, true
	}

	isMeshServiceRef := DerefEqual(ref.Group, v1alpha1.ConsulHashicorpGroup) && DerefEqual(ref.Kind, v1alpha1.MeshServiceKind)
	if isMeshServiceRef && resources.HasMeshService(id) && resources.TCPRouteCanReferenceBackend(route, ref) {
		service := resources.MeshService(id)

		return api.TCPService{
			Name:      service.Name,
			Namespace: service.Namespace,
		}, true
	}

	return api.TCPService{}, false
}

func (t ResourceTranslator) ToFileSystemCertificate(secret corev1.Secret) *api.FileSystemCertificateConfigEntry {
	return &api.FileSystemCertificateConfigEntry{
		Kind:        api.FileSystemCertificate,
		Name:        secret.Name,
		Namespace:   t.Namespace(secret.Namespace),
		Partition:   t.ConsulPartition,
		Certificate: fmt.Sprintf("/consul/gateway-certificates/%s_%s_tls.crt", secret.Namespace, secret.Name),
		PrivateKey:  fmt.Sprintf("/consul/gateway-certificates/%s_%s_tls.key", secret.Namespace, secret.Name),
		Meta: t.addDatacenterToMeta(map[string]string{
			constants.MetaKeyKubeNS:   secret.Namespace,
			constants.MetaKeyKubeName: secret.Name,
		}),
	}
}

func EntryToNamespacedName(entry api.ConfigEntry) types.NamespacedName {
	meta := entry.GetMeta()

	return types.NamespacedName{
		Namespace: meta[constants.MetaKeyKubeNS],
		Name:      meta[constants.MetaKeyKubeName],
	}
}

func (t ResourceTranslator) addDatacenterToMeta(meta map[string]string) map[string]string {
	if t.Datacenter == "" {
		return meta
	}
	meta[constants.MetaKeyDatacenter] = t.Datacenter
	return meta
}
