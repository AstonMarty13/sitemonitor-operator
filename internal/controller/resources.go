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
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	monitoringv1alpha1 "github.com/AstonMarty13/sitemonitor-operator/api/v1alpha1"
)

const (
	// sitesKey is the ConfigMap key holding the newline-separated URL list that
	// gocheck reads at startup.
	sitesKey = "sites.txt"
	// dashboardPort is the port gocheck serves its dashboard on.
	dashboardPort = 8080
	// configHashAnnotation carries a hash of the sites list on the pod template.
	// Changing it rolls the Deployment, which is what makes a sites change take
	// effect: gocheck reads its file once at startup.
	configHashAnnotation = "monitoring.astonmarty13.dev/config-hash"
)

// labelsFor returns the labels applied to every resource owned by sm.
func labelsFor(sm *monitoringv1alpha1.SiteMonitor) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       "gocheck",
		"app.kubernetes.io/instance":   sm.Name,
		"app.kubernetes.io/managed-by": "sitemonitor-operator",
	}
}

// ownedName is the name given to the ConfigMap, Deployment and Service owned by
// sm. Keeping them identical to the SiteMonitor keeps the mapping obvious.
func ownedName(sm *monitoringv1alpha1.SiteMonitor) string {
	return sm.Name
}

// sitesContent renders the spec's URL list into gocheck's sites.txt format.
func sitesContent(sm *monitoringv1alpha1.SiteMonitor) string {
	var b strings.Builder
	b.WriteString("# Managed by sitemonitor-operator. Manual edits are overwritten.\n")
	for _, s := range sm.Spec.Sites {
		b.WriteString(s)
		b.WriteString("\n")
	}
	return b.String()
}

// desiredConfigMap builds the ConfigMap holding the sites list.
func desiredConfigMap(sm *monitoringv1alpha1.SiteMonitor) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ownedName(sm),
			Namespace: sm.Namespace,
			Labels:    labelsFor(sm),
		},
		Data: map[string]string{
			sitesKey: sitesContent(sm),
		},
	}
}

// desiredDeployment builds the Deployment running the gocheck dashboard.
func desiredDeployment(sm *monitoringv1alpha1.SiteMonitor, configHash string) *appsv1.Deployment {
	labels := labelsFor(sm)

	replicas := int32(1)
	if sm.Spec.Replicas != nil {
		replicas = *sm.Spec.Replicas
	}

	interval := "30s"
	if sm.Spec.Interval != nil {
		interval = sm.Spec.Interval.Duration.String()
	}
	timeout := "5s"
	if sm.Spec.Timeout != nil {
		timeout = sm.Spec.Timeout.Duration.String()
	}

	image := sm.Spec.Image
	if image == "" {
		image = "ghcr.io/astonmarty13/gocheck:latest"
	}

	container := corev1.Container{
		Name:  "gocheck",
		Image: image,
		Args: []string{
			"-sites", "/etc/gocheck/" + sitesKey,
			"-addr", fmt.Sprintf(":%d", dashboardPort),
			"-interval", interval,
			"-timeout", timeout,
		},
		Ports: []corev1.ContainerPort{{
			Name:          "http",
			ContainerPort: dashboardPort,
		}},
		VolumeMounts: []corev1.VolumeMount{{
			Name:      "sites",
			MountPath: "/etc/gocheck",
			ReadOnly:  true,
		}},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: "/",
					Port: intstr.FromInt32(dashboardPort),
				},
			},
			InitialDelaySeconds: 2,
			PeriodSeconds:       10,
		},
		LivenessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: "/",
					Port: intstr.FromInt32(dashboardPort),
				},
			},
			InitialDelaySeconds: 10,
			PeriodSeconds:       30,
		},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: ptr(false),
			ReadOnlyRootFilesystem:   ptr(true),
			RunAsNonRoot:             ptr(true),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
		},
	}
	if sm.Spec.Resources != nil {
		container.Resources = *sm.Spec.Resources
	}

	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ownedName(sm),
			Namespace: sm.Namespace,
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						configHashAnnotation: configHash,
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{container},
					Volumes: []corev1.Volume{{
						Name: "sites",
						VolumeSource: corev1.VolumeSource{
							ConfigMap: &corev1.ConfigMapVolumeSource{
								LocalObjectReference: corev1.LocalObjectReference{
									Name: ownedName(sm),
								},
							},
						},
					}},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: ptr(true),
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
				},
			},
		},
	}
}

// desiredService builds the ClusterIP Service fronting the dashboard.
func desiredService(sm *monitoringv1alpha1.SiteMonitor) *corev1.Service {
	labels := labelsFor(sm)
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ownedName(sm),
			Namespace: sm.Namespace,
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			Selector: labels,
			Type:     corev1.ServiceTypeClusterIP,
			Ports: []corev1.ServicePort{{
				Name:       "http",
				Port:       dashboardPort,
				TargetPort: intstr.FromString("http"),
				Protocol:   corev1.ProtocolTCP,
			}},
		},
	}
}

func ptr[T any](v T) *T { return &v }
