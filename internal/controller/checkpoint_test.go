package controller

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	api "github.com/dialohq/roamvm/api/v1alpha1"
	"github.com/dialohq/roamvm/internal/state"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type retainedStore struct {
	state.Store
	deleted string
	err     error
}

func (s *retainedStore) Delete(_ context.Context, key string) error {
	if s.err == nil {
		s.deleted = key
	}
	return s.err
}

func TestFinalCheckpointLifetime(t *testing.T) {
	for _, manual := range []bool{false, true} {
		t.Run(map[bool]string{true: "explicit", false: "expired"}[manual], func(t *testing.T) {
			ctx := t.Context()
			r, vm := setup(t)
			vm.Status.PodName = ""
			vm.Status.Phase = "Stopped"
			key := "vm/vm-uid/overlay/00000000000000000001-00000000000000000001-" + strings.Repeat("a", 64) + ".qcow2"
			vm.Status.Checkpoint = &api.Checkpoint{Generation: 1, Key: key, SHA256: strings.Repeat("a", 64), Size: 1024}
			head, err := json.Marshal(state.Head{Schema: 1, VMID: string(vm.UID), Base: vm.Spec.Image, Epoch: 1, State: "Stopped", Checkpoint: vm.Status.Checkpoint})
			require.NoError(t, err)
			cm := &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "roamvm-vm-uid", Namespace: "records"}, Data: map[string]string{"head.json": string(head)}}
			c := fake.NewClientBuilder().WithScheme(r.Scheme).WithStatusSubresource(&api.VirtualMachine{}, &api.VirtualMachineCheckpoint{}).WithObjects(vm, cm).Build()
			objects := &retainedStore{}
			manager := state.Manager{Store: &state.Kubernetes{Client: c, Namespace: "records", Objects: objects}}
			rc := &CheckpointReconciler{Client: c, State: manager, Namespace: "records", VMNamespace: vm.Namespace}
			r.Client, r.Retention = c, rc
			require.NoError(t, rc.Record(ctx, vm))
			req := ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "records", Name: "vm-vm-uid"}}
			reconcile := func() ctrl.Result {
				t.Helper()
				res, err := rc.Reconcile(ctx, req)
				require.NoError(t, err)
				return res
			}
			reconcile()
			var cp api.VirtualMachineCheckpoint
			require.NoError(t, c.Get(ctx, req.NamespacedName, &cp))
			require.Nil(t, cp.Status.ExpiresAt)
			require.Empty(t, cp.OwnerReferences)
			require.NoError(t, c.Delete(ctx, vm))
			_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(vm)})
			require.NoError(t, err)
			require.True(t, apierrors.IsNotFound(c.Get(ctx, client.ObjectKeyFromObject(vm), &api.VirtualMachine{})))
			require.InDelta(t, 7*24*3600, reconcile().RequeueAfter.Seconds(), 2)
			require.NoError(t, c.Get(ctx, req.NamespacedName, &cp))
			if manual {
				require.NoError(t, c.Delete(ctx, &cp))
			} else {
				expired := metav1.NewTime(time.Now().Add(-time.Hour))
				cp.Status.ExpiresAt = &expired
				require.NoError(t, c.Status().Update(ctx, &cp))
				reconcile()
			}
			require.Empty(t, objects.deleted)
			objects.err = errors.New("store offline")
			_, err = rc.Reconcile(ctx, req)
			require.ErrorIs(t, err, objects.err)
			var pending api.VirtualMachineCheckpoint
			require.NoError(t, c.Get(ctx, req.NamespacedName, &pending))
			require.Contains(t, pending.Finalizers, checkpointFinalizer)
			objects.err = nil
			reconcile()
			require.Equal(t, key, objects.deleted)
			require.True(t, apierrors.IsNotFound(c.Get(ctx, req.NamespacedName, &cp)))
			session, err := manager.Read(ctx, string(vm.UID))
			require.NoError(t, err)
			require.Equal(t, "Retired", session.Head.State)
			require.Nil(t, session.Head.Checkpoint)
		})
	}
}

func TestRetireRejectsLiveReferences(t *testing.T) {
	r, vm := setup(t)
	ctx := t.Context()
	id := string(vm.UID)
	_, err := Retire(ctx, r.Client, state.Manager{}, id, "disk")
	require.ErrorContains(t, err, "reference")
	uid := "deleted-vm"
	pod := &core.Pod{ObjectMeta: metav1.ObjectMeta{Name: "worker", Namespace: vm.Namespace, Labels: map[string]string{Label: uid}}}
	require.NoError(t, r.Create(ctx, pod))
	_, err = Retire(ctx, r.Client, state.Manager{}, uid, "disk")
	require.ErrorContains(t, err, "pod still exists")
	require.NoError(t, r.Delete(ctx, pod))
	claim := &core.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "retained", Namespace: vm.Namespace, OwnerReferences: []metav1.OwnerReference{{UID: "deleted-vm"}}}}
	require.NoError(t, r.Create(ctx, claim))
	_, err = Retire(ctx, r.Client, state.Manager{}, uid, "disk")
	require.ErrorContains(t, err, "claim still exists")
}
