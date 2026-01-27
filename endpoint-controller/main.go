package main

import (
	"context"
	"fmt"
	"os"
	"slices"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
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
	return builder.
		ControllerManagedBy(mgr).
		Named("apiserver").
		WithOptions(controller.Options{
			MaxConcurrentReconciles: 1,
		}).
		For(&discoveryv1.EndpointSlice{}, builder.WithPredicates(apiserverEndpointSlicePredicate())).
		Complete(r)
}

// Reconcile implements reconcile.TypedReconciler.
func (r *reconciler) Reconcile(ctx context.Context, req reconcile.Request) (reconcile.Result, error) {
	log := logf.FromContext(ctx)
	log.V(1).Info("reconcile")

	es := &discoveryv1.EndpointSlice{}
	if err := r.c.Get(ctx, req.NamespacedName, es); err != nil {
		return reconcile.Result{}, err
	}

	selector, err := metav1.LabelSelectorAsSelector(&metav1.LabelSelector{
		MatchExpressions: []metav1.LabelSelectorRequirement{
			{
				Key:      "node-role.kubernetes.io/control-plane",
				Operator: metav1.LabelSelectorOpExists,
				Values:   []string{},
			},
		},
	})
	if err != nil {
		return reconcile.Result{}, fmt.Errorf("building control plane selector: %w", err)
	}
	nodes := &corev1.NodeList{}
	if err := r.c.List(ctx, nodes, client.MatchingLabelsSelector{selector}); err != nil {
		return reconcile.Result{}, err
	}

	nodeIPMap := make(map[string]string, len(nodes.Items))
	for _, node := range nodes.Items {
		ip := findNodeInternalIP(&node)
		if ip == nil {
			continue
		}
		nodeIPMap[*ip] = node.Name
	}

	for i, ep := range es.Endpoints {
		for _, address := range ep.Addresses {
			nodeName, ok := nodeIPMap[address]
			if !ok {
				continue
			}
			es.Endpoints[i].NodeName = &nodeName
		}
	}

	externalAPIServerEndpointSlice := apiserverEndpointSlice()
	opRes, err := controllerutil.CreateOrUpdate(ctx, r.c, externalAPIServerEndpointSlice, func() error {
		externalAPIServerEndpointSlice.Endpoints = es.Endpoints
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

func apiserverEndpointSlicePredicate() predicate.Funcs {
	return predicate.Funcs{
		UpdateFunc: func(e event.TypedUpdateEvent[client.Object]) bool {
			if !isKubernetesEndpointSlice(e.ObjectNew) {
				return false
			}
			oldEdpointSlice := e.ObjectOld.(*discoveryv1.EndpointSlice)
			newEndpointSlice := e.ObjectNew.(*discoveryv1.EndpointSlice)
			return !slices.EqualFunc(oldEdpointSlice.Endpoints, newEndpointSlice.Endpoints, func(e1 discoveryv1.Endpoint, e2 discoveryv1.Endpoint) bool {
				return slices.Equal(e1.Addresses, e2.Addresses)
			})
		},
		GenericFunc: func(event.TypedGenericEvent[client.Object]) bool {
			return false
		},
		DeleteFunc: func(event.TypedDeleteEvent[client.Object]) bool {
			return false
		},
		CreateFunc: func(e event.TypedCreateEvent[client.Object]) bool {
			return isKubernetesEndpointSlice(e.Object)
		},
	}
}

func isKubernetesEndpointSlice(obj client.Object) bool {
	return obj.GetName() == "kubernetes" && obj.GetNamespace() == "default"
}

func findNodeInternalIP(node *corev1.Node) *string {
	idx := slices.IndexFunc(node.Status.Addresses, func(address corev1.NodeAddress) bool {
		return address.Type == corev1.NodeInternalIP
	})
	if idx == -1 {
		return nil
	}
	address := node.Status.Addresses[idx]
	return &address.Address
}
