// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package residentmesh

import (
	"context"
	"fmt"
	"sort"
	"time"

	consulv1 "github.com/hashicorp/consul-k8s/control-plane/api/v1alpha1"
	"github.com/hashicorp/consul-k8s/control-plane/connect-inject/constants"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const retryInterval = 2 * time.Second

// Controller manages the node proxies for one release.
type Controller struct {
	client.Client
	APIReader client.Reader
	Mesh      types.NamespacedName
}

func (r *Controller) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&consulv1.ResidentMesh{}).
		Owns(&corev1.Pod{}).
		Owns(&policyv1.PodDisruptionBudget{}).
		Watches(&corev1.Node{}, handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
			return []reconcile.Request{{NamespacedName: r.Mesh}}
		})).
		Complete(r)
}

func (r *Controller) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.NamespacedName != r.Mesh {
		return ctrl.Result{}, nil
	}
	// Use uncached reads to account for deletions and evictions since the last reconcile.
	mesh := &consulv1.ResidentMesh{}
	if err := r.APIReader.Get(ctx, req.NamespacedName, mesh); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if mesh.DeletionTimestamp != nil {
		// The garbage collector removes owned pods and budgets, even if Helm removes
		// connect-inject before the pods finish draining.
		return ctrl.Result{}, nil
	}
	if err := validate(mesh); err != nil {
		return ctrl.Result{}, err
	}
	revision, err := podRevision(mesh)
	if err != nil {
		return ctrl.Result{}, err
	}
	var nodes corev1.NodeList
	if err := r.APIReader.List(ctx, &nodes); err != nil {
		return ctrl.Result{}, err
	}
	var pods corev1.PodList
	if err := r.APIReader.List(ctx, &pods, client.InNamespace(mesh.Namespace),
		client.MatchingLabels{constants.LabelResidentMeshName: mesh.Name}); err != nil {
		return ctrl.Result{}, err
	}
	var budgets policyv1.PodDisruptionBudgetList
	if err := r.APIReader.List(ctx, &budgets, client.InNamespace(mesh.Namespace),
		client.MatchingLabels{constants.LabelResidentMeshName: mesh.Name}); err != nil {
		return ctrl.Result{}, err
	}
	eligible := map[string]*nodeState{}
	template := replicaSpec(mesh)
	for i := range nodes.Items {
		node := &nodes.Items[i]
		if nodeEligible(template, node) {
			eligible[node.Name] = &nodeState{node: node}
		}
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if !metav1.IsControlledBy(pod, mesh) {
			continue
		}
		name := pod.Annotations[constants.AnnotationResidentMeshNode]
		if state := eligible[name]; state != nil {
			state.pods = append(state.pods, pod)
		} else if pod.DeletionTimestamp == nil {
			// Removing a node from the mesh is a teardown, not a rolling update.
			if err := r.deletePod(ctx, pod); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	for i := range budgets.Items {
		budget := &budgets.Items[i]
		if !metav1.IsControlledBy(budget, mesh) {
			continue
		}
		if state := eligible[budget.Annotations[constants.AnnotationResidentMeshNode]]; state != nil {
			state.budget = budget
		} else if err := r.Delete(ctx, budget, client.Preconditions{UID: &budget.UID}); client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, err
		}
	}

	now := time.Now()
	states := make([]*nodeState, 0, len(eligible))
	progressing := 0
	stalled := false
	for _, state := range eligible {
		state.observe(mesh, revision, now)
		states = append(states, state)
		if state.inFlight {
			progressing++
		}
		stalled = stalled || state.stalled
	}
	sort.Slice(states, func(i, j int) bool { return states[i].node.Name < states[j].node.Name })

	for _, state := range states {
		if err := r.reconcileBudget(ctx, mesh, state); err != nil {
			return ctrl.Result{}, err
		}
		// Do not repopulate a cordoned node while it is being drained.
		if state.node.Spec.Unschedulable {
			continue
		}
		canStart := !stalled && (state.inFlight || progressing < int(mesh.Spec.Rollout.MaxNodesInParallel))
		acted, err := r.reconcileNode(ctx, mesh, state, revision, canStart, now)
		if err != nil {
			return ctrl.Result{}, err
		}
		if acted && !state.inFlight {
			progressing++
		}
	}
	old := mesh.DeepCopy()
	setStatus(mesh, states, revision, stalled)
	if !apiequality.Semantic.DeepEqual(old.Status, mesh.Status) {
		if err := r.Status().Update(ctx, mesh); err != nil {
			return ctrl.Result{}, err
		}
	}
	if mesh.Status.NodesUpdated != mesh.Status.DesiredNodes {
		return ctrl.Result{RequeueAfter: retryInterval}, nil
	}
	return ctrl.Result{}, nil
}

func (r *Controller) reconcileNode(ctx context.Context, mesh *consulv1.ResidentMesh, state *nodeState, revision string, canStart bool, now time.Time) (bool, error) {
	desired := int(mesh.Spec.ReplicasPerNode)
	for _, pod := range state.pods {
		if pod.DeletionTimestamp == nil && terminal(pod) {
			return true, r.deletePod(ctx, pod)
		}
	}
	for slot := 0; slot < desired; slot++ {
		if len(state.slots[slot]) == 0 {
			// Restore partially populated nodes even when the rollout is paused or stalled.
			if len(state.pods) == 0 && !canStart {
				return false, nil
			}
			return true, r.createReplica(ctx, mesh, state.node, slot, revision)
		}
	}
	if mesh.Spec.Paused || state.waiting || !canStart {
		return false, nil
	}
	// Try to free surplus slots first, but allow a surge if an unavailable
	// survivor means that even a surplus ready pod cannot yet be removed.
	for _, pod := range state.pods {
		slot := podSlot(pod)
		if slot >= desired || (pod.Labels[constants.LabelResidentMeshRevision] != revision && len(state.slots[slot]) > 1) {
			if budgetAllows(mesh, state.available, available(mesh, state.node, pod, now)) {
				return r.evictReplica(ctx, mesh, state, pod, now)
			}
		}
	}
	for _, pod := range state.pods {
		if podSlot(pod) >= desired || hasRevision(state.slots[podSlot(pod)], revision) {
			continue
		}
		if len(state.pods) < desired+int(mesh.Spec.Rollout.MaxSurgePerNode) {
			return true, r.createReplica(ctx, mesh, state.node, podSlot(pod), revision)
		}
		return r.evictReplica(ctx, mesh, state, pod, now)
	}
	return false, nil
}

func hasRevision(pods []*corev1.Pod, revision string) bool {
	for _, pod := range pods {
		if pod.Labels[constants.LabelResidentMeshRevision] == revision {
			return true
		}
	}
	return false
}

func (r *Controller) deletePod(ctx context.Context, pod *corev1.Pod) error {
	return client.IgnoreNotFound(r.Delete(ctx, pod, client.Preconditions{UID: &pod.UID}))
}

func (r *Controller) evictReplica(ctx context.Context, mesh *consulv1.ResidentMesh, state *nodeState, pod *corev1.Pod, now time.Time) (bool, error) {
	if state.budget == nil || state.budget.Status.ObservedGeneration != state.budget.Generation ||
		!budgetAllows(mesh, state.available, available(mesh, state.node, pod, now)) {
		return false, nil
	}
	// A PDB serializes this request with other eviction API callers, such as kubectl drain.
	eviction := &policyv1.Eviction{
		ObjectMeta: metav1.ObjectMeta{Name: pod.Name, Namespace: pod.Namespace},
		DeleteOptions: &metav1.DeleteOptions{
			Preconditions: &metav1.Preconditions{UID: &pod.UID, ResourceVersion: &pod.ResourceVersion},
		},
	}
	if err := r.SubResource("eviction").Create(ctx, pod, eviction); err != nil {
		if apierrors.IsTooManyRequests(err) || apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func budgetAllows(mesh *consulv1.ResidentMesh, ready int, deletingReady bool) bool {
	if deletingReady {
		ready--
	}
	return ready >= minAvailable(mesh)
}

func minAvailable(mesh *consulv1.ResidentMesh) int {
	return int(mesh.Spec.ReplicasPerNode - mesh.Spec.Rollout.MaxUnavailablePerNode)
}

func (r *Controller) reconcileBudget(ctx context.Context, mesh *consulv1.ResidentMesh, state *nodeState) error {
	if state.budget != nil {
		old := state.budget.DeepCopy()
		state.budget.Spec.MinAvailable = ptr.To(intstr.FromInt(minAvailable(mesh)))
		if !apiequality.Semantic.DeepEqual(old.Spec, state.budget.Spec) {
			return r.Patch(ctx, state.budget, client.MergeFromWithOptions(old, client.MergeFromWithOptimisticLock{}))
		}
		return nil
	}
	match := map[string]string{
		constants.LabelResidentMeshName:     mesh.Name,
		constants.LabelResidentMeshNodeHash: nodeHash(state.node.Name),
	}
	budget := &policyv1.PodDisruptionBudget{
		ObjectMeta: metav1.ObjectMeta{
			Name:        replicaName(mesh.Name, state.node.Name, "budget"),
			Namespace:   mesh.Namespace,
			Labels:      match,
			Annotations: map[string]string{constants.AnnotationResidentMeshNode: state.node.Name},
		},
		Spec: policyv1.PodDisruptionBudgetSpec{
			MinAvailable: ptr.To(intstr.FromInt(minAvailable(mesh))),
			Selector:     &metav1.LabelSelector{MatchLabels: match},
		},
	}
	if err := controllerutil.SetControllerReference(mesh, budget, r.Scheme(), controllerutil.WithBlockOwnerDeletion(false)); err != nil {
		return err
	}
	return r.Create(ctx, budget)
}

type nodeState struct {
	node      *corev1.Node
	pods      []*corev1.Pod
	budget    *policyv1.PodDisruptionBudget
	slots     map[int][]*corev1.Pod
	available int
	updated   int
	inFlight  bool
	waiting   bool
	stalled   bool
}

func (s *nodeState) observe(mesh *consulv1.ResidentMesh, revision string, now time.Time) {
	s.slots = make(map[int][]*corev1.Pod)
	sort.Slice(s.pods, func(i, j int) bool {
		if a, b := podSlot(s.pods[i]), podSlot(s.pods[j]); a != b {
			return a < b
		}
		return s.pods[i].Name < s.pods[j].Name
	})
	for _, pod := range s.pods {
		slot := podSlot(pod)
		s.slots[slot] = append(s.slots[slot], pod)
		ready := available(mesh, s.node, pod, now)
		if ready {
			s.available++
		}
		if pod.DeletionTimestamp != nil {
			s.waiting = true
		} else if pod.Labels[constants.LabelResidentMeshRevision] == revision && slot < int(mesh.Spec.ReplicasPerNode) {
			if ready {
				s.updated++
			} else {
				s.waiting = true
				s.stalled = s.stalled || (!pod.CreationTimestamp.IsZero() &&
					now.Sub(pod.CreationTimestamp.Time) >= time.Duration(mesh.Spec.Rollout.ProgressDeadlineSeconds)*time.Second)
			}
		}
	}
	desired := int(mesh.Spec.ReplicasPerNode)
	s.inFlight = s.waiting || (s.updated > 0 && s.updated < desired)
	if len(s.pods) > 0 {
		for slot := 0; slot < desired; slot++ {
			s.inFlight = s.inFlight || len(s.slots[slot]) != 1
		}
	}
}

func setStatus(mesh *consulv1.ResidentMesh, states []*nodeState, revision string, stalled bool) {
	status := consulv1.ResidentMeshStatus{
		ObservedGeneration: mesh.Generation,
		TargetRevision:     revision,
		DesiredNodes:       int32(len(states)),
		Conditions:         mesh.Status.Conditions,
	}
	status.Replicas.Desired = status.DesiredNodes * mesh.Spec.ReplicasPerNode
	for _, state := range states {
		status.Replicas.Ready += int32(min(state.available, int(mesh.Spec.ReplicasPerNode)))
		status.Replicas.Updated += int32(state.updated)
		if state.available >= minAvailable(mesh) {
			status.NodesAvailable++
		}
		if int32(state.updated) == mesh.Spec.ReplicasPerNode && len(state.pods) == int(mesh.Spec.ReplicasPerNode) {
			status.NodesUpdated++
		} else if len(status.Nodes) < 50 {
			phase := consulv1.ResidentMeshNodePhaseRollingOut
			switch {
			case state.stalled, state.node.Spec.Unschedulable, mesh.Spec.Paused:
				phase = consulv1.ResidentMeshNodePhaseBlocked
			case state.available < minAvailable(mesh):
				phase = consulv1.ResidentMeshNodePhaseDegraded
			}
			status.Nodes = append(status.Nodes, consulv1.ResidentMeshNodeStatus{
				Name: state.node.Name, Ready: int32(state.available), Updated: int32(state.updated), Phase: phase,
			})
		}
	}
	status.Replicas.Unavailable = status.Replicas.Desired - status.Replicas.Ready
	condition := func(kind string, ok bool, reason, message string) {
		value := metav1.ConditionFalse
		if ok {
			value = metav1.ConditionTrue
		}
		meta.SetStatusCondition(&status.Conditions, metav1.Condition{
			Type: kind, Status: value, ObservedGeneration: mesh.Generation, Reason: reason, Message: message,
		})
	}
	ready := status.NodesAvailable == status.DesiredNodes
	reason := "PerNodeBudgetMet"
	if !ready {
		reason = "InsufficientReadyReplicas"
	}
	message := fmt.Sprintf("%d of %d eligible nodes meet the per-node availability budget", status.NodesAvailable, status.DesiredNodes)
	condition(consulv1.ResidentMeshConditionAvailable, ready, reason, message)
	condition(consulv1.ResidentMeshConditionDegraded, !ready, reason, message)
	switch {
	case stalled:
		condition(consulv1.ResidentMeshConditionProgressing, false, "ProgressDeadlineExceeded", "A target replica has not become available before the deadline")
	case status.NodesUpdated == status.DesiredNodes:
		condition(consulv1.ResidentMeshConditionProgressing, false, "Complete", "All eligible nodes are updated")
	case mesh.Spec.Paused:
		condition(consulv1.ResidentMeshConditionProgressing, false, "Paused", "Planned replacements are paused")
	default:
		condition(consulv1.ResidentMeshConditionProgressing, true, "Reconciling", "Reconciling node proxies")
	}
	mesh.Status = status
}
