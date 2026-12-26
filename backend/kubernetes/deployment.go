package kubernetes

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/timmyjinks/tysoncloud/util"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	resourcev1 "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	appsv1apply "k8s.io/client-go/applyconfigurations/apps/v1"
	appcorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	appmetav1 "k8s.io/client-go/applyconfigurations/meta/v1"
)

// servicePortName lets the Service find the port on each pod, so a pod on the
// old port keeps its traffic until its replacement on the new port is ready.
const servicePortName = "service"

func isLatest(image string) bool {
	return strings.HasSuffix(image, ":latest")
}

func pullPolicy(resource Resource) corev1.PullPolicy {
	if isLatest(resource.Image) && !resource.ImagePulled {
		return corev1.PullAlways
	}
	return corev1.PullIfNotPresent
}

func (d *KubernetesService) CreateDeployment(ctx context.Context, resource Resource) error {
	pullPolicy := pullPolicy(resource)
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
					Name:          util.StringPtr(servicePortName),
					Protocol:      (*corev1.Protocol)(util.StringPtr(string(corev1.ProtocolTCP))),
					ContainerPort: &resource.Port,
				},
			},
			// No startup or liveness probe: a slow or non-listening container
			// is never restarted, it only stays out of rotation.
			ReadinessProbe: &appcorev1.ProbeApplyConfiguration{
				ProbeHandlerApplyConfiguration: appcorev1.ProbeHandlerApplyConfiguration{
					TCPSocket: &appcorev1.TCPSocketActionApplyConfiguration{
						Port: &intstr.IntOrString{IntVal: resource.Port},
					},
				},
				PeriodSeconds:    util.IntPtr(5),
				TimeoutSeconds:   util.IntPtr(2),
				FailureThreshold: util.IntPtr(3),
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

	volume, err := d.ensureVolumeStrategy(ctx, resource)
	if err != nil {
		return err
	}
	var gracePeriod *int64
	if !volume {
		gracePeriod = util.Int64Ptr(drainGracePeriodSeconds)
		container[0].Lifecycle = &appcorev1.LifecycleApplyConfiguration{
			PreStop: &appcorev1.LifecycleHandlerApplyConfiguration{
				Sleep: &appcorev1.SleepActionApplyConfiguration{Seconds: util.Int64Ptr(drainSeconds)},
			},
		}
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
				Containers:                    container,
				ImagePullSecrets:              pullSecrets,
				TerminationGracePeriodSeconds: gracePeriod,
				AutomountServiceAccountToken:  util.BoolPtr(false),
				HostUsers:                     util.BoolPtr(false),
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

// RunsUnchanged reports whether the service is deployed with this port and env
// and, unless Image is empty, this image.
func (d *KubernetesService) RunsUnchanged(ctx context.Context, resource Resource) (bool, error) {
	live, err := d.clientset.AppsV1().Deployments(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	container := live.Spec.Template.Spec.Containers[0]
	if resource.Image != "" && container.Image != resource.Image {
		return false, nil
	}
	if len(container.Ports) != 1 || container.Ports[0].ContainerPort != resource.Port {
		return false, nil
	}
	env, err := d.GetSecret(ctx, resource)
	if err != nil {
		return false, err
	}
	return maps.EqualFunc(env, resource.Env, func(live string, want []byte) bool { return live == string(want) }), nil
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

	return d.streamPodLogs(ctx, resource, pods.Items[0].Name, lines)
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
	send := func(msg string) bool {
		select {
		case lines <- msg:
			return true
		case <-ctx.Done():
			return false
		}
	}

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

	// Shows why a new image can't be pulled while the old version runs on.
	if pulls, err := d.clientset.CoreV1().Pods(resource.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: pullLabel + "=" + resource.Name,
	}); err == nil {
		pods.Items = append(pods.Items, pulls.Items...)
	}

	var unready string
	for _, pod := range pods.Items {
		for _, cs := range pod.Status.ContainerStatuses {
			if cs.Name != resource.Name {
				continue
			}

			if cs.State.Running != nil && !cs.Ready && pod.DeletionTimestamp == nil {
				unready = pod.Name
			}

			if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
				_ = send(fmt.Sprintf("container waiting: %s — %s", cs.State.Waiting.Reason, cs.State.Waiting.Message))
			}

			if cs.State.Terminated != nil && cs.State.Terminated.Reason != "" {
				_ = send(fmt.Sprintf("container terminated: %s (exit %d) — %s", cs.State.Terminated.Reason, cs.State.Terminated.ExitCode, cs.State.Terminated.Message))
			}

			if cs.LastTerminationState.Terminated != nil && cs.LastTerminationState.Terminated.Reason != "" {
				lt := cs.LastTerminationState.Terminated
				_ = send(fmt.Sprintf("last termination: %s (exit %d) — %s", lt.Reason, lt.ExitCode, lt.Message))
			}
		}

		for _, cs := range pod.Status.InitContainerStatuses {
			if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
				_ = send(fmt.Sprintf("init container %s waiting: %s — %s", cs.Name, cs.State.Waiting.Reason, cs.State.Waiting.Message))
			}

			if cs.State.Terminated != nil && cs.State.Terminated.ExitCode != 0 {
				_ = send(fmt.Sprintf("init container %s terminated: %s (exit %d) — %s", cs.Name, cs.State.Terminated.Reason, cs.State.Terminated.ExitCode, cs.State.Terminated.Message))
			}
		}
	}

	if unready != "" {
		if !send("container is running but not ready: nothing is accepting connections on the service's port yet") {
			return ctx.Err()
		}
		if err := d.streamPodLogs(ctx, resource, unready, lines); err != nil {
			return err
		}
	}

	<-ctx.Done()
	return ctx.Err()
}

func (d *KubernetesService) DeleteDeployment(ctx context.Context, resource Resource) error {
	return d.clientset.AppsV1().Deployments(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
}
