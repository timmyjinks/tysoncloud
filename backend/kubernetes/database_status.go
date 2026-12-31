package kubernetes

import (
	"context"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	DatabaseRunning = "running"
	DatabasePending = "pending"
	DatabaseFailed  = "failed"
	DatabaseUnknown = "unknown"
)

// failedPhases are the CNPG phases that don't recover without a change.
var failedPhases = map[string]bool{
	cnpgv1.PhaseUnrecoverable:              true,
	cnpgv1.PhaseWaitingForUser:             true,
	cnpgv1.PhaseDefinitionInvalid:          true,
	cnpgv1.PhaseCannotCreateClusterObjects: true,
	cnpgv1.PhaseImageCatalogError:          true,
	cnpgv1.PhaseUnknownPlugin:              true,
	cnpgv1.PhaseFailurePlugin:              true,
	cnpgv1.PhaseArchitectureBinaryMissing:  true,
}

// clusterStatus goes by ready instances first: a database that accepts
// connections is running whatever the operator is doing to it.
func clusterStatus(cluster cnpgv1.Cluster) string {
	switch {
	case cluster.Status.ReadyInstances > 0:
		return DatabaseRunning
	case failedPhases[cluster.Status.Phase]:
		return DatabaseFailed
	}
	return DatabasePending
}

func toCluster(obj *unstructured.Unstructured) (cnpgv1.Cluster, error) {
	var cluster cnpgv1.Cluster
	err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &cluster)
	return cluster, err
}

func (d *KubernetesService) getPostgresCluster(ctx context.Context, resource Resource) (cnpgv1.Cluster, error) {
	obj, err := d.dynamicClient.Resource(clusterResource).Namespace(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	if err != nil {
		return cnpgv1.Cluster{}, err
	}
	return toCluster(obj)
}

func (d *KubernetesService) GetPostgresStatus(ctx context.Context, resource Resource) (string, error) {
	cluster, err := d.getPostgresCluster(ctx, resource)
	if apierrors.IsNotFound(err) {
		return DatabaseFailed, nil
	}
	if err != nil {
		return "", err
	}
	return clusterStatus(cluster), nil
}

// ListPostgresStatuses returns the status of every database in a namespace, by
// resource name, in one request.
func (d *KubernetesService) ListPostgresStatuses(ctx context.Context, namespace string) (map[string]string, error) {
	list, err := d.dynamicClient.Resource(clusterResource).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	statuses := make(map[string]string, len(list.Items))
	for i := range list.Items {
		cluster, err := toCluster(&list.Items[i])
		if err != nil {
			return nil, err
		}
		statuses[cluster.Name] = clusterStatus(cluster)
	}
	return statuses, nil
}
