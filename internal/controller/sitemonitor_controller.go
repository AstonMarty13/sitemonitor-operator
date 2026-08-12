/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	monitoringv1alpha1 "github.com/AstonMarty13/sitemonitor-operator/api/v1alpha1"
)

// SiteMonitorReconciler reconciles a SiteMonitor object.
type SiteMonitorReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=monitoring.astonmarty13.dev,resources=sitemonitors,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=monitoring.astonmarty13.dev,resources=sitemonitors/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=monitoring.astonmarty13.dev,resources=sitemonitors/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=configmaps;services,verbs=get;list;watch;create;update;patch;delete

// Reconcile drives the cluster towards the state described by a SiteMonitor: a
// ConfigMap holding the sites list, a Deployment running the gocheck dashboard
// against it, and a Service in front. All three are owned by the SiteMonitor,
// so deleting it garbage-collects them.
func (r *SiteMonitorReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var sm monitoringv1alpha1.SiteMonitor
	if err := r.Get(ctx, req.NamespacedName, &sm); err != nil {
		// NotFound means the object was deleted; owned resources are cleaned up
		// by the garbage collector via their owner references.
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// gocheck reads sites.txt once at startup, so a change to the list has to
	// roll the pods. Hashing the rendered content into a pod annotation is what
	// triggers that roll; without it a sites change would sit in the ConfigMap
	// and never reach the running process.
	configHash := hashString(sitesContent(&sm))

	if err := r.reconcileConfigMap(ctx, &sm); err != nil {
		return r.failed(ctx, &sm, "ConfigMapFailed", err)
	}
	if err := r.reconcileDeployment(ctx, &sm, configHash); err != nil {
		return r.failed(ctx, &sm, "DeploymentFailed", err)
	}
	if err := r.reconcileService(ctx, &sm); err != nil {
		return r.failed(ctx, &sm, "ServiceFailed", err)
	}

	// Read back the Deployment to report real readiness rather than intent.
	var dep appsv1.Deployment
	if err := r.Get(ctx, client.ObjectKey{Name: ownedName(&sm), Namespace: sm.Namespace}, &dep); err != nil {
		return ctrl.Result{}, err
	}

	log.V(1).Info("reconciled", "sites", len(sm.Spec.Sites), "readyReplicas", dep.Status.ReadyReplicas)
	return ctrl.Result{}, r.updateStatus(ctx, &sm, dep.Status.ReadyReplicas)
}

// reconcileConfigMap creates or updates the ConfigMap holding sites.txt.
func (r *SiteMonitorReconciler) reconcileConfigMap(ctx context.Context, sm *monitoringv1alpha1.SiteMonitor) error {
	desired := desiredConfigMap(sm)
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: desired.Name, Namespace: desired.Namespace}}

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, cm, func() error {
		cm.Labels = desired.Labels
		cm.Data = desired.Data
		return controllerutil.SetControllerReference(sm, cm, r.Scheme)
	})
	return err
}

// reconcileDeployment creates or updates the Deployment running gocheck.
func (r *SiteMonitorReconciler) reconcileDeployment(ctx context.Context, sm *monitoringv1alpha1.SiteMonitor, configHash string) error {
	desired := desiredDeployment(sm, configHash)
	dep := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: desired.Name, Namespace: desired.Namespace}}

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, dep, func() error {
		dep.Labels = desired.Labels
		// Selector is immutable after creation, so only set it on create.
		if dep.CreationTimestamp.IsZero() {
			dep.Spec.Selector = desired.Spec.Selector
		}
		dep.Spec.Replicas = desired.Spec.Replicas
		dep.Spec.Template = desired.Spec.Template
		return controllerutil.SetControllerReference(sm, dep, r.Scheme)
	})
	return err
}

// reconcileService creates or updates the Service fronting the dashboard.
func (r *SiteMonitorReconciler) reconcileService(ctx context.Context, sm *monitoringv1alpha1.SiteMonitor) error {
	desired := desiredService(sm)
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: desired.Name, Namespace: desired.Namespace}}

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, svc, func() error {
		svc.Labels = desired.Labels
		svc.Spec.Selector = desired.Spec.Selector
		svc.Spec.Type = desired.Spec.Type
		// Ports are replaced wholesale, but ClusterIP is assigned by the API
		// server and must not be cleared on update.
		svc.Spec.Ports = desired.Spec.Ports
		return controllerutil.SetControllerReference(sm, svc, r.Scheme)
	})
	return err
}

// updateStatus writes the observed state back, using the status subresource.
func (r *SiteMonitorReconciler) updateStatus(ctx context.Context, sm *monitoringv1alpha1.SiteMonitor, readyReplicas int32) error {
	available := readyReplicas > 0

	desiredReplicas := *desiredDeployment(sm, "").Spec.Replicas

	sm.Status.ObservedSites = int32(len(sm.Spec.Sites)) // #nosec G115 -- MaxItems=200 in the CRD schema
	sm.Status.ReadyReplicas = readyReplicas
	sm.Status.ObservedGeneration = sm.Generation

	replicaMsg := fmt.Sprintf("%d of %d dashboard replicas ready", readyReplicas, desiredReplicas)
	if available {
		setCondition(sm, monitoringv1alpha1.ConditionAvailable, true, "DashboardReady", replicaMsg)
		setCondition(sm, monitoringv1alpha1.ConditionProgressing, false, "Settled",
			"the dashboard deployment is at its desired replica count")
	} else {
		setCondition(sm, monitoringv1alpha1.ConditionAvailable, false, "DashboardNotReady", replicaMsg)
		setCondition(sm, monitoringv1alpha1.ConditionProgressing, true, "RollingOut",
			"waiting for the dashboard deployment to become ready")
	}
	setCondition(sm, monitoringv1alpha1.ConditionDegraded, false, "ReconcileSucceeded",
		"all owned resources reconciled")

	return r.Status().Update(ctx, sm)
}

// failed records a Degraded condition and returns the error so the request is
// retried with backoff.
func (r *SiteMonitorReconciler) failed(ctx context.Context, sm *monitoringv1alpha1.SiteMonitor, reason string, cause error) (ctrl.Result, error) {
	setCondition(sm, monitoringv1alpha1.ConditionDegraded, true, reason, cause.Error())
	setCondition(sm, monitoringv1alpha1.ConditionAvailable, false, "DashboardNotReady", cause.Error())
	sm.Status.ObservedGeneration = sm.Generation

	if err := r.Status().Update(ctx, sm); err != nil && !apierrors.IsConflict(err) {
		logf.FromContext(ctx).Error(err, "recording degraded status")
	}
	return ctrl.Result{}, cause
}

// setCondition sets condition typ on sm. Reason and message are supplied by the
// caller so they always describe the state actually being recorded.
func setCondition(sm *monitoringv1alpha1.SiteMonitor, typ string, isTrue bool, reason, message string) {
	status := metav1.ConditionFalse
	if isTrue {
		status = metav1.ConditionTrue
	}
	apimeta.SetStatusCondition(&sm.Status.Conditions, metav1.Condition{
		Type:               typ,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: sm.Generation,
	})
}

func hashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

// SetupWithManager sets up the controller with the Manager. Owns() makes the
// controller re-reconcile when a resource it created is changed or deleted, so
// drift is corrected without waiting for a resync.
func (r *SiteMonitorReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&monitoringv1alpha1.SiteMonitor{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Named("sitemonitor").
		Complete(r)
}
