package controller

import (
	"context"
	"errors"
	"time"

	api "github.com/dialohq/roamvm/api/v1alpha1"
	"github.com/dialohq/roamvm/internal/state"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const checkpointFinalizer = "vm.roamvm.io/retained-disk"

type CheckpointReconciler struct {
	client.Client
	State                  state.Manager
	Namespace, VMNamespace string
	DeletionsFrom          time.Time
}

func (r *CheckpointReconciler) Record(ctx context.Context, vm *api.VirtualMachine) error {
	if vm.DeletionTimestamp != nil && vm.DeletionTimestamp.Time.Before(r.DeletionsFrom) {
		return nil
	}
	id := string(vm.UID)
	s, err := r.State.Read(ctx, id)
	if err != nil {
		return err
	}
	if vm.Status.Checkpoint == nil || s.Head.State != "Stopped" || s.Head.Owner != "" || s.Head.Checkpoint == nil ||
		*s.Head.Checkpoint != *vm.Status.Checkpoint || s.Head.Base != vm.Spec.Image {
		return errors.New("final checkpoint does not match stopped state")
	}
	cp := &api.VirtualMachineCheckpoint{
		ObjectMeta: metav1.ObjectMeta{Name: "vm-" + id, Namespace: r.Namespace, Finalizers: []string{checkpointFinalizer}},
		Spec: api.VirtualMachineCheckpointSpec{
			VMNamespace: vm.Namespace, VMName: vm.Name, VMUID: id, Image: vm.Spec.Image, Checkpoint: *s.Head.Checkpoint,
		},
	}
	if err = r.Create(ctx, cp); !apierrors.IsAlreadyExists(err) {
		return err
	}
	var existing api.VirtualMachineCheckpoint
	if err := r.Get(ctx, client.ObjectKeyFromObject(cp), &existing); err != nil {
		return err
	}
	if existing.Spec != cp.Spec || !controllerutil.ContainsFinalizer(&existing, checkpointFinalizer) {
		return errors.New("retained checkpoint identity mismatch")
	}
	return nil
}

func (r *CheckpointReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Namespace != r.Namespace {
		return ctrl.Result{}, nil
	}
	var cp api.VirtualMachineCheckpoint
	if err := r.Get(ctx, req.NamespacedName, &cp); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	spec := cp.Spec
	if !controllerutil.ContainsFinalizer(&cp, checkpointFinalizer) || spec.VMNamespace != r.VMNamespace ||
		cp.Name != "vm-"+spec.VMUID || spec.VMUID == "" {
		return ctrl.Result{}, nil
	}
	var vm api.VirtualMachine
	err := r.Get(ctx, client.ObjectKey{Namespace: spec.VMNamespace, Name: spec.VMName}, &vm)
	if err == nil && string(vm.UID) == spec.VMUID {
		return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
	}
	if client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, err
	}
	if cp.DeletionTimestamp == nil {
		if cp.Status.ExpiresAt == nil {
			expires := metav1.NewTime(time.Now().UTC().Add(7 * 24 * time.Hour))
			cp.Status.ExpiresAt = &expires
			if err := r.Status().Update(ctx, &cp); err != nil {
				return ctrl.Result{}, err
			}
		}
		if remaining := time.Until(cp.Status.ExpiresAt.Time); remaining > 0 {
			return ctrl.Result{RequeueAfter: remaining}, nil
		}
		return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, &cp, client.Preconditions{UID: &cp.UID}))
	}
	if _, err := Retire(ctx, r.Client, r.State, spec.VMUID, spec.Checkpoint.Key); err != nil {
		return ctrl.Result{}, err
	}
	controllerutil.RemoveFinalizer(&cp, checkpointFinalizer)
	return ctrl.Result{}, r.Update(ctx, &cp)
}
