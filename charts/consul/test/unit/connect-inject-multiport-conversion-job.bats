#!/usr/bin/env bats

load _helpers

@test "connectInject/multiport conversion: no Job is rendered on install" {
  cd `chart_dir`
  assert_empty helm template \
    -s templates/connect-inject-multiport-conversion-job.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    .
}

@test "connectInject/multiport conversion: NONE renders no Job on upgrade" {
  cd `chart_dir`
  assert_empty helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-job.yaml \
    .
}

@test "connectInject/multiport conversion: TRANSLATE renders an explicit post-upgrade Job" {
  cd `chart_dir`
  local object=$(helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-job.yaml \
    --set 'connectInject.default=true' \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    --set 'connectInject.k8sAllowNamespaces={team-a,team-b}' \
    --set 'connectInject.k8sDenyNamespaces={blocked}' \
    --set 'connectInject.namespaceSelector=matchLabels:
  environment: production' \
    .)

  [ "$(echo "$object" | yq -r '.kind')" = "Job" ]
  [ "$(echo "$object" | yq -r '.metadata.annotations."helm.sh/hook"')" = "post-upgrade" ]
  [ "$(echo "$object" | yq -r '.metadata.annotations."helm.sh/hook-delete-policy"')" = "before-hook-creation,hook-succeeded" ]
  [ "$(echo "$object" | yq -r '.spec.backoffLimit')" = "3" ]
  [ "$(echo "$object" | yq -r '.spec.template.spec.serviceAccountName')" = "release-name-consul-connect-inject-multiport-conversion" ]
  [ "$(echo "$object" | yq -r '.spec.template.metadata.annotations."consul.hashicorp.com/connect-inject"')" = "false" ]

  local args=$(echo "$object" | yq -r '.spec.template.spec.containers[0].args[]')
  [[ "$args" == *"-strategy=TRANSLATE"* ]]
  [[ "$args" == *"-default-inject=true"* ]]
  [[ "$args" == *'-namespace-selector={"matchLabels":{"environment":"production"}}'* ]]
  [[ "$args" == *"-allow-k8s-namespace=team-a"* ]]
  [[ "$args" == *"-allow-k8s-namespace=team-b"* ]]
  [[ "$args" == *"-deny-k8s-namespace=blocked"* ]]
}

@test "connectInject/multiport conversion: DECOMMISSION is passed without implicit translation" {
  cd `chart_dir`
  local args=$(helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-job.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=DECOMMISSION' \
    . | yq -r '.spec.template.spec.containers[0].args[]')

  [[ "$args" == *"-strategy=DECOMMISSION"* ]]
  [[ "$args" != *"-strategy=TRANSLATE"* ]]
}

@test "connectInject/multiport conversion: the release namespace is excluded from conversion" {
  cd `chart_dir`
  local args=$(helm template \
    --is-upgrade \
    --namespace consul-ns \
    -s templates/connect-inject-multiport-conversion-job.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=DECOMMISSION' \
    . | yq -r '.spec.template.spec.containers[0].args[]')

  [[ "$args" == *"-release-namespace=consul-ns"* ]]
}

@test "connectInject/multiport conversion: disabled injector renders no Job" {
  cd `chart_dir`
  assert_empty helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-job.yaml \
    --set 'connectInject.enabled=false' \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    .
}

@test "connectInject/multiport conversion: an empty namespace allow-list stays deny-all" {
  cd `chart_dir`
  local args=$(helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-job.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    --set-json 'connectInject.k8sAllowNamespaces=[]' \
    . | yq -r '.spec.template.spec.containers[0].args[]')

  [[ "$args" == *"-allow-k8s-namespace="* ]]
  [[ "$args" != *"-allow-k8s-namespace=*"* ]]
}

@test "connectInject/multiport conversion: enabled registration rejects conversion strategy" {
  cd `chart_dir`
  run helm template \
    --is-upgrade \
    --set 'connectInject.multiportServiceRegistration.enabled=true' \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    .

  [ "$status" -ne 0 ]
  [[ "$output" == *"conversionStrategy must be NONE when multiport service registration is enabled"* ]]
}

@test "connectInject/multiport conversion: invalid strategy fails before upgrade" {
  cd `chart_dir`
  run helm template \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=translate' \
    .

  [ "$status" -ne 0 ]
  [[ "$output" == *"conversionStrategy must be one of NONE, TRANSLATE, or DECOMMISSION"* ]]
}

@test "connectInject/multiport conversion: reuses injector Deployment placement and resource settings" {
  cd `chart_dir`
  local object=$(helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-job.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    --set 'connectInject.resources.requests.cpu=100m' \
    --set 'connectInject.nodeSelector=workload: system' \
    --set 'connectInject.tolerations=- key: dedicated' \
    .)

  [ "$(echo "$object" | yq -r '.spec.template.spec.containers[0].resources.requests.cpu')" = "100m" ]
  [ "$(echo "$object" | yq -r '.spec.template.spec.nodeSelector.workload')" = "system" ]
  [ "$(echo "$object" | yq -r '.spec.template.spec.tolerations[0].key')" = "dedicated" ]
}

@test "connectInject/multiport conversion: injector ClusterRole has no StatefulSet, DaemonSet or ReplicaSet access" {
  cd `chart_dir`
  local object=$(helm template \
    --is-upgrade \
    -s templates/connect-inject-clusterrole.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    .)

  for resource in statefulsets daemonsets replicasets; do
    [ "$(echo "$object" | yq "[.rules[] | select(.resources | index(\"$resource\"))] | length")" = "0" ]
  done
}

@test "connectInject/multiport conversion: no dedicated RBAC is rendered on install" {
  cd `chart_dir`
  for t in serviceaccount clusterrole clusterrolebinding; do
    assert_empty helm template \
      -s templates/connect-inject-multiport-conversion-$t.yaml \
      --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
      .
  done
}

@test "connectInject/multiport conversion: NONE renders no dedicated RBAC on upgrade" {
  cd `chart_dir`
  for t in serviceaccount clusterrole clusterrolebinding; do
    assert_empty helm template \
      --is-upgrade \
      -s templates/connect-inject-multiport-conversion-$t.yaml \
      .
  done
}

@test "connectInject/multiport conversion: disabled injector renders no dedicated RBAC" {
  cd `chart_dir`
  for t in serviceaccount clusterrole clusterrolebinding; do
    assert_empty helm template \
      --is-upgrade \
      -s templates/connect-inject-multiport-conversion-$t.yaml \
      --set 'connectInject.enabled=false' \
      --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
      .
  done
}

@test "connectInject/multiport conversion: enabled registration renders no dedicated RBAC" {
  cd `chart_dir`
  for t in serviceaccount clusterrole clusterrolebinding; do
    assert_empty helm template \
      --is-upgrade \
      -s templates/connect-inject-multiport-conversion-$t.yaml \
      --set 'connectInject.multiportServiceRegistration.enabled=true' \
      .
  done
}

@test "connectInject/multiport conversion: dedicated RBAC is a hook created before the Job and deleted on success" {
  cd `chart_dir`
  for t in serviceaccount clusterrole clusterrolebinding; do
    local object=$(helm template \
      --is-upgrade \
      -s templates/connect-inject-multiport-conversion-$t.yaml \
      --set 'connectInject.multiportServiceRegistration.conversionStrategy=DECOMMISSION' \
      .)

    [ "$(echo "$object" | yq -r '.metadata.name')" = "release-name-consul-connect-inject-multiport-conversion" ]
    [ "$(echo "$object" | yq -r '.metadata.annotations."helm.sh/hook"')" = "post-upgrade" ]
    [ "$(echo "$object" | yq -r '.metadata.annotations."helm.sh/hook-weight"')" = "-1" ]
    [ "$(echo "$object" | yq -r '.metadata.annotations."helm.sh/hook-delete-policy"')" = "before-hook-creation,hook-succeeded" ]
  done
}

@test "connectInject/multiport conversion: ClusterRoleBinding binds the dedicated ClusterRole to the dedicated ServiceAccount" {
  cd `chart_dir`
  local object=$(helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-clusterrolebinding.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    --namespace consul \
    .)

  [ "$(echo "$object" | yq -r '.roleRef.kind')" = "ClusterRole" ]
  [ "$(echo "$object" | yq -r '.roleRef.name')" = "release-name-consul-connect-inject-multiport-conversion" ]
  [ "$(echo "$object" | yq -r '.subjects | length')" = "1" ]
  [ "$(echo "$object" | yq -r '.subjects[0].kind')" = "ServiceAccount" ]
  [ "$(echo "$object" | yq -r '.subjects[0].name')" = "release-name-consul-connect-inject-multiport-conversion" ]
  [ "$(echo "$object" | yq -r '.subjects[0].namespace')" = "consul" ]
}

@test "connectInject/multiport conversion: dedicated ClusterRole grants only what the conversion command calls" {
  cd `chart_dir`
  local object=$(helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-clusterrole.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    .)

  [ "$(echo "$object" | yq -r '.rules | length')" = "4" ]
  [ "$(echo "$object" | yq -c '.rules[] | select(.resources == ["namespaces"]) | .verbs')" = '["list"]' ]
  [ "$(echo "$object" | yq -c '.rules[] | select(.resources == ["pods"]) | .verbs')" = '["list"]' ]
  [ "$(echo "$object" | yq -c '.rules[] | select(.resources == ["replicasets"]) | .verbs')" = '["get"]' ]
  [ "$(echo "$object" | yq -c '.rules[] | select(.resources == ["deployments","statefulsets","daemonsets"]) | .verbs')" = '["get","list","update"]' ]

  # Nothing is created, deleted or patched.
  [ "$(echo "$object" | yq '[.rules[].verbs[] | select(. == "create" or . == "delete" or . == "patch" or . == "*")] | length')" = "0" ]
}

@test "connectInject/multiport conversion: dedicated ClusterRole uses only the injector PodSecurityPolicy" {
  cd `chart_dir`
  local object=$(helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-clusterrole.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    --set 'global.enablePodSecurityPolicies=true' \
    .)

  [ "$(echo "$object" | yq -c '.rules[] | select(.resources == ["podsecuritypolicies"]) | .resourceNames')" = '["release-name-consul-connect-injector"]' ]
  [ "$(echo "$object" | yq -c '.rules[] | select(.resources == ["podsecuritypolicies"]) | .verbs')" = '["use"]' ]
}

@test "connectInject/multiport conversion: dedicated ServiceAccount carries global imagePullSecrets" {
  cd `chart_dir`
  local object=$(helm template \
    --is-upgrade \
    -s templates/connect-inject-multiport-conversion-serviceaccount.yaml \
    --set 'connectInject.multiportServiceRegistration.conversionStrategy=TRANSLATE' \
    --set 'global.imagePullSecrets[0].name=my-secret' \
    .)

  [ "$(echo "$object" | yq -r '.imagePullSecrets[0].name')" = "my-secret" ]
}
