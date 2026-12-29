package deploy

import (
	"context"

	"github.com/timmyjinks/tysoncloud/kubernetes"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func (d *DeployService) GetServiceLogs(ctx context.Context, service Service, lines chan string) error {
	return d.svc.GetDeploymentLogs(ctx, ServiceToResource(service), lines)
}

func (d *DeployService) GetServiceDiagnosticLogs(ctx context.Context, service Service, lines chan string) error {
	return d.svc.GetDeploymentDiagnosticLogs(ctx, ServiceToResource(service), lines)
}

func (d *DeployService) GetServicePreviousLogs(ctx context.Context, service Service, lines chan string) error {
	return d.svc.GetDeploymentPreviousLogs(ctx, ServiceToResource(service), lines)
}

func (d *DeployService) IsDown(ctx context.Context, service Service) (bool, error) {
	return d.svc.IsDown(ctx, ServiceToResource(service))
}

func (d *DeployService) RunningPod(ctx context.Context, service Service) (string, error) {
	return d.svc.RunningPod(ctx, ServiceToResource(service))
}

func (d *DeployService) Exec(ctx context.Context, service Service, pod string, opts kubernetes.ExecOptions) error {
	return d.svc.Exec(ctx, ServiceToResource(service), pod, opts)
}

// StartPull and WaitForPull fetch the new image of a service with a volume while
// its old pod keeps running. See the kubernetes package.
func (d *DeployService) StartPull(ctx context.Context, service Service) (string, error) {
	return d.svc.StartPull(ctx, ServiceToResource(service))
}

func (d *DeployService) WaitForPull(ctx context.Context, service Service, pull string, onFailing func()) (bool, error) {
	return d.svc.WaitForPull(ctx, ServiceToResource(service), pull, onFailing)
}

func (d *DeployService) RunsUnchanged(ctx context.Context, service Service) (bool, error) {
	return d.svc.RunsUnchanged(ctx, ServiceToResource(service))
}

func (d *DeployService) DeployedImage(ctx context.Context, service Service) (string, error) {
	return d.svc.DeployedImage(ctx, ServiceToResource(service))
}

// Visibility reads whether a service is public right now. It is called again
// after a deploy because the answer can change during a long build.
type Visibility func() (public bool, err error)

func (d *DeployService) CreateService(ctx context.Context, service Service, visibility Visibility) error {
	public, err := visibility()
	if err != nil {
		return err
	}
	if !public {
		if err := d.applyRoute(ctx, service, false); err != nil {
			return err
		}
	}

	if err := d.svc.CreateService(ctx, ServiceToResource(service)); err != nil {
		return err
	}

	if len(service.Env) != 0 {
		if err := d.svc.CreateSecret(ctx, ServiceToResource(service)); err != nil {
			return err
		}
	} else {
		if err := d.svc.DeleteSecret(ctx, ServiceToResource(service)); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}

	// Services deployed before autoscaling was removed may still have an HPA.
	if err := d.svc.DeleteHPA(ctx, ServiceToResource(service)); err != nil {
		return err
	}

	if err := d.svc.CreateDeployment(ctx, ServiceToResource(service)); err != nil {
		return err
	}

	return d.SyncRoute(ctx, service, visibility)
}

// SyncRoute adds or removes the HTTPRoute to match the service's visibility. It
// reads the visibility again after each change, so a deploy that overlaps with
// a switch to private can't leave the route behind.
func (d *DeployService) SyncRoute(ctx context.Context, service Service, visibility Visibility) error {
	applied, err := visibility()
	for err == nil {
		if err := d.applyRoute(ctx, service, applied); err != nil {
			return err
		}
		var current bool
		current, err = visibility()
		if err == nil && current == applied {
			return nil
		}
		applied = current
	}
	return err
}

func (d *DeployService) applyRoute(ctx context.Context, service Service, public bool) error {
	if public {
		return d.svc.CreateHTTPRoute(ctx, ServiceToResource(service))
	}
	if err := d.svc.DeleteHTTPRoute(ctx, ServiceToResource(service)); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func (d *DeployService) GetServiceEnv(ctx context.Context, service Service) (map[string]string, error) {
	return d.svc.GetSecret(ctx, ServiceToResource(service))
}

func (d *DeployService) DeleteService(ctx context.Context, service Service) error {
	if err := d.svc.CancelPull(ctx, ServiceToResource(service)); err != nil {
		return err
	}

	if err := d.svc.DeleteSecret(ctx, ServiceToResource(service)); err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	if err := d.svc.DeletePVC(ctx, ServiceToResource(service)); err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	if err := d.svc.DeleteHPA(ctx, ServiceToResource(service)); err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	if err := d.svc.DeleteDeployment(ctx, ServiceToResource(service)); err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	if err := d.svc.DeleteService(ctx, ServiceToResource(service)); err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	if err := d.svc.DeleteHTTPRoute(ctx, ServiceToResource(service)); err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	return nil
}
