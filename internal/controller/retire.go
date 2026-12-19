package controller

import (
	"context"
	"errors"

	api "github.com/dialohq/roamvm/api/v1alpha1"
	"github.com/dialohq/roamvm/internal/state"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func Retire(ctx context.Context, c client.Reader, m state.Manager, id, key string) (state.Session, error) {
	var vms api.VirtualMachineList
	if err := c.List(ctx, &vms); err != nil {
		return state.Session{}, err
	}
	for i := range vms.Items {
		vm := &vms.Items[i]
		if string(vm.UID) == id || (vm.Status.Checkpoint != nil && vm.Status.Checkpoint.Key == key) {
			return state.Session{}, errors.New("VM or checkpoint reference still exists")
		}
	}
	references := func(obj metav1.Object) bool {
		for _, owner := range obj.GetOwnerReferences() {
			if string(owner.UID) == id {
				return true
			}
		}
		return obj.GetLabels()[Label] == id
	}
	var pods core.PodList
	if err := c.List(ctx, &pods); err != nil {
		return state.Session{}, err
	}
	for i := range pods.Items {
		if references(&pods.Items[i]) {
			return state.Session{}, errors.New("VM pod still exists")
		}
	}
	var claims core.PersistentVolumeClaimList
	if err := c.List(ctx, &claims); err != nil {
		return state.Session{}, err
	}
	for i := range claims.Items {
		if references(&claims.Items[i]) {
			return state.Session{}, errors.New("VM claim still exists")
		}
	}
	return m.Retire(ctx, id, key)
}
