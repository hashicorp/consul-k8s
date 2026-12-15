#!/usr/bin/env bats

load _helpers

target=templates/connect-inject-validatingadmissionpolicy.yaml

@test "connectInject/ValidatingAdmissionPolicy: enabled by default" {
  cd `chart_dir`
  local actual=$(helm template \
      -s $target \
      --kube-version 1.31.0 \
      . | tee /dev/stderr |
      yq -s -r '[.[] | .kind + "/" + .metadata.name] | sort | join(",")' | tee /dev/stderr)
  [ "${actual}" = "ValidatingAdmissionPolicy/release-name-consul-connect-injector-no-token-secrets,ValidatingAdmissionPolicy/release-name-consul-connect-injector-owned-objects,ValidatingAdmissionPolicyBinding/release-name-consul-connect-injector-no-token-secrets,ValidatingAdmissionPolicyBinding/release-name-consul-connect-injector-owned-objects" ]
}

@test "connectInject/ValidatingAdmissionPolicy: disabled with connectInject.enabled=false" {
  cd `chart_dir`
  assert_empty helm template \
      -s $target \
      --kube-version 1.31.0 \
      --set 'connectInject.enabled=false' \
      .
}

@test "connectInject/ValidatingAdmissionPolicy: disabled with global.enabled=false and connectInject.enabled=-" {
  cd `chart_dir`
  assert_empty helm template \
      -s $target \
      --kube-version 1.31.0 \
      --set 'global.enabled=false' \
      --set 'connectInject.enabled=-' \
      .
}

@test "connectInject/ValidatingAdmissionPolicy: disabled with connectInject.restrictWritesToOwnedObjects=false" {
  cd `chart_dir`
  assert_empty helm template \
      -s $target \
      --kube-version 1.31.0 \
      --set 'connectInject.restrictWritesToOwnedObjects=false' \
      .
}

@test "connectInject/ValidatingAdmissionPolicy: rendered when the cluster serves the v1 API" {
  cd `chart_dir`
  local actual=$(helm template \
      -s $target \
      --kube-version 1.31.0 \
      --api-versions 'admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy' \
      . | tee /dev/stderr |
      yq -s 'length' | tee /dev/stderr)
  [ "${actual}" = "4" ]
}

@test "connectInject/ValidatingAdmissionPolicy: matches only Secret, ServiceAccount and Service writes and fails closed" {
  cd `chart_dir`
  local policy=$(helm template \
      -s $target \
      --kube-version 1.31.0 \
      . | tee /dev/stderr |
      yq -s '.[] | select(.kind == "ValidatingAdmissionPolicy" and (.metadata.name | endswith("-owned-objects"))) | .spec' | tee /dev/stderr)

  [ "$(echo "$policy" | yq -r '.failurePolicy')" = "Fail" ]
  [ "$(echo "$policy" | yq -c '.matchConstraints.resourceRules')" = '[{"apiGroups":[""],"apiVersions":["v1"],"operations":["CREATE","UPDATE","DELETE"],"resources":["secrets","serviceaccounts","services"]}]' ]
}

@test "connectInject/ValidatingAdmissionPolicy: applies only to the connect-injector ServiceAccount" {
  cd `chart_dir`
  local actual=$(helm template \
      -s $target \
      --kube-version 1.31.0 \
      --namespace foo \
      . | tee /dev/stderr |
      yq -s -r '.[] | select(.kind == "ValidatingAdmissionPolicy" and (.metadata.name | endswith("-owned-objects"))) | .spec.matchConditions[0].expression' | tee /dev/stderr)
  [ "${actual}" = "request.userInfo.username == 'system:serviceaccount:foo:release-name-consul-connect-injector'" ]
}

@test "connectInject/ValidatingAdmissionPolicy: matched username follows fullnameOverride and equals the connect-injector ServiceAccount" {
  cd `chart_dir`
  local expr=$(helm template \
      -s $target \
      --kube-version 1.31.0 \
      --namespace foo \
      --set 'fullnameOverride=custom' \
      . | tee /dev/stderr |
      yq -s -r '.[] | select(.kind == "ValidatingAdmissionPolicy" and (.metadata.name | endswith("-owned-objects"))) | .spec.matchConditions[0].expression' | tee /dev/stderr)
  local sa=$(helm template \
      -s templates/connect-inject-serviceaccount.yaml \
      --namespace foo \
      --set 'fullnameOverride=custom' \
      . | tee /dev/stderr |
      yq -r '.metadata.name' | tee /dev/stderr)
  [ "${sa}" = "custom-connect-injector" ]
  [ "${expr}" = "request.userInfo.username == 'system:serviceaccount:foo:${sa}'" ]
}

@test "connectInject/ValidatingAdmissionPolicy: recognises every ownership marker the controllers set" {
  cd `chart_dir`
  local vars=$(helm template \
      -s $target \
      --kube-version 1.31.0 \
      . | tee /dev/stderr |
      yq -s -r '.[] | select(.kind == "ValidatingAdmissionPolicy" and (.metadata.name | endswith("-owned-objects"))) | .spec.variables[] | .name + "=" + .expression' | tee /dev/stderr)

  for v in oldOwned:oldObject newOwned:object; do
    local name=${v%%:*} obj=${v##*:}
    local expr=$(echo "$vars" | grep "^${name}=")
    [[ "$expr" == "${name}=${obj} != null && "* ]]
    [[ "$expr" == *"${obj}.metadata.labels['gateway.consul.hashicorp.com/managed'] == 'true'"* ]]
    [[ "$expr" == *"${obj}.metadata.labels['consul.hashicorp.com/peering-token'] == 'true'"* ]]
    [[ "$expr" == *"${obj}.metadata.labels['consul.hashicorp.com/managed-by'] == 'consul-connect-inject'"* ]]
    [[ "$expr" == *"r.apiVersion.startsWith('consul.hashicorp.com/')"* ]]
    [[ "$expr" == *"r.apiVersion.startsWith('gateway.networking.k8s.io/')"* ]]
  done
}

@test "connectInject/ValidatingAdmissionPolicy: owned-objects validations cover create, update and delete" {
  cd `chart_dir`
  local actual=$(helm template \
      -s $target \
      --kube-version 1.31.0 \
      . | tee /dev/stderr |
      yq -s -c '[.[] | select(.kind == "ValidatingAdmissionPolicy" and (.metadata.name | endswith("-owned-objects"))) | .spec.validations[].expression]' | tee /dev/stderr)
  [ "${actual}" = '["request.operation != '"'"'CREATE'"'"' || variables.newOwned","request.operation != '"'"'UPDATE'"'"' || (variables.oldOwned && variables.newOwned)","request.operation != '"'"'DELETE'"'"' || variables.oldOwned"]' ]
}

@test "connectInject/ValidatingAdmissionPolicy: connect-injector may not create or update ServiceAccount token Secrets" {
  cd `chart_dir`
  local policy=$(helm template \
      -s $target \
      --kube-version 1.31.0 \
      --namespace foo \
      . | tee /dev/stderr |
      yq -s -c '.[] | select(.kind == "ValidatingAdmissionPolicy" and (.metadata.name | endswith("-no-token-secrets"))) | .spec' | tee /dev/stderr)

  [ "$(echo "$policy" | yq -r '.failurePolicy')" = "Fail" ]
  [ "$(echo "$policy" | yq -c '.matchConstraints.resourceRules')" = '[{"apiGroups":[""],"apiVersions":["v1"],"operations":["CREATE","UPDATE"],"resources":["secrets"]}]' ]
  [ "$(echo "$policy" | yq -r '.matchConditions[0].expression')" = "request.userInfo.username == 'system:serviceaccount:foo:release-name-consul-connect-injector'" ]
  [ "$(echo "$policy" | yq -c '[.validations[].expression]')" = '["object.type != '"'"'kubernetes.io/service-account-token'"'"'"]' ]
}

@test "connectInject/ValidatingAdmissionPolicy: each binding denies, points at its policy and covers all namespaces" {
  cd `chart_dir`
  local docs=$(helm template \
      -s $target \
      --kube-version 1.31.0 \
      . | tee /dev/stderr |
      yq -s -c '.' | tee /dev/stderr)
  for p in owned-objects no-token-secrets; do
    local name="release-name-consul-connect-injector-${p}"
    [ "$(echo "$docs" | yq -r --arg n "$name" '.[] | select(.kind == "ValidatingAdmissionPolicy" and .metadata.name == $n) | .metadata.name')" = "${name}" ]
    [ "$(echo "$docs" | yq -r --arg n "$name" '.[] | select(.kind == "ValidatingAdmissionPolicyBinding" and .metadata.name == $n) | .spec.policyName')" = "${name}" ]
    [ "$(echo "$docs" | yq -c --arg n "$name" '.[] | select(.kind == "ValidatingAdmissionPolicyBinding" and .metadata.name == $n) | .spec.validationActions')" = '["Deny"]' ]
    [ "$(echo "$docs" | yq -r --arg n "$name" '.[] | select(.kind == "ValidatingAdmissionPolicyBinding" and .metadata.name == $n) | .spec.matchResources')" = "null" ]
  done
}
