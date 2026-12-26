package kubernetes

import (
	"context"

	"github.com/timmyjinks/tysoncloud/util"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	appcorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	appmetav1 "k8s.io/client-go/applyconfigurations/meta/v1"
)

func (d *KubernetesService) CreateService(ctx context.Context, resource Resource) error {
	targetPort, err := d.targetPort(ctx, resource)
	if err != nil {
		return err
	}
	_, err = d.clientset.CoreV1().Services(resource.Namespace).Apply(ctx, &appcorev1.ServiceApplyConfiguration{
		TypeMetaApplyConfiguration: appmetav1.TypeMetaApplyConfiguration{
			Kind:       util.StringPtr("Service"),
			APIVersion: util.StringPtr("v1"),
		},
		ObjectMetaApplyConfiguration: &appmetav1.ObjectMetaApplyConfiguration{
			Name: &resource.Name,
			Labels: map[string]string{
				"app": resource.Name,
			},
		},
		Spec: &appcorev1.ServiceSpecApplyConfiguration{
			Ports: []appcorev1.ServicePortApplyConfiguration{
				{
					Name:       util.StringPtr("service"),
					Protocol:   (*corev1.Protocol)(util.StringPtr(string(corev1.ProtocolTCP))),
					Port:       &resource.Port,
					TargetPort: &targetPort,
				},
			},
			Selector: map[string]string{
				"app": resource.Name,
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

// targetPort is the port's name, unless a pod from before the port had one is
// still serving: the Service would lose it.
func (d *KubernetesService) targetPort(ctx context.Context, resource Resource) (intstr.IntOrString, error) {
	pods, err := d.clientset.CoreV1().Pods(resource.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "app=" + resource.Name,
	})
	if err != nil {
		return intstr.IntOrString{}, err
	}
	for _, pod := range pods.Items {
		finished := pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed
		if !finished && pod.DeletionTimestamp == nil && !hasPortName(pod.Spec) {
			return intstr.FromInt32(resource.Port), nil
		}
	}
	return intstr.FromString(servicePortName), nil
}

func hasPortName(spec corev1.PodSpec) bool {
	for _, c := range spec.Containers {
		for _, p := range c.Ports {
			if p.Name == servicePortName {
				return true
			}
		}
	}
	return false
}

func (d *KubernetesService) DeleteService(ctx context.Context, resource Resource) error {
	return d.clientset.CoreV1().Services(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
}
