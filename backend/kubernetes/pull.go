package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/timmyjinks/tysoncloud/util"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	resourcev1 "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilrand "k8s.io/apimachinery/pkg/util/rand"
)

// pullLabel marks pull pods. They must not carry the "app" label, which would
// send them traffic and make tysoncloud-status count them.
const pullLabel = "tysoncloud.dev/pull-for"

const pullTimeout = 10 * time.Minute

var pullPoll = 2 * time.Second

// ErrPullSuperseded means a newer deploy, or a delete, took over.
var ErrPullSuperseded = errors.New("superseded by a newer change")

// StartPull downloads the image of a service with a volume to the node its pod
// runs on, so the running pod only has to stop once the image is there. It
// returns the name of the pod to pass to WaitForPull, or "" if there is nothing
// to wait for. Any earlier pull for the service is cancelled.
func (d *KubernetesService) StartPull(ctx context.Context, resource Resource) (string, error) {
	if err := d.CancelPull(ctx, resource); err != nil {
		return "", err
	}
	deployment, err := d.clientset.AppsV1().Deployments(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !hasVolume(deployment.Spec.Template.Spec) {
		return "", nil
	}
	running, err := d.runningPod(ctx, resource)
	if errors.Is(err, ErrNotRunning) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !isLatest(resource.Image) && containerImage(running.Spec, resource.Name) == resource.Image {
		return "", nil
	}
	pullSecret, err := d.ensureRegistryPullSecret(ctx, resource.Namespace, resource.Image)
	if err != nil {
		return "", err
	}

	deadline := int64(pullTimeout.Seconds())
	small := corev1.ResourceList{
		corev1.ResourceCPU:    resourcev1.MustParse("10m"),
		corev1.ResourceMemory: resourcev1.MustParse("16Mi"),
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:   resource.Name + "-pull-" + utilrand.String(5),
			Labels: map[string]string{pullLabel: resource.Name},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: appsv1.SchemeGroupVersion.String(),
				Kind:       "Deployment",
				Name:       deployment.Name,
				UID:        deployment.UID,
			}},
		},
		Spec: corev1.PodSpec{
			NodeName:                     running.Spec.NodeName,
			RestartPolicy:                corev1.RestartPolicyNever,
			ActiveDeadlineSeconds:        &deadline,
			AutomountServiceAccountToken: util.BoolPtr(false),
			HostUsers:                    util.BoolPtr(false),
			Containers: []corev1.Container{{
				Name:            resource.Name,
				Image:           resource.Image,
				ImagePullPolicy: pullPolicy(resource),
				// Doesn't exist, so nothing in the image runs: the container
				// fails to start, which can only happen after the pull.
				Command:   []string{"/.tysoncloud-pull-only"},
				Resources: corev1.ResourceRequirements{Limits: small, Requests: small},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: util.BoolPtr(false),
					Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
					SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
				},
			}},
		},
	}
	if pullSecret != "" {
		pod.Spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: pullSecret}}
	}
	if _, err := d.clientset.CoreV1().Pods(resource.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		return "", err
	}
	return pod.Name, nil
}

// WaitForPull returns true once the image is on the node, and false if the node
// has no room for the pull pod and the caller should deploy without it. The
// kubelet keeps retrying a failed pull until pullTimeout; onFailing is called the first time
// one fails. A pull that never succeeds leaves its pod behind, so the service's
// logs can show the reason, until the next deploy or delete.
func (d *KubernetesService) WaitForPull(ctx context.Context, resource Resource, name string, onFailing func()) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, pullTimeout)
	defer cancel()
	pods := d.clientset.CoreV1().Pods(resource.Namespace)
	failing := false
	for {
		pod, err := pods.Get(ctx, name, metav1.GetOptions{})
		switch {
		case apierrors.IsNotFound(err):
			return false, ErrPullSuperseded
		case err != nil:
			slog.Warn("check image pull failed, retrying", "pod", name, "err", err)
		case strings.HasPrefix(pod.Status.Reason, "OutOf"):
			return false, claimPull(ctx, pods, name)
		// Set when the kubelet gives up on the pod, for example after its deadline.
		case pod.Status.Reason != "":
			return false, fmt.Errorf("pull image: %s: %s", pod.Status.Reason, pod.Status.Message)
		default:
			pulled, reason := pullState(pod)
			if pulled {
				return true, claimPull(ctx, pods, name)
			}
			if reason != "" && !failing {
				failing = true
				onFailing()
			}
		}
		select {
		case <-ctx.Done():
			return false, fmt.Errorf("pull image: %w", ctx.Err())
		case <-time.After(pullPoll):
		}
	}
}

// claimPull deletes the pull pod. Whoever does that decides what is deployed
// next, so a newer change that cancelled the pull wins.
func claimPull(ctx context.Context, pods podDeleter, name string) error {
	err := deletePullPod(ctx, pods, name)
	if apierrors.IsNotFound(err) {
		return ErrPullSuperseded
	}
	return err
}

// CancelPull makes a WaitForPull that is still running return
// ErrPullSuperseded.
func (d *KubernetesService) CancelPull(ctx context.Context, resource Resource) error {
	pods := d.clientset.CoreV1().Pods(resource.Namespace)
	list, err := pods.List(ctx, metav1.ListOptions{LabelSelector: pullLabel + "=" + resource.Name})
	if err != nil {
		return err
	}
	for _, pod := range list.Items {
		if err := deletePullPod(ctx, pods, pod.Name); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

type podDeleter interface {
	Delete(ctx context.Context, name string, opts metav1.DeleteOptions) error
}

// deletePullPod removes the pod at once, so a second delete gets NotFound.
func deletePullPod(ctx context.Context, pods podDeleter, name string) error {
	var now int64
	return pods.Delete(ctx, name, metav1.DeleteOptions{GracePeriodSeconds: &now})
}

// pullState reports whether the image was pulled, or else why the last attempt
// failed.
func pullState(pod *corev1.Pod) (pulled bool, failure string) {
	if len(pod.Status.ContainerStatuses) == 0 {
		return false, ""
	}
	waiting := pod.Status.ContainerStatuses[0].State.Waiting
	if waiting == nil {
		state := pod.Status.ContainerStatuses[0].State
		return state.Terminated != nil || state.Running != nil, ""
	}
	switch waiting.Reason {
	case "", "ContainerCreating", "PodInitializing":
		return false, ""
	// The kubelet only gets this far with the image in place.
	case "CreateContainerConfigError", "CreateContainerError", "RunContainerError":
		return true, ""
	}
	return false, waiting.Reason
}

func containerImage(spec corev1.PodSpec, name string) string {
	for _, c := range spec.Containers {
		if c.Name == name {
			return c.Image
		}
	}
	return ""
}
