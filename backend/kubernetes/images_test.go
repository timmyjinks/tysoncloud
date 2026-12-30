package kubernetes

import (
	"errors"
	"slices"
	"testing"

	"github.com/timmyjinks/tysoncloud/util"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func podSpec(images ...string) corev1.PodSpec {
	var spec corev1.PodSpec
	for _, image := range images {
		spec.Containers = append(spec.Containers, corev1.Container{Name: image, Image: image})
	}
	return spec
}

func replicaSet(owner, revision string, replicas int32, image string) *appsv1.ReplicaSet {
	return &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       "proj-1",
			Name:            owner + "-" + image,
			Annotations:     map[string]string{revisionAnnotation: revision},
			OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: owner, UID: types.UID(owner), Controller: util.BoolPtr(true)}},
		},
		Spec: appsv1.ReplicaSetSpec{Replicas: &replicas, Template: corev1.PodTemplateSpec{Spec: podSpec(image)}},
	}
}

func TestImagesInUse(t *testing.T) {
	init := podSpec("running")
	init.InitContainers = []corev1.Container{{Name: "init", Image: "init"}}
	unowned := replicaSet("svc-a", "1", 0, "unowned")
	unowned.OwnerReferences = nil
	objects := []runtime.Object{
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "proj-1", Name: "svc-a"}, Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: podSpec("deployed")}}},
		replicaSet("svc-a", "12", 1, "current"),
		replicaSet("svc-a", "11", 0, "previous"),
		replicaSet("svc-a", "9", 0, "outdated"),
		replicaSet("svc-a", "8", 1, "draining"),
		replicaSet("svc-a", "unknown", 0, "unnumbered"),
		replicaSet("svc-b", "1", 0, "only"),
		unowned,
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Namespace: "prev-1", Name: "svc-c-1"},
			Spec:       init,
			Status:     corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Image: "running", ImageID: "running@sha256:1"}}},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Namespace: "proj-2", Name: "svc-d-pull-abcde", Labels: map[string]string{pullLabel: "svc-d"}},
			Spec:       podSpec("pulling"),
		},
	}
	got, err := (&KubernetesService{clientset: fake.NewClientset(objects...)}).ImagesInUse(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"current", "deployed", "draining", "init", "only", "previous", "pulling", "running", "running@sha256:1", "unnumbered", "unowned"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestImagesInUseFailsWhenAnythingCannotBeListed(t *testing.T) {
	for _, resource := range []string{"deployments", "replicasets", "pods"} {
		t.Run(resource, func(t *testing.T) {
			clientset := fake.NewClientset()
			clientset.PrependReactor("list", resource, func(clienttesting.Action) (bool, runtime.Object, error) {
				return true, nil, errors.New("forbidden")
			})
			if images, err := (&KubernetesService{clientset: clientset}).ImagesInUse(t.Context()); err == nil {
				t.Errorf("got %v without an error", images)
			}
		})
	}
}
