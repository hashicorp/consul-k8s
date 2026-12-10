# Consul on Kubernetes Helm Chart

---

 **We're looking for feedback on how folks are using Consul on Kubernetes. Please fill out our brief [survey](https://hashicorp.sjc1.qualtrics.com/jfe/form/SV_4MANbw1BUku7YhL)!** 

## Overview

This is the Official HashiCorp Helm chart for installing and configuring Consul on Kubernetes. This chart supports multiple use cases of Consul on Kubernetes, depending on the values provided.

For full documentation on this Helm chart along with all the ways you can use Consul with Kubernetes, please see the Consul and Kubernetes documentation.

> :warning: **Please note**: We take Consul's security and our users' trust very seriously. If
you believe you have found a security issue in Consul K8s, _please responsibly disclose_
by contacting us at [security@hashicorp.com](mailto:security@hashicorp.com).

## Features
    
  * [**Consul Service Mesh**](https://www.consul.io/docs/k8s/connect):
    Run Consul Service Mesh on Kubernetes. This feature
    injects Envoy sidecars and registers your Pods with Consul.
    
  * [**Catalog Sync**](https://www.consul.io/docs/k8s/service-sync):
    Sync Consul services into first-class Kubernetes services and vice versa.
    This enables Kubernetes to easily access external services and for
    non-Kubernetes nodes to easily discover and access Kubernetes services.

## Installation

`consul-k8s` is distributed in multiple forms:

  * The recommended installation method is the official
    [Consul Helm chart](https://github.com/hashicorp/consul-k8s/tree/main/charts/consul). This will
    automatically configure the Consul and Kubernetes integration to run within
    an existing Kubernetes cluster.

  * A [Docker image `hashicorp/consul-k8s-control-plane`](https://hub.docker.com/r/hashicorp/consul-k8s-control-plane) is available. This can be used to manually run `consul-k8s-control-plane` within a scheduled environment.

  * Consul K8s CLI, distributed as `consul-k8s`, can be used to install and uninstall Consul Kubernetes. See the [Consul K8s CLI Reference](https://www.consul.io/docs/k8s/k8s-cli) for more details on usage. 

### Prerequisites

The following pre-requisites must be met before installing Consul on Kubernetes. 

  * **Kubernetes 1.27.x - 1.30.x** - This represents the earliest versions of Kubernetes tested.
    It is possible that this chart works with earlier versions, but it is
    untested.
  * Helm install
    * **Helm 3.6+** for Helm based installs. 
  * Consul K8s CLI based install
    * `kubectl` configured to authenticate to a Kubernetes cluster with a valid `kubeconfig` file.
    * `brew`, `yum`, or `apt` package manager on your local machine 

### CLI

The Consul K8s CLI is the easiest way to get up and running with Consul on Kubernetes. See [Install Consul on K8s CLI](https://developer.hashicorp.com/consul/docs/k8s/installation/install-cli#install-the-cli) for more details on installation, and refer to 
[Consul on Kubernetes CLI Reference](https://developer.hashicorp.com/consul/docs/k8s/k8s-cli) for more details on subcommands and a list of all available flags
for each subcommand. 


 1. Install the HashiCorp tap, which is a repository of all Homebrew packages for HashiCorp:
 
    ``` bash
    brew tap hashicorp/tap
    ```
  
2. Install the Consul K8s CLI with hashicorp/tap/consul formula.

    ``` bash
    brew install hashicorp/tap/consul-k8s
    ```
  
3. Issue the install subcommand to install Consul on Kubernetes:
   
    ``` bash 
    consul-k8s install 
    ```

### Helm

The Helm chart is ideal for those who prefer to use Helm for automation for either the installation or upgrade of Consul on Kubernetes. The chart supports multiple use cases of Consul on Kubernetes, depending on the values provided. Detailed installation instructions for Consul on Kubernetes are found [here](https://www.consul.io/docs/k8s/installation/overview). 

1. Add the HashiCorp Helm repository:
   
    ``` bash
    helm repo add hashicorp https://helm.releases.hashicorp.com
    ```
    
2. Ensure you have access to the Consul Helm chart and you see the latest chart version listed. If you have previously added the 
   HashiCorp Helm repository, run `helm repo update`. 

    ``` bash
    helm search repo hashicorp/consul
    ```

3. Now you're ready to install Consul! To install Consul with the default configuration using Helm 3.2 run the following command below.
   This will create a `consul` Kubernetes namespace if not already present, and install Consul on the dedicated namespace. 
 
   ``` bash
   helm install consul hashicorp/consul --set global.name=consul --create-namespace -n consul
   ```

Please see the many options supported in the `values.yaml`
file. These are also fully documented directly on the
[Consul website](https://www.consul.io/docs/platform/k8s/helm.html).

## Resident mesh

When `residentMesh.enabled` is true, Helm creates a namespaced
`consul.hashicorp.com/v1alpha1` `ResidentMesh`. The connect-inject controller
creates and owns the node-proxy pods directly. The CNI installer is unchanged.
Use compatible Consul server, consul-k8s, and resident dataplane images.

```yaml
connectInject:
  enabled: true
  cni:
    enabled: true
residentMesh:
  enabled: true
  image: <resident-dataplane-image>
  nodeProxy:
    replicasPerNode: 2
    rollout:
      maxUnavailablePerNode: 1
      maxSurgePerNode: 0
      minReadySeconds: 10
```

Set `replicasPerNode` from 1 to 8. All replicas are active; there is no primary.
The example retains at least one available proxy per eligible node during a
planned replacement. To retain the full replica count during an update, set
`maxUnavailablePerNode: 0` and `maxSurgePerNode: 1`, and leave capacity for
the extra pod. The controller counts only non-terminating Ready pods that
have met `minReadySeconds`. Per-node PodDisruptionBudgets also protect
against Eviction API requests; neither rule prevents crashes, forced deletes,
or deletion of the mesh itself.

Inspect `kubectl -n <namespace> get residentmesh -o yaml` after installing or
updating. Rollout completion requires `status.observedGeneration` to match
`metadata.generation`, `status.nodesUpdated` to match `status.desiredNodes`,
and the `Progressing` condition to report `Complete`. Helm `--wait` does not
check these conditions. Deleting the resource garbage-collects its pods and
budgets. Restrict write access to trusted release administrators: the pod
template can run privileged containers on each selected node.

Helm installs the shared CRD on a fresh install and leaves it in place on
uninstall. Before enabling resident mesh on an existing Helm release, apply
the [ResidentMesh CRD](./crds/residentmeshes.consul.hashicorp.com.yaml) if it
is not already installed; Helm does not install or update CRDs on upgrade.

If upgrading from an older resident proxy DaemonSet release, plan for an
interruption. This chart replaces the DaemonSet with the `ResidentMesh` in the
upgrade; it does not wait for the new pods before removing the old DaemonSet.

## API Gateway Probe Configuration

You can configure Kubernetes health probes (liveness, readiness, and startup) for individual API Gateways using annotations. This allows you to customize probe behavior per-Gateway rather than using a class-wide configuration.

### Example Gateway with Custom Probes

```yaml
apiVersion: gateway.networking.k8s.io/v1beta1
kind: Gateway
metadata:
  name: example-gateway
  namespace: consul
  annotations:
    # Configure liveness probe (JSON format)
    consul.hashicorp.com/liveness-probe: |
      {
        "httpGet": {
          "path": "/ready",
          "port": 20000
        },
        "initialDelaySeconds": 10,
        "periodSeconds": 10,
        "timeoutSeconds": 1,
        "successThreshold": 1,
        "failureThreshold": 3
      }
    # Configure readiness probe (JSON format)
    consul.hashicorp.com/readiness-probe: |
      {
        "httpGet": {
          "path": "/ready",
          "port": 20000
        },
        "initialDelaySeconds": 5,
        "periodSeconds": 10
      }
    # Configure startup probe (JSON format)
    consul.hashicorp.com/startup-probe: |
      {
        "tcpSocket": {
          "port": 20000
        },
        "periodSeconds": 2,
        "failureThreshold": 30
      }
spec:
  gatewayClassName: consul
  listeners:
  - name: http
    protocol: HTTP
    port: 8080
```

### Supported Probe Annotations

- `consul.hashicorp.com/liveness-probe`: Liveness probe configuration (JSON)
- `consul.hashicorp.com/readiness-probe`: Readiness probe configuration (JSON)
- `consul.hashicorp.com/startup-probe`: Startup probe configuration (JSON)

Each annotation accepts a JSON object following the Kubernetes [Probe](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.27/#probe-v1-core) specification. Supported probe handlers: `httpGet`, `tcpSocket`, `exec`, `grpc`.

**Note**: Liveness and startup probes must have `successThreshold: 1` per Kubernetes requirements. The controller will automatically normalize this value if a different value is provided.

## Tutorials

You can find examples and complete tutorials on how to deploy Consul on 
Kubernetes using Helm on the [HashiCorp Learn website](https://learn.hashicorp.com/collections/consul/kubernetes).
