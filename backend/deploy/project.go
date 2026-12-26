package deploy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
)

func (d *DeployService) CreateProject(ctx context.Context, namespace string) error {
	err := d.svc.CreateNamespace(ctx, namespace)
	if err != nil {
		return err
	}

	for _, setup := range []func(context.Context, string) error{
		d.svc.CreateNetworkPolicy,
		d.svc.CreateResourceQuota,
		d.svc.CreateLimitRange,
	} {
		if err := setup(ctx, namespace); err != nil {
			if cleanupErr := d.svc.DeleteNamespace(ctx, namespace); cleanupErr != nil {
				slog.Error(cleanupErr.Error())
			}
			return err
		}
	}
	return nil
}

func (d *DeployService) ReconcileProjects(ctx context.Context) error {
	namespaces, err := d.svc.ListManagedNamespaces(ctx)
	if err != nil {
		return err
	}
	for _, namespace := range namespaces {
		for _, apply := range []func(context.Context, string) error{
			d.svc.CreateNamespace,
			d.svc.CreateNetworkPolicy,
			d.svc.CreateResourceQuota,
			d.svc.CreateLimitRange,
			d.svc.ReconcileRegistryPullSecret,
		} {
			if err := apply(ctx, namespace); err != nil {
				slog.Error("reconcile project namespace failed", "namespace", namespace, "err", err)
			}
		}
	}
	slog.Info("reconciled project namespaces", "count", len(namespaces))
	return nil
}

func (d *DeployService) ReconcileNetworkPolicies(ctx context.Context) error {
	namespaces, err := d.svc.ListManagedNamespaces(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, namespace := range namespaces {
		if err := d.svc.CreateNetworkPolicy(ctx, namespace); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", namespace, err))
		}
	}
	return errors.Join(errs...)
}

func (d *DeployService) DeleteProject(ctx context.Context, namespace string) error {
	err := d.svc.DeleteNamespace(ctx, namespace)
	if err != nil {
		return err
	}

	return nil
}
