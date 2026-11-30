#!/usr/bin/env bats

load _helpers

target=templates/gateway-cleanup-clusterrolebinding-custom.yaml

@test "gatewaycleanupcustom/ClusterRoleBinding: enabled by default" {
    cd `chart_dir`
    local actual=$(helm template \
        -s $target \
        . | tee /dev/stderr |
        yq 'length > 0' | tee /dev/stderr)
    [ "$actual" = "true" ]
}

@test "gatewaycleanupcustom/ClusterRoleBinding: disabled with connectInject.enabled=false" {
    cd `chart_dir`
    assert_empty helm template \
        -s $target \
        --set 'connectInject.enabled=false' \
        .
}

@test "gatewaycleanupcustom/ClusterRoleBinding: binds the custom ClusterRole to the custom ServiceAccount" {
    cd `chart_dir`
    local object=$(helm template \
        -s $target \
        . | tee /dev/stderr)

    local actual=$(echo "$object" | yq -r '.roleRef.name' | tee /dev/stderr)
    [ "$actual" = "release-name-consul-gateway-cleanup-custom" ]

    actual=$(echo "$object" | yq -r '.subjects[0].name' | tee /dev/stderr)
    [ "$actual" = "release-name-consul-gateway-cleanup-custom" ]
}

#--------------------------------------------------------------------
# component label
#
# Every gateway-cleanup-custom object must carry the same component label so
# that label-based cleanup (kubectl delete -l, GitOps pruning) removes the
# ClusterRoleBinding together with the ClusterRole it references.

@test "gatewaycleanupcustom: all custom cleanup objects use component=gateway-cleanup-custom" {
    cd `chart_dir`
    local templates=(
        templates/gateway-cleanup-clusterrolebinding-custom.yaml
        templates/gateway-cleanup-clusterrole-custom.yaml
        templates/gateway-cleanup-serviceaccount-custom.yaml
        templates/gateway-cleanup-job-custom.yaml
    )
    for t in "${templates[@]}"; do
        local actual=$(helm template \
            -s $t \
            . | tee /dev/stderr |
            yq -r '.metadata.labels.component' | tee /dev/stderr)
        [ "$actual" = "gateway-cleanup-custom" ]
    done
}
