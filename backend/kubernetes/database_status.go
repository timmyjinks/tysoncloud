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

type DatabaseStatus struct {
	Status string
	// Reason is empty for a healthy database.
	Reason string
}

// MissingDatabaseStatus describes a database that has no CNPG Cluster.
var MissingDatabaseStatus = DatabaseStatus{DatabaseFailed, "The database was never set up. Save it again to retry."}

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
func clusterStatus(cluster cnpgv1.Cluster) DatabaseStatus {
	phase := cluster.Status.Phase
	switch {
	case cluster.Status.ReadyInstances > 0:
		if phase == cnpgv1.PhaseHealthy {
			phase = ""
		}
		return DatabaseStatus{DatabaseRunning, phase}
	case failedPhases[phase]:
		return DatabaseStatus{DatabaseFailed, phase}
	case phase == "":
		return DatabaseStatus{DatabasePending, "Waiting for the database to be set up"}
	case phase == cnpgv1.PhaseHealthy:
		return DatabaseStatus{DatabasePending, "No instance is ready"}
	}
	return DatabaseStatus{DatabasePending, phase}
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

func (d *KubernetesService) GetPostgresStatus(ctx context.Context, resource Resource) (DatabaseStatus, error) {
	cluster, err := d.getPostgresCluster(ctx, resource)
	if apierrors.IsNotFound(err) {
		return MissingDatabaseStatus, nil
	}
	if err != nil {
		return DatabaseStatus{}, err
	}
	return clusterStatus(cluster), nil
}

// ListPostgresStatuses returns the status of every database in a namespace, by
// resource name, in one request.
func (d *KubernetesService) ListPostgresStatuses(ctx context.Context, namespace string) (map[string]DatabaseStatus, error) {
	list, err := d.dynamicClient.Resource(clusterResource).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	statuses := make(map[string]DatabaseStatus, len(list.Items))
	for i := range list.Items {
		cluster, err := toCluster(&list.Items[i])
		if err != nil {
			return nil, err
		}
		statuses[cluster.Name] = clusterStatus(cluster)
	}
	return statuses, nil
}
