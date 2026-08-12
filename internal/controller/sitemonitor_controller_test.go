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
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	monitoringv1alpha1 "github.com/AstonMarty13/sitemonitor-operator/api/v1alpha1"
)

var _ = Describe("SiteMonitor controller", func() {
	const (
		namespace  = "default"
		exampleURL = "https://example.com"
	)

	var (
		reconciler *SiteMonitorReconciler
		counter    int
	)

	BeforeEach(func() {
		reconciler = &SiteMonitorReconciler{
			Client: k8sClient,
			Scheme: k8sClient.Scheme(),
		}
		counter++
	})

	// newName keeps each spec on its own object so they cannot interfere.
	newName := func() string {
		return fmt.Sprintf("sm-%d-%d", counter, time.Now().UnixNano()%100000)
	}

	// createSiteMonitor applies a SiteMonitor and schedules its removal.
	createSiteMonitor := func(name string, spec monitoringv1alpha1.SiteMonitorSpec) *monitoringv1alpha1.SiteMonitor {
		sm := &monitoringv1alpha1.SiteMonitor{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec:       spec,
		}
		Expect(k8sClient.Create(ctx, sm)).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(context.Background(), sm)
		})
		return sm
	}

	reconcile := func(name string) error {
		_, err := reconciler.Reconcile(ctx, ctrl.Request{
			NamespacedName: types.NamespacedName{Name: name, Namespace: namespace},
		})
		return err
	}

	key := func(name string) client.ObjectKey {
		return client.ObjectKey{Name: name, Namespace: namespace}
	}

	Context("when a SiteMonitor is created", func() {
		It("creates a ConfigMap, Deployment and Service owned by it", func() {
			name := newName()
			sm := createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites: []string{exampleURL, "https://github.com"},
			})

			Expect(reconcile(name)).To(Succeed())

			By("writing the sites list into a ConfigMap")
			var cm corev1.ConfigMap
			Expect(k8sClient.Get(ctx, key(name), &cm)).To(Succeed())
			Expect(cm.Data).To(HaveKey(sitesKey))
			Expect(cm.Data[sitesKey]).To(ContainSubstring(exampleURL))
			Expect(cm.Data[sitesKey]).To(ContainSubstring("https://github.com"))

			By("creating a Deployment that mounts it")
			var dep appsv1.Deployment
			Expect(k8sClient.Get(ctx, key(name), &dep)).To(Succeed())
			Expect(dep.Spec.Template.Spec.Containers).To(HaveLen(1))
			Expect(dep.Spec.Template.Spec.Volumes).To(HaveLen(1))
			Expect(dep.Spec.Template.Spec.Volumes[0].ConfigMap.Name).To(Equal(name))

			By("creating a Service targeting the dashboard port")
			var svc corev1.Service
			Expect(k8sClient.Get(ctx, key(name), &svc)).To(Succeed())
			Expect(svc.Spec.Ports).To(HaveLen(1))
			Expect(svc.Spec.Ports[0].Port).To(Equal(int32(dashboardPort)))

			By("setting an owner reference on all three so deletion cascades")
			for _, obj := range []client.Object{&cm, &dep, &svc} {
				refs := obj.GetOwnerReferences()
				Expect(refs).To(HaveLen(1), "expected exactly one owner reference")
				Expect(refs[0].Kind).To(Equal("SiteMonitor"))
				Expect(refs[0].Name).To(Equal(sm.Name))
				Expect(refs[0].Controller).ToNot(BeNil())
				Expect(*refs[0].Controller).To(BeTrue())
			}
		})

		It("applies the spec's interval, timeout, replicas and image", func() {
			name := newName()
			createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites:    []string{exampleURL},
				Interval: &metav1.Duration{Duration: 90 * time.Second},
				Timeout:  &metav1.Duration{Duration: 3 * time.Second},
				Replicas: ptr(int32(2)),
				Image:    "ghcr.io/example/gocheck:v1.2.3",
			})

			Expect(reconcile(name)).To(Succeed())

			var dep appsv1.Deployment
			Expect(k8sClient.Get(ctx, key(name), &dep)).To(Succeed())

			Expect(*dep.Spec.Replicas).To(Equal(int32(2)))
			container := dep.Spec.Template.Spec.Containers[0]
			Expect(container.Image).To(Equal("ghcr.io/example/gocheck:v1.2.3"))
			args := strings.Join(container.Args, " ")
			Expect(args).To(ContainSubstring("-interval 1m30s"))
			Expect(args).To(ContainSubstring("-timeout 3s"))
		})

		It("runs the dashboard as a hardened, non-root container", func() {
			name := newName()
			createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites: []string{exampleURL},
			})
			Expect(reconcile(name)).To(Succeed())

			var dep appsv1.Deployment
			Expect(k8sClient.Get(ctx, key(name), &dep)).To(Succeed())

			sc := dep.Spec.Template.Spec.Containers[0].SecurityContext
			Expect(sc).ToNot(BeNil())
			Expect(*sc.RunAsNonRoot).To(BeTrue())
			Expect(*sc.ReadOnlyRootFilesystem).To(BeTrue())
			Expect(*sc.AllowPrivilegeEscalation).To(BeFalse())
			Expect(sc.Capabilities.Drop).To(ContainElement(corev1.Capability("ALL")))
		})
	})

	Context("when reconciling repeatedly", func() {
		It("is idempotent: a second pass changes nothing", func() {
			name := newName()
			createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites: []string{exampleURL},
			})

			Expect(reconcile(name)).To(Succeed())
			var first appsv1.Deployment
			Expect(k8sClient.Get(ctx, key(name), &first)).To(Succeed())

			Expect(reconcile(name)).To(Succeed())
			var second appsv1.Deployment
			Expect(k8sClient.Get(ctx, key(name), &second)).To(Succeed())

			// A no-op reconcile must not bump resourceVersion; if it does, the
			// controller is writing on every pass and will hot-loop in a real
			// cluster because its own writes trigger new events.
			Expect(second.ResourceVersion).To(Equal(first.ResourceVersion),
				"reconcile is not idempotent: the Deployment was rewritten")
		})
	})

	Context("when the spec changes", func() {
		It("updates the ConfigMap and rolls the pods via the config hash", func() {
			name := newName()
			sm := createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites: []string{exampleURL},
			})
			Expect(reconcile(name)).To(Succeed())

			var before appsv1.Deployment
			Expect(k8sClient.Get(ctx, key(name), &before)).To(Succeed())
			hashBefore := before.Spec.Template.Annotations[configHashAnnotation]
			Expect(hashBefore).ToNot(BeEmpty())

			By("adding a site")
			Expect(k8sClient.Get(ctx, key(name), sm)).To(Succeed())
			sm.Spec.Sites = append(sm.Spec.Sites, "https://wikipedia.org")
			Expect(k8sClient.Update(ctx, sm)).To(Succeed())
			Expect(reconcile(name)).To(Succeed())

			var cm corev1.ConfigMap
			Expect(k8sClient.Get(ctx, key(name), &cm)).To(Succeed())
			Expect(cm.Data[sitesKey]).To(ContainSubstring("https://wikipedia.org"))

			By("changing the pod template hash so the Deployment rolls")
			var after appsv1.Deployment
			Expect(k8sClient.Get(ctx, key(name), &after)).To(Succeed())
			Expect(after.Spec.Template.Annotations[configHashAnnotation]).ToNot(Equal(hashBefore),
				"the config hash did not change: gocheck reads sites.txt at startup, "+
					"so the pods would keep serving the old list")
		})

		It("scales the Deployment when replicas change", func() {
			name := newName()
			sm := createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites:    []string{exampleURL},
				Replicas: ptr(int32(1)),
			})
			Expect(reconcile(name)).To(Succeed())

			Expect(k8sClient.Get(ctx, key(name), sm)).To(Succeed())
			sm.Spec.Replicas = ptr(int32(3))
			Expect(k8sClient.Update(ctx, sm)).To(Succeed())
			Expect(reconcile(name)).To(Succeed())

			var dep appsv1.Deployment
			Expect(k8sClient.Get(ctx, key(name), &dep)).To(Succeed())
			Expect(*dep.Spec.Replicas).To(Equal(int32(3)))
		})
	})

	Context("when an owned resource drifts", func() {
		It("restores a manually edited ConfigMap", func() {
			name := newName()
			createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites: []string{exampleURL},
			})
			Expect(reconcile(name)).To(Succeed())

			By("someone editing the ConfigMap by hand")
			var cm corev1.ConfigMap
			Expect(k8sClient.Get(ctx, key(name), &cm)).To(Succeed())
			cm.Data[sitesKey] = "https://evil.example\n"
			Expect(k8sClient.Update(ctx, &cm)).To(Succeed())

			Expect(reconcile(name)).To(Succeed())

			Expect(k8sClient.Get(ctx, key(name), &cm)).To(Succeed())
			Expect(cm.Data[sitesKey]).To(ContainSubstring(exampleURL))
			Expect(cm.Data[sitesKey]).ToNot(ContainSubstring("evil.example"))
		})

		It("recreates a deleted Deployment", func() {
			name := newName()
			createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites: []string{exampleURL},
			})
			Expect(reconcile(name)).To(Succeed())

			var dep appsv1.Deployment
			Expect(k8sClient.Get(ctx, key(name), &dep)).To(Succeed())
			Expect(k8sClient.Delete(ctx, &dep)).To(Succeed())

			Expect(reconcile(name)).To(Succeed())
			Expect(k8sClient.Get(ctx, key(name), &dep)).To(Succeed())
		})
	})

	Context("status", func() {
		It("reports observed sites, generation and conditions", func() {
			name := newName()
			sm := createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites: []string{exampleURL, "https://github.com", "https://wikipedia.org"},
			})
			Expect(reconcile(name)).To(Succeed())

			Expect(k8sClient.Get(ctx, key(name), sm)).To(Succeed())
			Expect(sm.Status.ObservedSites).To(Equal(int32(3)))
			Expect(sm.Status.ObservedGeneration).To(Equal(sm.Generation))

			// envtest runs no kubelet, so no pod ever becomes ready: Available
			// must be False and Progressing True.
			Expect(sm.Status.ReadyReplicas).To(Equal(int32(0)))
			Expect(apimeta.IsStatusConditionTrue(sm.Status.Conditions, monitoringv1alpha1.ConditionAvailable)).To(BeFalse())
			Expect(apimeta.IsStatusConditionTrue(sm.Status.Conditions, monitoringv1alpha1.ConditionProgressing)).To(BeTrue())
			Expect(apimeta.IsStatusConditionTrue(sm.Status.Conditions, monitoringv1alpha1.ConditionDegraded)).To(BeFalse())
		})
	})

	Context("when the SiteMonitor is gone", func() {
		It("reconciles a missing object without error", func() {
			Expect(reconcile("does-not-exist")).To(Succeed())
		})
	})

	Context("CRD validation", func() {
		It("rejects an empty sites list", func() {
			sm := &monitoringv1alpha1.SiteMonitor{
				ObjectMeta: metav1.ObjectMeta{Name: newName(), Namespace: namespace},
				Spec:       monitoringv1alpha1.SiteMonitorSpec{Sites: []string{}},
			}
			err := k8sClient.Create(ctx, sm)
			Expect(err).To(HaveOccurred())
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected a validation error, got %v", err)
		})

		It("rejects a site that is not an http(s) URL", func() {
			sm := &monitoringv1alpha1.SiteMonitor{
				ObjectMeta: metav1.ObjectMeta{Name: newName(), Namespace: namespace},
				Spec:       monitoringv1alpha1.SiteMonitorSpec{Sites: []string{"ftp://example.com"}},
			}
			err := k8sClient.Create(ctx, sm)
			Expect(err).To(HaveOccurred())
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected a validation error, got %v", err)
		})

		It("applies defaults for interval, timeout, replicas and image", func() {
			name := newName()
			sm := createSiteMonitor(name, monitoringv1alpha1.SiteMonitorSpec{
				Sites: []string{exampleURL},
			})

			Expect(k8sClient.Get(ctx, key(name), sm)).To(Succeed())
			Expect(sm.Spec.Interval).ToNot(BeNil())
			Expect(sm.Spec.Interval.Duration).To(Equal(30 * time.Second))
			Expect(sm.Spec.Timeout).ToNot(BeNil())
			Expect(sm.Spec.Timeout.Duration).To(Equal(5 * time.Second))
			Expect(*sm.Spec.Replicas).To(Equal(int32(1)))
			Expect(sm.Spec.Image).To(Equal("ghcr.io/astonmarty13/gocheck:latest"))
		})
	})
})
