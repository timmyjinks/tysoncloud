//go:build integration

package deploy

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/timmyjinks/tysoncloud/kubernetes"
	"k8s.io/client-go/dynamic"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

func newClusterDeploy(t *testing.T) *DeployService {
	t.Helper()
	config, err := clientcmd.BuildConfigFromFlags("", os.Getenv("KUBECONFIG"))
	if err != nil {
		t.Fatalf("load kubeconfig: %v", err)
	}
	config.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:tc-system:tysoncloud-backend"}
	return NewDeployService(kubernetes.NewKubernetesServiceWithClients(
		"10.96.0.1",
		clientset.NewForConfigOrDie(config),
		gatewayclient.NewForConfigOrDie(config),
		dynamic.NewForConfigOrDie(config),
	))
}

func TestProjectLifecycleAsBackend(t *testing.T) {
	ctx := context.Background()
	d := newClusterDeploy(t)
	for i := range 10 {
		ns := fmt.Sprintf("proj-it-%d-%d", time.Now().UnixNano(), i)
		if err := d.CreateProject(ctx, ns); err != nil {
			t.Fatalf("CreateProject %s: %v", ns, err)
		}
		if err := d.ReconcileProjects(ctx); err != nil {
			t.Fatalf("ReconcileProjects: %v", err)
		}
		if err := d.DeleteProject(ctx, ns); err != nil {
			t.Fatalf("DeleteProject %s: %v", ns, err)
		}
	}
}
