package kubernetes

import (
	"context"
	"fmt"

	"github.com/timmyjinks/tysoncloud/util"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	resourcev1 "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	appcorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	appmetav1 "k8s.io/client-go/applyconfigurations/meta/v1"
)

func (d *KubernetesService) CreatePVC(ctx context.Context, resource Resource) error {
	_, err := d.clientset.CoreV1().PersistentVolumeClaims(resource.Namespace).Apply(ctx, &appcorev1.PersistentVolumeClaimApplyConfiguration{
		TypeMetaApplyConfiguration: appmetav1.TypeMetaApplyConfiguration{
			Kind:       util.StringPtr("PersistentVolumeClaim"),
			APIVersion: util.StringPtr("v1"),
		},
		ObjectMetaApplyConfiguration: &appmetav1.ObjectMetaApplyConfiguration{
			Name:      &resource.Name,
			Namespace: &resource.Namespace,
		},
		Spec: &appcorev1.PersistentVolumeClaimSpecApplyConfiguration{
			AccessModes: []corev1.PersistentVolumeAccessMode{
				corev1.ReadWriteOnce,
			},
			Resources: &appcorev1.VolumeResourceRequirementsApplyConfiguration{
				Requests: &corev1.ResourceList{
					corev1.ResourceStorage: resourcev1.MustParse(fmt.Sprintf("%dGi", resource.StorageGB)),
				},
			},
		},
	}, metav1.ApplyOptions{
		FieldManager: "tysoncloud",
	})
	if err != nil {
		return err
	}
	return nil
}

func (d *KubernetesService) DeletePVC(ctx context.Context, resource Resource) error {
	return d.clientset.CoreV1().PersistentVolumeClaims(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
}

func (d *KubernetesService) AttachPVCToDeployment(ctx context.Context, resource Resource) error {
	deployment, err := d.clientset.AppsV1().
		Deployments(resource.Namespace).
		Get(ctx, resource.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}

	volumeName := "vol-" + resource.Name

	deployment.Spec.Template.Spec.Volumes = []corev1.Volume{
		{
			Name: volumeName,
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: resource.Name,
				},
			},
		},
	}

	deployment.Spec.Template.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{
		{
			Name:      volumeName,
			MountPath: resource.MountPath,
		},
	}
	deployment.Spec.Replicas = util.IntPtr(1)

	deployment.Spec.Strategy = strategyFor(deployment.Spec.Template.Spec)
	setDrain(&deployment.Spec.Template.Spec)

	_, err = d.clientset.AppsV1().
		Deployments(resource.Namespace).
		Update(ctx, deployment, metav1.UpdateOptions{})
	return err
}

func (d *KubernetesService) DetachPVCToDeployment(ctx context.Context, resource Resource) error {
	deployment, err := d.clientset.AppsV1().
		Deployments(resource.Namespace).
		Get(ctx, resource.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}

	deployment.Spec.Template.Spec.Volumes = nil
	deployment.Spec.Template.Spec.Containers[0].VolumeMounts = nil

	deployment.Spec.Strategy = strategyFor(deployment.Spec.Template.Spec)
	setDrain(&deployment.Spec.Template.Spec)

	_, err = d.clientset.AppsV1().
		Deployments(resource.Namespace).
		Update(ctx, deployment, metav1.UpdateOptions{})
	return err
}

// strategyFor picks Recreate for pods with a volume, so an old and a new pod
// never write to it at the same time.
func strategyFor(spec corev1.PodSpec) appsv1.DeploymentStrategy {
	if hasVolume(spec) {
		return appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
	}
	return appsv1.DeploymentStrategy{Type: appsv1.RollingUpdateDeploymentStrategyType}
}

func hasVolume(spec corev1.PodSpec) bool {
	for _, v := range spec.Volumes {
		if v.PersistentVolumeClaim != nil {
			return true
		}
	}
	return false
}

// A pod that is being replaced keeps serving for drainSeconds, because the
// gateway and kube-proxy take a moment to stop sending it requests. It then has
// the usual 30 seconds to shut down.
const (
	drainSeconds            = 5
	drainGracePeriodSeconds = 30 + drainSeconds
)

// setDrain matches CreateDeployment. Pods with a volume don't drain: their
// replacement only starts after they stop, so it would just add downtime.
func setDrain(spec *corev1.PodSpec) {
	if hasVolume(*spec) {
		spec.Containers[0].Lifecycle = nil
		spec.TerminationGracePeriodSeconds = nil
		return
	}
	spec.Containers[0].Lifecycle = &corev1.Lifecycle{
		PreStop: &corev1.LifecycleHandler{Sleep: &corev1.SleepAction{Seconds: drainSeconds}},
	}
	spec.TerminationGracePeriodSeconds = util.Int64Ptr(drainGracePeriodSeconds)
}

// ensureVolumeStrategy reports whether the service has a volume, and fixes
// services whose volume was attached before attaching set the strategy. It is a
// merge patch because server-side apply keeps the defaulted rollingUpdate, which
// the API rejects next to Recreate.
func (d *KubernetesService) ensureVolumeStrategy(ctx context.Context, resource Resource) (bool, error) {
	deployments := d.clientset.AppsV1().Deployments(resource.Namespace)
	live, err := deployments.Get(ctx, resource.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !hasVolume(live.Spec.Template.Spec) {
		return false, nil
	}
	if live.Spec.Strategy.Type == appsv1.RecreateDeploymentStrategyType {
		return true, nil
	}
	_, err = deployments.Patch(ctx, resource.Name, types.MergePatchType, []byte(`{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}`), metav1.PatchOptions{FieldManager: "tysoncloud"})
	return true, err
}
