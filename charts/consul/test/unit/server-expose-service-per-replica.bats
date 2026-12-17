#!/usr/bin/env bats

load _helpers

@test "server/ExposeServicePerReplica: disabled by default" {
  cd `chart_dir`
  assert_empty helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      .
}

@test "server/ExposeServicePerReplica: disabled with server.exposeServicePerReplica.enabled=false" {
  cd `chart_dir`
  assert_empty helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=false' \
      .
}

@test "server/ExposeServicePerReplica: disabled when server.enabled is false" {
  cd `chart_dir`
  assert_empty helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.enabled=false' \
      --set 'server.exposeServicePerReplica.enabled=true' \
      .
}

@test "server/ExposeServicePerReplica: creates one Service per replica" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.replicas=3' \
      . | tee /dev/stderr |
      grep -c "^kind: Service")
  [ "${actual}" = "3" ]
}

@test "server/ExposeServicePerReplica: names Services by ordinal" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.replicas=3' \
      . | tee /dev/stderr |
      yq -r '.metadata.name' | sed -n '1p')
  [ "${actual}" = "release-name-consul-server-0-lb" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.replicas=3' \
      . | tee /dev/stderr |
      yq -r '.metadata.name' | sed -n '3p')
  [ "${actual}" = "release-name-consul-server-2-lb" ]
}

@test "server/ExposeServicePerReplica: selector pins to a single pod ordinal" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.replicas=3' \
      . | tee /dev/stderr |
      yq -r '.spec.selector["statefulset.kubernetes.io/pod-name"]' | sed -n '2p')
  [ "${actual}" = "release-name-consul-server-1" ]
}

@test "server/ExposeServicePerReplica: service type is always LoadBalancer" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      yq -r '.spec.type' | sed -n '1p')
  [ "${actual}" = "LoadBalancer" ]
}

@test "server/ExposeServicePerReplica: exposes serflan tcp+udp and rpc ports by default" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serflan-tcp") | .port' | sed -n '1p')
  [ "${actual}" = "8301" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serflan-tcp") | .protocol' | sed -n '1p')
  [ "${actual}" = "TCP" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serflan-udp") | .port' | sed -n '1p')
  [ "${actual}" = "8301" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serflan-udp") | .protocol' | sed -n '1p')
  [ "${actual}" = "UDP" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "rpc") | .port' | sed -n '1p')
  [ "${actual}" = "8300" ]
}

@test "server/ExposeServicePerReplica: port protocol can be set on an overridden port" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.ports[0].name=custom-udp' \
      --set 'server.exposeServicePerReplica.ports[0].port=9000' \
      --set 'server.exposeServicePerReplica.ports[0].protocol=UDP' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[0].protocol' | sed -n '1p')
  [ "${actual}" = "UDP" ]
}

@test "server/ExposeServicePerReplica: ports can be fully overridden" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.ports[0].name=https' \
      --set 'server.exposeServicePerReplica.ports[0].port=8501' \
      . | tee /dev/stderr |
      yq -r '.spec.ports | length' | sed -n '1p')
  [ "${actual}" = "1" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.ports[0].name=https' \
      --set 'server.exposeServicePerReplica.ports[0].port=8501' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[0].targetPort' | sed -n '1p')
  [ "${actual}" = "8501" ]
}

@test "server/ExposeServicePerReplica: port targetPort can differ from port" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.ports[0].name=custom' \
      --set 'server.exposeServicePerReplica.ports[0].port=9000' \
      --set 'server.exposeServicePerReplica.ports[0].targetPort=9999' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[0].targetPort' | sed -n '1p')
  [ "${actual}" = "9999" ]
}

@test "server/ExposeServicePerReplica: per-port nodePort is never rendered" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.ports[0].name=serflan' \
      --set 'server.exposeServicePerReplica.ports[0].port=8301' \
      --set 'server.exposeServicePerReplica.ports[0].nodePort=30301' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[0].nodePort' | sed -n '1p')
  [ "${actual}" = "null" ]
}

@test "server/ExposeServicePerReplica: no annotations by default" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      yq -r '.metadata.annotations' | sed -n '1p')
  [ "${actual}" = "null" ]
}

@test "server/ExposeServicePerReplica: can set static annotations" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.annotations=key: value' \
      . | tee /dev/stderr |
      yq -r '.metadata.annotations.key' | sed -n '1p')
  [ "${actual}" = "value" ]
}

@test "server/ExposeServicePerReplica: annotations are templated per-replica with .index" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.replicas=2' \
      --set-string 'server.exposeServicePerReplica.annotations=external-dns.alpha.kubernetes.io/hostname: consul-server-{{ .index }}.example.com' \
      . | tee /dev/stderr |
      yq -r '.metadata.annotations["external-dns.alpha.kubernetes.io/hostname"]' | sed -n '1p')
  [ "${actual}" = "consul-server-0.example.com" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.replicas=2' \
      --set-string 'server.exposeServicePerReplica.annotations=external-dns.alpha.kubernetes.io/hostname: consul-server-{{ .index }}.example.com' \
      . | tee /dev/stderr |
      yq -r '.metadata.annotations["external-dns.alpha.kubernetes.io/hostname"]' | sed -n '2p')
  [ "${actual}" = "consul-server-1.example.com" ]
}

@test "server/ExposeServicePerReplica: advertise defaults to false, pod IP still advertised" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      grep -c "name: lb-advertise-addr-init" || true)
  [ "${actual}" = "0" ]

  actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      grep -c -- '-advertise="${ADVERTISE_IP}"')
  [ "${actual}" = "1" ]
}

@test "server/ExposeServicePerReplica: advertise=true adds lb-advertise-addr-init and omits -advertise flag" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      . | tee /dev/stderr |
      grep -c "name: lb-advertise-addr-init")
  [ "${actual}" = "1" ]

  actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      . | tee /dev/stderr |
      grep -c -- '-advertise="${ADVERTISE_IP}"' || true)
  [ "${actual}" = "0" ]
}

@test "server/ExposeServicePerReplica: advertise=true has no effect when exposeServicePerReplica is disabled" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=false' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      . | tee /dev/stderr |
      grep -c "name: lb-advertise-addr-init" || true)
  [ "${actual}" = "0" ]

  actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=false' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      . | tee /dev/stderr |
      grep -c -- '-advertise="${ADVERTISE_IP}"')
  [ "${actual}" = "1" ]
}

@test "server/ExposeServicePerReplica: RBAC Role grants services get only when advertise is enabled" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-role.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      . | tee /dev/stderr |
      grep -c '"services"' || true)
  [ "${actual}" = "0" ]

  actual=$(helm template \
      -s templates/server-role.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      . | tee /dev/stderr |
      grep -c '"services"')
  [ "${actual}" = "1" ]
}

@test "server/ExposeServicePerReplica: default ports derive from server.ports.serflan.port" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.ports.serflan.port=9301' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serflan-tcp") | .port' | sed -n '1p')
  [ "${actual}" = "9301" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.ports.serflan.port=9301' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serflan-udp") | .port' | sed -n '1p')
  [ "${actual}" = "9301" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.ports.serflan.port=9301' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "rpc") | .port' | sed -n '1p')
  [ "${actual}" = "8300" ]
}

@test "server/ExposeServicePerReplica: fail on Kubernetes < 1.24 with default mixed TCP/UDP ports" {
  cd `chart_dir`
  run helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.22" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      .
  [[ "$output" =~ "MixedProtocolLBService" ]]
}

@test "server/ExposeServicePerReplica: Kubernetes < 1.24 works with single-protocol port override" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.22" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.ports[0].name=serflan' \
      --set 'server.exposeServicePerReplica.ports[0].port=8301' \
      --set 'server.exposeServicePerReplica.ports[0].protocol=TCP' \
      --set 'server.replicas=1' \
      . | tee /dev/stderr |
      yq -r '.spec.ports | length' | tee /dev/stderr)
  [ "${actual}" = "1" ]
}

@test "server/ExposeServicePerReplica: Service names stay within Kubernetes' 63-char limit with long names" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'fullnameOverride=consul-server-with-a-very-long-release-name-for-testing' \
      . | tee /dev/stderr |
      yq -r '.metadata.name' | sed -n '1p')
  [ "${actual}" = "consul-server-with-a-very-long-release-name-for-te-server-0-lb" ]
  [ $(echo -n "${actual}" | wc -c) -le 63 ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'fullnameOverride=consul-server-with-a-very-long-release-name-for-testing' \
      . | tee /dev/stderr |
      yq -r '.spec.selector["statefulset.kubernetes.io/pod-name"]' | sed -n '1p')
  [ "${actual}" = "consul-server-with-a-very-long-release-name-for-testing-server-0" ]
}

@test "server/ExposeServicePerReplica: init container looks up Services with the same truncated base name" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      --set 'fullnameOverride=consul-server-with-a-very-long-release-name-for-testing' \
      . | tee /dev/stderr |
      grep -A1 'name: SERVICE_BASE_NAME')
  [[ "${actual}" == *'"consul-server-with-a-very-long-release-name-for-te"'* ]]
}

@test "server/ExposeServicePerReplica: advertise writes advertise_addr_wan on the pod IP" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      . | tee /dev/stderr |
      grep -c 'advertise_addr_wan')
  [ "${actual}" = "1" ]

  actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      . | tee /dev/stderr |
      sed -n '/lb-advertise-addr-init/,/^      containers:/p' |
      grep -c 'fieldPath: status.podIP')
  [ "${actual}" = "1" ]
}

@test "server/ExposeServicePerReplica: advertise resolves hostname-only LoadBalancer ingress" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      . | tee /dev/stderr |
      grep -c "getent hosts \"\$LB_HOST\"")
  [ "${actual}" = "1" ]
}

@test "server/ExposeServicePerReplica: advertise init container image defaults to ose-cli on OpenShift" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      --set 'global.openshift.enabled=true' \
      . | tee /dev/stderr |
      grep -A1 "name: lb-advertise-addr-init" | grep "image:" | tee /dev/stderr)
  [[ "${actual}" == *"registry.redhat.io/openshift4/ose-cli"* ]]
}

@test "server/ExposeServicePerReplica: advertiseWan exposes the WAN gossip port and advertises the LB address for WAN" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      --set 'server.exposeServicePerReplica.advertiseWan=true' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serf-wan-tcp") | .port' | sed -n '1p')
  [ "${actual}" = "8302" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      --set 'server.exposeServicePerReplica.advertiseWan=true' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serf-wan-udp") | .protocol' | sed -n '1p')
  [ "${actual}" = "UDP" ]

  actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      --set 'server.exposeServicePerReplica.advertiseWan=true' \
      . | tee /dev/stderr |
      grep -c 'advertise_addr_wan\\": \\"\$ADDR\\"')
  [ "${actual}" = "1" ]
}

@test "server/ExposeServicePerReplica: advertiseWan has no effect when advertise is disabled" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertiseWan=true' \
      . | tee /dev/stderr |
      grep -c "serf-wan" || true)
  [ "${actual}" = "0" ]

  actual=$(helm template \
      -s templates/server-statefulset.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertiseWan=true' \
      . | tee /dev/stderr |
      grep -c "name: lb-advertise-addr-init" || true)
  [ "${actual}" = "0" ]
}

@test "server/ExposeServicePerReplica: advertiseWan respects user-defined serf-wan ports" {
  cd `chart_dir`
  local actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      --set 'server.exposeServicePerReplica.advertiseWan=true' \
      --set 'server.exposeServicePerReplica.ports[0].name=serf-wan-tcp' \
      --set 'server.exposeServicePerReplica.ports[0].port=9402' \
      --set 'server.exposeServicePerReplica.ports[0].protocol=TCP' \
      . | tee /dev/stderr |
      yq -r '[.spec.ports[] | select(.name == "serf-wan-tcp") | .port] | length' | sed -n '1p')
  [ "${actual}" = "1" ]

  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      --set 'server.exposeServicePerReplica.advertiseWan=true' \
      --set 'server.exposeServicePerReplica.ports[0].name=serf-wan-tcp' \
      --set 'server.exposeServicePerReplica.ports[0].port=9402' \
      --set 'server.exposeServicePerReplica.ports[0].protocol=TCP' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serf-wan-tcp") | .port' | sed -n '1p')
  [ "${actual}" = "9402" ]

  # the missing WAN UDP entry is still appended so gossip has both protocols
  actual=$(helm template \
      -s templates/server-expose-service-per-replica.yaml \
      --kube-version "1.24" \
      --set 'server.exposeServicePerReplica.enabled=true' \
      --set 'server.exposeServicePerReplica.advertise=true' \
      --set 'server.exposeServicePerReplica.advertiseWan=true' \
      --set 'server.exposeServicePerReplica.ports[0].name=serf-wan-tcp' \
      --set 'server.exposeServicePerReplica.ports[0].port=9402' \
      --set 'server.exposeServicePerReplica.ports[0].protocol=TCP' \
      . | tee /dev/stderr |
      yq -r '.spec.ports[] | select(.name == "serf-wan-udp") | .port' | sed -n '1p')
  [ "${actual}" = "8302" ]
}
