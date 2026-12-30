package kubernetes

import (
	"context"
	"slices"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const revisionAnnotation = "deployment.kubernetes.io/revision"

func (d *KubernetesService) ImagesInUse(ctx context.Context) ([]string, error) {
	deployments, err := d.clientset.AppsV1().Deployments(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	replicaSets, err := d.clientset.AppsV1().ReplicaSets(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	pods, err := d.clientset.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	var images []string
	for _, deployment := range deployments.Items {
		images = append(images, specImages(deployment.Spec.Template.Spec)...)
	}
	for _, rs := range neededReplicaSets(replicaSets.Items) {
		images = append(images, specImages(rs.Spec.Template.Spec)...)
	}
	for _, pod := range pods.Items {
		images = append(images, specImages(pod.Spec)...)
		for _, status := range slices.Concat(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses, pod.Status.EphemeralContainerStatuses) {
			images = append(images, status.Image, status.ImageID)
		}
	}
	images = slices.DeleteFunc(images, func(image string) bool { return image == "" })
	slices.Sort(images)
	return slices.Compact(images), nil
}

func neededReplicaSets(all []appsv1.ReplicaSet) []appsv1.ReplicaSet {
	revisions := map[types.UID][]int{}
	revision := func(rs appsv1.ReplicaSet) (types.UID, int, bool) {
		owner := metav1.GetControllerOf(&rs)
		n, err := strconv.Atoi(rs.Annotations[revisionAnnotation])
		if owner == nil || err != nil {
			return "", 0, false
		}
		return owner.UID, n, true
	}
	for _, rs := range all {
		if owner, n, ok := revision(rs); ok {
			revisions[owner] = append(revisions[owner], n)
		}
	}
	for _, numbers := range revisions {
		slices.Sort(numbers)
	}

	var needed []appsv1.ReplicaSet
	for _, rs := range all {
		owner, n, ok := revision(rs)
		active := rs.Spec.Replicas == nil || *rs.Spec.Replicas > 0 || rs.Status.Replicas > 0
		numbers := revisions[owner]
		if active || !ok || n >= numbers[max(0, len(numbers)-2)] {
			needed = append(needed, rs)
		}
	}
	return needed
}

func specImages(spec corev1.PodSpec) []string {
	var images []string
	for _, c := range slices.Concat(spec.InitContainers, spec.Containers) {
		images = append(images, c.Image)
	}
	for _, c := range spec.EphemeralContainers {
		images = append(images, c.Image)
	}
	return images
}
