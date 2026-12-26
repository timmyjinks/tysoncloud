package kubernetes

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (d *KubernetesService) DeleteHPA(ctx context.Context, resource Resource) error {
	err := d.clientset.AutoscalingV2().HorizontalPodAutoscalers(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
