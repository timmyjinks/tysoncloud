package kubernetes

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/timmyjinks/tysoncloud/util"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	appcorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	appmetav1 "k8s.io/client-go/applyconfigurations/meta/v1"
	apprbacv1 "k8s.io/client-go/applyconfigurations/rbac/v1"
)

const projectRole = "tysoncloud-backend"

const accessPoll = 100 * time.Millisecond

var accessTimeout = 10 * time.Second

var projectServiceAccounts = []struct{ namespace, name string }{
	{"tc-system", "tysoncloud-backend"},
}

func isTenantNamespace(name string) bool {
	return strings.HasPrefix(name, "proj-") || strings.HasPrefix(name, "prev-")
}

func (d *KubernetesService) CreateNamespace(ctx context.Context, namespace string) error {
	if !isTenantNamespace(namespace) {
		return fmt.Errorf("refusing to manage non-tenant namespace %q", namespace)
	}
	_, err := d.clientset.CoreV1().Namespaces().Apply(ctx, &appcorev1.NamespaceApplyConfiguration{
		TypeMetaApplyConfiguration: appmetav1.TypeMetaApplyConfiguration{
			APIVersion: util.StringPtr("v1"),
			Kind:       util.StringPtr("Namespace"),
		},
		ObjectMetaApplyConfiguration: &appmetav1.ObjectMetaApplyConfiguration{
			Name: util.StringPtr(namespace),
			Labels: map[string]string{
				"managed-by":                         "tysoncloud",
				"pod-security.kubernetes.io/enforce": "baseline",
				"pod-security.kubernetes.io/warn":    "restricted",
				"pod-security.kubernetes.io/audit":   "restricted",
			},
		},
	}, metav1.ApplyOptions{
		FieldManager: "tysoncloud",
	})
	if err != nil {
		return err
	}

	subjects := make([]apprbacv1.SubjectApplyConfiguration, 0, len(projectServiceAccounts))
	for _, sa := range projectServiceAccounts {
		subjects = append(subjects, apprbacv1.SubjectApplyConfiguration{
			Kind:      util.StringPtr("ServiceAccount"),
			Namespace: util.StringPtr(sa.namespace),
			Name:      util.StringPtr(sa.name),
		})
	}
	_, err = d.clientset.RbacV1().RoleBindings(namespace).Apply(ctx, &apprbacv1.RoleBindingApplyConfiguration{
		TypeMetaApplyConfiguration: appmetav1.TypeMetaApplyConfiguration{
			APIVersion: util.StringPtr("rbac.authorization.k8s.io/v1"),
			Kind:       util.StringPtr("RoleBinding"),
		},
		ObjectMetaApplyConfiguration: &appmetav1.ObjectMetaApplyConfiguration{
			Name:      util.StringPtr(projectRole),
			Namespace: util.StringPtr(namespace),
		},
		RoleRef: &apprbacv1.RoleRefApplyConfiguration{
			APIGroup: util.StringPtr("rbac.authorization.k8s.io"),
			Kind:     util.StringPtr("ClusterRole"),
			Name:     util.StringPtr(projectRole),
		},
		Subjects: subjects,
	}, metav1.ApplyOptions{
		FieldManager: "tysoncloud",
	})
	if err != nil {
		return err
	}
	return d.waitForAccess(ctx, namespace)
}

func (d *KubernetesService) waitForAccess(ctx context.Context, namespace string) error {
	review := &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{
		ResourceAttributes: &authorizationv1.ResourceAttributes{
			Namespace: namespace,
			Verb:      "patch",
			Group:     "networking.k8s.io",
			Resource:  "networkpolicies",
		},
	}}
	ctx, cancel := context.WithTimeout(ctx, accessTimeout)
	defer cancel()
	for {
		res, err := d.clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
		if err == nil && res.Status.Allowed {
			return nil
		}
		select {
		case <-ctx.Done():
			if err != nil {
				return fmt.Errorf("check access to %s: %w", namespace, err)
			}
			return fmt.Errorf("the %s RoleBinding in %s didn't take effect within %s", projectRole, namespace, accessTimeout)
		case <-time.After(accessPoll):
		}
	}
}

func (d *KubernetesService) DeleteNamespace(ctx context.Context, namespace string) error {
	if !isTenantNamespace(namespace) {
		return fmt.Errorf("refusing to delete non-tenant namespace %q", namespace)
	}
	return d.clientset.CoreV1().Namespaces().Delete(ctx, namespace, metav1.DeleteOptions{})
}

func (d *KubernetesService) ListManagedNamespaces(ctx context.Context) ([]string, error) {
	list, err := d.clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{
		LabelSelector: "managed-by=tysoncloud",
	})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(list.Items))
	for _, ns := range list.Items {
		if isTenantNamespace(ns.Name) {
			names = append(names, ns.Name)
		}
	}
	return names, nil
}
