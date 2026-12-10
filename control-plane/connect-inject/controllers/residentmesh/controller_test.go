// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package residentmesh

import (
	"context"
	"testing"
	"time"

	consulv1 "github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestResidentMeshRollout(t *testing.T) {
	for _, test := range []struct {
		name  string
		u, s  int32
		surge bool
	}{
		{name: "keep one serving replica", u: 1},
		{name: "surge before evicting", s: 1, surge: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			mesh := &consulv1.ResidentMesh{
				ObjectMeta: metav1.ObjectMeta{Name: "resident", Namespace: "consul", UID: "mesh-uid"},
				Spec: consulv1.ResidentMeshSpec{
					ReplicasPerNode: 2,
					Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{
						{Name: "proxy", Image: "proxy:old"},
					}}},
					Rollout: consulv1.ResidentMeshRollout{
						MaxUnavailablePerNode: test.u, MaxSurgePerNode: test.s,
						MaxNodesInParallel: 1, MinReadySeconds: 10, ProgressDeadlineSeconds: 600,
					},
				},
			}
			n1 := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker-a"}}
			n2 := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "worker-b"}}
			scheme := runtime.NewScheme()
			require.NoError(t, consulv1.AddToScheme(scheme))
			require.NoError(t, corev1.AddToScheme(scheme))
			require.NoError(t, policyv1.AddToScheme(scheme))

			var evicted []string
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(mesh, n1).
				WithStatusSubresource(mesh, &corev1.Pod{}, &policyv1.PodDisruptionBudget{}).
				WithInterceptorFuncs(interceptor.Funcs{
					SubResourceCreate: func(ctx context.Context, c client.Client, subresource string, obj, sub client.Object, _ ...client.SubResourceCreateOption) error {
						require.Equal(t, "eviction", subresource)
						options := sub.(*policyv1.Eviction).DeleteOptions
						require.Equal(t, obj.GetUID(), *options.Preconditions.UID)
						require.Equal(t, obj.GetResourceVersion(), *options.Preconditions.ResourceVersion)
						evicted = append(evicted, obj.GetName())
						return c.Delete(ctx, obj)
					},
				}).Build()
			r := &Controller{Client: c, APIReader: c, Mesh: client.ObjectKeyFromObject(mesh)}
			tick := func() {
				t.Helper()
				_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: r.Mesh})
				require.NoError(t, err)
			}
			podsOn := func(node string) []corev1.Pod {
				t.Helper()
				var pods corev1.PodList
				require.NoError(t, c.List(ctx, &pods, client.MatchingLabels{constants.LabelResidentMeshNodeHash: nodeHash(node)}))
				return pods.Items
			}
			setReady := func(pod corev1.Pod, since time.Time, ready bool) {
				t.Helper()
				require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(&pod), &pod))
				if pod.Spec.NodeName == "" {
					pod.Spec.NodeName = pod.Annotations[constants.AnnotationResidentMeshNode]
					require.NoError(t, c.Update(ctx, &pod))
				}
				pod.Status.PodIP = "10.1.2.3"
				status := corev1.ConditionFalse
				if ready {
					status = corev1.ConditionTrue
				}
				pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: status, LastTransitionTime: metav1.NewTime(since)}}
				require.NoError(t, c.Status().Update(ctx, &pod))
			}
			soaked := time.Now().Add(-time.Minute)

			tick()
			tick()
			original := podsOn(n1.Name)
			require.Len(t, original, 2)
			for _, pod := range original {
				require.True(t, metav1.IsControlledBy(&pod, mesh))
				term := pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0]
				require.Equal(t, []string{n1.Name}, term.MatchFields[0].Values)
				setReady(pod, soaked, true)
			}
			var budget policyv1.PodDisruptionBudget
			require.NoError(t, c.Get(ctx, client.ObjectKey{
				Namespace: mesh.Namespace, Name: replicaName(mesh.Name, n1.Name, "budget"),
			}, &budget))
			require.Equal(t, int(2-test.u), budget.Spec.MinAvailable.IntValue())
			require.NoError(t, c.Get(ctx, r.Mesh, mesh))
			mesh.Spec.Template.Spec.Containers[0].Image = "proxy:new"
			require.NoError(t, c.Update(ctx, mesh))

			if test.surge {
				tick()
				require.Len(t, podsOn(n1.Name), 3)
				require.Empty(t, evicted)
			} else {
				setReady(original[1], time.Now(), true)
				setReady(original[0], soaked, true)
				tick()
				require.Empty(t, evicted, "do not count a survivor that hasn't passed minReadySeconds")
				for _, pod := range podsOn(n1.Name) {
					setReady(pod, soaked, true)
				}
				tick()
				require.Len(t, evicted, 1)
				require.Len(t, podsOn(n1.Name), 1)
				tick()
			}

			require.NoError(t, c.Create(ctx, n2))
			tick()
			require.Empty(t, podsOn(n2.Name), "a second node cannot start while a replacement is pending")
			for _, pod := range podsOn(n1.Name) {
				if pod.Spec.Containers[0].Image == "proxy:new" {
					setReady(pod, soaked, true)
				}
			}
			tick()
			if test.surge {
				require.Len(t, evicted, 1)
				require.Len(t, podsOn(n1.Name), 2)
				require.Empty(t, podsOn(n2.Name), "finishing an overlapping slot consumes that node's rollout allowance")
			} else {
				require.Len(t, evicted, 2, "advance once the replacement has become available")
			}
		})
	}
}

func TestResidentMeshUpstreamResilience(t *testing.T) {
	mesh := &consulv1.ResidentMesh{
		ObjectMeta: metav1.ObjectMeta{Name: "resident"},
		Spec: consulv1.ResidentMeshSpec{
			ReplicasPerNode: 2,
			Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{
				Name: "proxy", Env: []corev1.EnvVar{{Name: constants.EnvResidentMeshUpstreamResilience, Value: "stale"}},
			}}}},
			Rollout: consulv1.ResidentMeshRollout{MaxUnavailablePerNode: 1, MaxNodesInParallel: 1, ProgressDeadlineSeconds: 600},
			UpstreamResilience: consulv1.ResidentMeshUpstreamResilience{
				Retries: consulv1.ResidentMeshRetries{NumRetries: ptr.To[int32](2), RetryOn: []string{"connect-failure"}},
				OutlierDetection: consulv1.ResidentMeshOutlierDetection{
					Enabled: ptr.To(true), Interval: &metav1.Duration{Duration: time.Second},
				},
			},
		},
	}
	require.NoError(t, validate(mesh))

	envValue := func() string {
		var values []string
		for _, e := range replicaSpec(mesh).Spec.Containers[0].Env {
			if e.Name == constants.EnvResidentMeshUpstreamResilience {
				values = append(values, e.Value)
			}
		}
		require.Len(t, values, 1, "controller value replaces the template's")
		return values[0]
	}
	require.JSONEq(t, `{"retries":{"numRetries":2,"retryOn":["connect-failure"]},"outlierDetection":{"enabled":true,"interval":"1s"}}`, envValue())

	before, err := podRevision(mesh)
	require.NoError(t, err)
	mesh.Spec.UpstreamResilience.Retries.NumRetries = ptr.To[int32](1)
	after, err := podRevision(mesh)
	require.NoError(t, err)
	require.NotEqual(t, before, after, "changing upstreamResilience must roll out the pods")

	bad := mesh.DeepCopy()
	bad.Spec.UpstreamResilience.OutlierDetection.Interval = &metav1.Duration{}
	require.ErrorContains(t, validate(bad), "durations must be positive")

	bad = mesh.DeepCopy()
	bad.Spec.UpstreamResilience.Retries.RetryOn = []string{"5xx"}
	require.ErrorContains(t, validate(bad), "not allowed")

	bad = mesh.DeepCopy()
	bad.Spec.Template.Spec.Containers[0].Args = []string{"-upstream-resilience={}"}
	require.ErrorContains(t, validate(bad), "spec.upstreamResilience")
}
