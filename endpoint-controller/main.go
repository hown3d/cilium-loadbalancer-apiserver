package main

import (
	"context"
	"fmt"
	"os"
	"slices"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/manager/signals"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func main() {
	if err := run(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func run() error {
	logf.SetLogger(zap.New(zap.UseDevMode(true)))
	restCfg := config.GetConfigOrDie()
	mgr, err := manager.New(restCfg, manager.Options{})
	if err != nil {
		return err
	}
	if err := (&reconciler{}).AddToManager(mgr); err != nil {
		return err
	}
	return mgr.Start(signals.SetupSignalHandler())
}

type reconciler struct {
	c client.Client
}

func (r *reconciler) AddToManager(mgr manager.Manager) error {
	if r.c == nil {
		r.c = mgr.GetClient()
	}
	apiserverPodPredicate, err := apiserverPodCreatedPredicate()
	if err != nil {
		return err
	}
	return builder.
		ControllerManagedBy(mgr).
		Named("apiserver").
		WithOptions(controller.Options{
			MaxConcurrentReconciles: 1,
		}).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(mapPodToNode()), builder.WithPredicates(apiserverPodPredicate)).
		For(&corev1.Node{}, builder.WithPredicates(nodeAddressChangedPredicate())).
		Complete(r)
}

func mapPodToNode() handler.MapFunc {
	return func(_ context.Context, obj client.Object) []reconcile.Request {
		pod, ok := obj.(*corev1.Pod)
		if !ok {
			return []reconcile.Request{}
		}
		return []reconcile.Request{{
			NamespacedName: types.NamespacedName{
				Name: pod.Spec.NodeName,
			},
		}}
	}
}

// Reconcile implements reconcile.TypedReconciler.
func (r *reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)
	log.V(1).Info("reconcile")

	node := &corev1.Node{}
	if err := r.c.Get(ctx, req.NamespacedName, node); err != nil {
		return reconcile.Result{}, err
	}

	nodeInternalAddress := internalIP(node)
	if nodeInternalAddress == "" {
		return reconcile.Result{}, fmt.Errorf("internal IP of node %s not found", node.Name)
	}

	endpointSlice := apiserverEndpointSlice()
	// TODO: handle node gone
	opRes, err := controllerutil.CreateOrUpdate(ctx, r.c, endpointSlice, func() error {
		for i, endpoint := range endpointSlice.Endpoints {
			if !slices.Contains(endpoint.Addresses, nodeInternalAddress) {
				endpointSlice.Endpoints[i].Addresses = append(endpointSlice.Endpoints[i].Addresses, nodeInternalAddress)
			}
		}
		return nil
	})
	if err != nil {
		return reconcile.Result{}, err
	}
	log.Info("endpoint slice", "operation", opRes)

	return reconcile.Result{}, nil
}

func apiserverEndpointSlice() *discoveryv1.EndpointSlice {
	return &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "kubernetes-api-external",
			Namespace: metav1.NamespaceSystem,
			Labels: map[string]string{
				"kubernetes.io/service-name": "kubernetes-api-external",
			},
		},
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports: []discoveryv1.EndpointPort{
			{
				Name:     ptr.To("https"),
				Protocol: ptr.To(corev1.ProtocolTCP),
				Port:     ptr.To[int32](6443),
			},
		},
	}
}

func nodeAddressChangedPredicate() predicate.Funcs {
	return predicate.Funcs{
		UpdateFunc: func(e event.TypedUpdateEvent[client.Object]) bool {
			oldNode := e.ObjectOld.(*corev1.Node)
			newNode := e.ObjectNew.(*corev1.Node)
			return internalIP(oldNode) != internalIP(newNode)
		},
		GenericFunc: func(event.TypedGenericEvent[client.Object]) bool {
			return false
		},
		CreateFunc: func(event.TypedCreateEvent[client.Object]) bool {
			return true
		},
		DeleteFunc: func(event.TypedDeleteEvent[client.Object]) bool {
			return false
		},
	}
}

func apiserverPodCreatedPredicate() (predicate.Funcs, error) {
	selector, err := metav1.LabelSelectorAsSelector(&metav1.LabelSelector{
		MatchLabels: map[string]string{
			"component": "kube-apiserver",
			"tier":      "control-plane",
		},
	})
	if err != nil {
		return predicate.Funcs{}, err
	}
	return predicate.Funcs{
		UpdateFunc: func(e event.TypedUpdateEvent[client.Object]) bool {
			return false
		},
		GenericFunc: func(event.TypedGenericEvent[client.Object]) bool {
			return false
		},
		DeleteFunc: func(event.TypedDeleteEvent[client.Object]) bool {
			return false
		},
		CreateFunc: func(e event.TypedCreateEvent[client.Object]) bool {
			pod, ok := e.Object.(*corev1.Pod)
			if !ok {
				return false
			}
			return selector.Matches(labels.Set(pod.GetLabels()))
		},
	}, nil
}

func internalIP(node *corev1.Node) string {
	var ip string
	for _, addr := range node.Status.Addresses {
		if addr.Type == corev1.NodeInternalIP {
			ip = addr.Address
		}
	}
	return ip
}
