#!/usr/bin/env bats

load _helpers

@test "resident mesh: disabled by default" {
  cd "$(chart_dir)"
  local manifests
  manifests=$(helm template test .)
  [[ -z "$(echo "$manifests" | yq 'select(.kind == "ResidentMesh") | .metadata.name')" ]]
}

@test "resident mesh: installs ResidentMesh rather than a node proxy DaemonSet" {
  cd "$(chart_dir)"
  local manifests
  manifests=$(helm template test . --include-crds \
    --set 'residentMesh.enabled=true,residentMesh.image=resident:test,connectInject.enabled=true,connectInject.cni.enabled=true')
  [[ "$(echo "$manifests" | yq -r 'select(.kind == "ResidentMesh") | .spec.replicasPerNode')" == "2" ]]
  [[ "$(echo "$manifests" | yq -r 'select(.kind == "CustomResourceDefinition" and .spec.names.kind == "ResidentMesh") | .metadata.name')" == "residentmeshes.consul.hashicorp.com" ]]
  [[ -z "$(echo "$manifests" | yq 'select(.kind == "DaemonSet" and .metadata.labels.component == "resident-mesh") | .metadata.name')" ]]
}
