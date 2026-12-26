package kubernetes

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/timmyjinks/tysoncloud/util"
	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	appsv1apply "k8s.io/client-go/applyconfigurations/apps/v1"
	appcorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	appmetav1 "k8s.io/client-go/applyconfigurations/meta/v1"
)

func (d *KubernetesService) CreateDeployment(ctx context.Context, resource Resource) error {
	pullPolicy := corev1.PullIfNotPresent
	if strings.HasSuffix(resource.Image, ":latest") {
		pullPolicy = corev1.PullAlways
	}
	container := []appcorev1.ContainerApplyConfiguration{
		{
			Name:            &resource.Name,
			Image:           &resource.Image,
			ImagePullPolicy: &pullPolicy,
			Resources: &appcorev1.ResourceRequirementsApplyConfiguration{
				Limits: &corev1.ResourceList{
					corev1.ResourceCPU:    resourcev1.MustParse("500m"),
					corev1.ResourceMemory: resourcev1.MustParse("1Gi"),
				},
				Requests: &corev1.ResourceList{
					corev1.ResourceCPU:    resourcev1.MustParse("100m"),
					corev1.ResourceMemory: resourcev1.MustParse("100Mi"),
				},
			},
			Ports: []appcorev1.ContainerPortApplyConfiguration{
				{
					Protocol:      (*corev1.Protocol)(util.StringPtr(string(corev1.ProtocolTCP))),
					ContainerPort: &resource.Port,
				},
			},
			SecurityContext: &appcorev1.SecurityContextApplyConfiguration{
				AllowPrivilegeEscalation: util.BoolPtr(false),
				Privileged:               util.BoolPtr(false),
				Capabilities: &appcorev1.CapabilitiesApplyConfiguration{
					Drop: []corev1.Capability{"NET_RAW", "MKNOD", "AUDIT_WRITE", "SYS_CHROOT"},
				},
				SeccompProfile: &appcorev1.SeccompProfileApplyConfiguration{
					Type: (*corev1.SeccompProfileType)(util.StringPtr(string(corev1.SeccompProfileTypeRuntimeDefault))),
				},
			},
		},
	}

	if len(resource.Env) != 0 {
		container[0].EnvFrom = []appcorev1.EnvFromSourceApplyConfiguration{
			{
				SecretRef: &appcorev1.SecretEnvSourceApplyConfiguration{
					LocalObjectReferenceApplyConfiguration: appcorev1.LocalObjectReferenceApplyConfiguration{
						Name: &resource.Name,
					},
				},
			},
		}
	}

	pullSecret, err := d.ensureRegistryPullSecret(ctx, resource.Namespace, resource.Image)
	if err != nil {
		return err
	}
	var pullSecrets []appcorev1.LocalObjectReferenceApplyConfiguration
	if pullSecret != "" {
		pullSecrets = []appcorev1.LocalObjectReferenceApplyConfiguration{{Name: &pullSecret}}
	}

	if err := d.ensureVolumeStrategy(ctx, resource); err != nil {
		return err
	}

	// Strategy is left out on purpose: attaching and detaching a volume set it.
	spec := &appsv1apply.DeploymentSpecApplyConfiguration{
		Replicas: util.IntPtr(1),
		Selector: &appmetav1.LabelSelectorApplyConfiguration{
			MatchLabels: map[string]string{
				"app": resource.Name,
			},
		},
		Template: &appcorev1.PodTemplateSpecApplyConfiguration{
			ObjectMetaApplyConfiguration: &appmetav1.ObjectMetaApplyConfiguration{
				Name: &resource.Name,
				Labels: map[string]string{
					"app": resource.Name,
				},
				Annotations: map[string]string{
					"kubectl.kubernetes.io/restartedAt": time.Now().UTC().Format(time.RFC3339),
				},
			},
			Spec: &appcorev1.PodSpecApplyConfiguration{
				Containers:                   container,
				ImagePullSecrets:             pullSecrets,
				AutomountServiceAccountToken: util.BoolPtr(false),
				HostUsers:                    util.BoolPtr(false),
				SecurityContext: &appcorev1.PodSecurityContextApplyConfiguration{
					Sysctls: []appcorev1.SysctlApplyConfiguration{
						{
							Name:  util.StringPtr("net.ipv4.ip_unprivileged_port_start"),
							Value: util.StringPtr("0"),
						},
					},
				},
			},
		},
	}

	_, err = d.clientset.AppsV1().Deployments(resource.Namespace).Apply(ctx, &appsv1apply.DeploymentApplyConfiguration{
		TypeMetaApplyConfiguration: appmetav1.TypeMetaApplyConfiguration{
			Kind:       util.StringPtr("Deployment"),
			APIVersion: util.StringPtr("apps/v1"),
		},
		ObjectMetaApplyConfiguration: &appmetav1.ObjectMetaApplyConfiguration{
			Name: &resource.Name,
			Labels: map[string]string{
				"app": resource.Name,
			},
			Annotations: map[string]string{
				"reloader.stakater.com/auto": "true",
			},
		},
		Spec: spec,
	}, metav1.ApplyOptions{
		FieldManager: "tysoncloud",
		// The autoscaler still owns replicas on services it scaled.
		Force: true,
	})
	if err != nil {
		return err
	}
	return nil
}

func (d *KubernetesService) GetDeploymentLogs(ctx context.Context, resource Resource, lines chan string) error {
	pods, err := d.clientset.CoreV1().Pods(resource.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("app=%s", resource.Name),
	})
	if err != nil {
		return err
	}
	if len(pods.Items) == 0 {
		return fmt.Errorf("no pods found for %s", resource.Name)
	}

	pod := newestPod(pods.Items)
	if cs := containerStatus(pod, resource.Name); cs != nil && isDown(cs) {
		d.describePod(ctx, resource, pod, lineSender(ctx, lines))
		return ctx.Err()
	}

	return d.streamPodLogs(ctx, resource, pod.Name, lines)
}

func (d *KubernetesService) streamPodLogs(ctx context.Context, resource Resource, pod string, lines chan string) error {
	var tail int64 = 200
	req := d.clientset.CoreV1().Pods(resource.Namespace).GetLogs(pod, &corev1.PodLogOptions{
		Container: resource.Name,
		Follow:    true,
		TailLines: &tail,
	})
	stream, err := req.Stream(ctx)
	if err != nil {
		return err
	}
	defer stream.Close()

	scanner := bufio.NewScanner(stream)
	for scanner.Scan() {
		select {
		case lines <- scanner.Text():
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return scanner.Err()
}

func (d *KubernetesService) GetDeploymentDiagnosticLogs(ctx context.Context, resource Resource, lines chan string) error {
	send := lineSender(ctx, lines)

	pods, err := d.clientset.CoreV1().Pods(resource.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("app=%s", resource.Name),
	})

	if err != nil {
		_ = send(fmt.Sprintf("unable to list pods for %s: %v", resource.Name, err))
		return err
	}

	if len(pods.Items) == 0 {
		_ = send(fmt.Sprintf("no pods found for %s — deployment may still be scheduling or failed to create pods", resource.Name))
		return errors.New("no pods found")
	}

	d.describePod(ctx, resource, newestPod(pods.Items), send)

	<-ctx.Done()
	return ctx.Err()
}

func (d *KubernetesService) DeleteDeployment(ctx context.Context, resource Resource) error {
	return d.clientset.AppsV1().Deployments(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
}
