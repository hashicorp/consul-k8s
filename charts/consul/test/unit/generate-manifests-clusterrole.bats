#!/usr/bin/env bats

load _helpers

target=templates/generate-manifests-clusterrole.yaml

@test "generateManifests/ClusterRole: disabled by default" {
    cd `chart_dir`
    assert_empty helm template \
        -s $target \
        --set 'connectInject.enabled=true' \
        .
}

@test "generateManifests/ClusterRole: disabled with connectInject.enabled=false" {
    cd `chart_dir`
    assert_empty helm template \
        -s $target \
        --set 'connectInject.enabled=false' \
        --set 'global.generateManifests=true' \
        .
}

@test "generateManifests/ClusterRole: enabled with connectInject.enabled and global.generateManifests" {
    cd `chart_dir`
    local actual=$(helm template \
        -s $target \
        --set 'connectInject.enabled=true' \
        --set 'global.generateManifests=true' \
        . | tee /dev/stderr |
        yq 'length > 0' | tee /dev/stderr)
    [ "$actual" = "true" ]
}

#--------------------------------------------------------------------
# least privilege
#
# The generate-manifests pre-upgrade hook only lists existing objects and
# writes them to a PVC. Its ClusterRole must stay read-only.

@test "generateManifests/ClusterRole: grants no write verbs" {
    cd `chart_dir`
    local actual=$(helm template \
        -s $target \
        --set 'connectInject.enabled=true' \
        --set 'global.generateManifests=true' \
        . | tee /dev/stderr |
        yq '[.rules[].verbs[] | select(. == "create" or . == "update" or . == "patch" or . == "delete" or . == "deletecollection" or . == "*")] | length' | tee /dev/stderr)
    [ "$actual" = "0" ]
}

@test "generateManifests/ClusterRole: no access to serviceintentions or gatewayclassconfigs" {
    cd `chart_dir`
    local actual=$(helm template \
        -s $target \
        --set 'connectInject.enabled=true' \
        --set 'global.generateManifests=true' \
        . | tee /dev/stderr |
        yq '[.rules[].resources[] | select(. == "serviceintentions" or . == "gatewayclassconfigs")] | length' | tee /dev/stderr)
    [ "$actual" = "0" ]
}

@test "generateManifests/ClusterRole: can list gatewaypolicies" {
    cd `chart_dir`
    local actual=$(helm template \
        -s $target \
        --set 'connectInject.enabled=true' \
        --set 'global.generateManifests=true' \
        . | tee /dev/stderr |
        yq '[.rules[] | select(.apiGroups[] == "consul.hashicorp.com") | select(.resources[] == "gatewaypolicies") | select(.verbs[] == "list")] | length > 0' | tee /dev/stderr)
    [ "$actual" = "true" ]
}
