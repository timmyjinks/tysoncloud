package deploy

import (
	"context"
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	gatewayfake "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned/fake"

	"github.com/timmyjinks/tysoncloud/kubernetes"
)

const testNS = "proj-1"

func newTestDeploy(t *testing.T, objects ...runtime.Object) (*DeployService, *fake.Clientset, *gatewayfake.Clientset) {
	t.Helper()
	cs := fake.NewClientset(objects...)
	cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview).DeepCopy()
		review.Status.Allowed = true
		return true, review, nil
	})
	gw := gatewayfake.NewClientset()
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	return NewDeployService(kubernetes.NewKubernetesServiceWithClients("10.0.0.1", cs, gw, dyn)), cs, gw
}

func TestServiceToResource(t *testing.T) {
	s := Service{Namespace: testNS, Name: "web", Hostname: "web.example.com", Env: map[string][]byte{"A": []byte("1")}, Image: "nginx", Port: 80}
	r := ServiceToResource(s)
	if r.Namespace != s.Namespace || r.Name != s.Name || r.Hostname != s.Hostname || r.Image != s.Image || r.Port != s.Port || string(r.Env["A"]) != "1" {
		t.Fatalf("resource = %+v, want fields copied from %+v", r, s)
	}
}

func TestCreateServiceCreatesAllResources(t *testing.T) {
	ctx := context.Background()
	d, cs, gw := newTestDeploy(t)
	s := Service{Namespace: testNS, Name: "web", Hostname: "web.example.com", Image: "nginx", Port: 80, Env: map[string][]byte{"A": []byte("1")}}

	if err := d.CreateService(ctx, s, always(true)); err != nil {
		t.Fatalf("CreateService: %v", err)
	}

	if _, err := cs.CoreV1().Services(testNS).Get(ctx, "web", metav1.GetOptions{}); err != nil {
		t.Errorf("k8s service missing: %v", err)
	}
	if _, err := cs.CoreV1().Secrets(testNS).Get(ctx, "web", metav1.GetOptions{}); err != nil {
		t.Errorf("secret missing: %v", err)
	}
	if _, err := cs.AppsV1().Deployments(testNS).Get(ctx, "web", metav1.GetOptions{}); err != nil {
		t.Errorf("deployment missing: %v", err)
	}
	if _, err := cs.AutoscalingV2().HorizontalPodAutoscalers(testNS).Get(ctx, "web", metav1.GetOptions{}); err != nil {
		t.Errorf("hpa missing: %v", err)
	}
	if _, err := gw.GatewayV1().HTTPRoutes(testNS).Get(ctx, "web", metav1.GetOptions{}); err != nil {
		t.Errorf("httproute missing: %v", err)
	}

	env, err := d.GetServiceEnv(ctx, s)
	if err != nil || env["A"] != "1" {
		t.Fatalf("GetServiceEnv = %v, %v", env, err)
	}
}

func TestCreateServiceWithoutEnvRemovesSecret(t *testing.T) {
	ctx := context.Background()
	stale := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: testNS}, Data: map[string][]byte{"OLD": []byte("x")}}
	d, cs, _ := newTestDeploy(t, stale)

	if err := d.CreateService(ctx, Service{Namespace: testNS, Name: "web", Image: "nginx", Port: 80}, always(true)); err != nil {
		t.Fatalf("CreateService: %v", err)
	}
	if _, err := cs.CoreV1().Secrets(testNS).Get(ctx, "web", metav1.GetOptions{}); err == nil {
		t.Fatalf("stale secret not removed when env is empty")
	}

	if err := d.CreateService(ctx, Service{Namespace: testNS, Name: "web", Image: "nginx", Port: 80}, always(true)); err != nil {
		t.Fatalf("CreateService with no existing secret: %v", err)
	}
}

func TestCreateServiceStopsOnError(t *testing.T) {
	ctx := context.Background()
	d, cs, _ := newTestDeploy(t)
	cs.PrependReactor("patch", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("deployment apply failed")
	})

	err := d.CreateService(ctx, Service{Namespace: testNS, Name: "web", Image: "nginx", Port: 80}, always(true))
	if err == nil || err.Error() != "deployment apply failed" {
		t.Fatalf("err = %v, want deployment apply failed", err)
	}
	if _, err := cs.AutoscalingV2().HorizontalPodAutoscalers(testNS).Get(ctx, "web", metav1.GetOptions{}); err == nil {
		t.Fatalf("hpa created after deployment failure")
	}
}

func TestDeleteServiceIsIdempotent(t *testing.T) {
	ctx := context.Background()
	d, cs, gw := newTestDeploy(t)
	s := Service{Namespace: testNS, Name: "web", Hostname: "web.example.com", Image: "nginx", Port: 80, Env: map[string][]byte{"A": []byte("1")}}

	if err := d.CreateService(ctx, s, always(true)); err != nil {
		t.Fatalf("CreateService: %v", err)
	}
	if err := d.DeleteService(ctx, s); err != nil {
		t.Fatalf("DeleteService: %v", err)
	}
	if _, err := cs.AppsV1().Deployments(testNS).Get(ctx, "web", metav1.GetOptions{}); err == nil {
		t.Errorf("deployment still exists")
	}
	if _, err := cs.CoreV1().Services(testNS).Get(ctx, "web", metav1.GetOptions{}); err == nil {
		t.Errorf("k8s service still exists")
	}
	if _, err := gw.GatewayV1().HTTPRoutes(testNS).Get(ctx, "web", metav1.GetOptions{}); err == nil {
		t.Errorf("httproute still exists")
	}

	if err := d.DeleteService(ctx, s); err != nil {
		t.Fatalf("second DeleteService = %v, want nil when everything is already gone", err)
	}
}

func TestDeleteServicePropagatesRealErrors(t *testing.T) {
	d, cs, _ := newTestDeploy(t)
	cs.PrependReactor("delete", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("api down")
	})
	if err := d.DeleteService(context.Background(), Service{Namespace: testNS, Name: "web"}); err == nil {
		t.Fatalf("expected non-NotFound error to propagate")
	}
}

func TestCreateProject(t *testing.T) {
	ctx := context.Background()
	d, cs, _ := newTestDeploy(t)

	if err := d.CreateProject(ctx, testNS); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if _, err := cs.CoreV1().Namespaces().Get(ctx, testNS, metav1.GetOptions{}); err != nil {
		t.Fatalf("namespace missing: %v", err)
	}
	policies, _ := cs.NetworkingV1().NetworkPolicies(testNS).List(ctx, metav1.ListOptions{})
	if len(policies.Items) != 2 {
		t.Fatalf("network policies = %d, want 2", len(policies.Items))
	}

	if err := d.DeleteProject(ctx, testNS); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if _, err := cs.CoreV1().Namespaces().Get(ctx, testNS, metav1.GetOptions{}); err == nil {
		t.Fatalf("namespace still exists after DeleteProject")
	}
}

func TestReconcileProjects(t *testing.T) {
	ctx := context.Background()
	legacy := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   "proj-legacy",
		Labels: map[string]string{"managed-by": "tysoncloud"},
	}}
	system := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   "tc-system",
		Labels: map[string]string{"managed-by": "tysoncloud"},
	}}
	d, cs, _ := newTestDeploy(t, legacy, system)
	if err := d.CreateProject(ctx, testNS); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	if err := d.ReconcileProjects(ctx); err != nil {
		t.Fatalf("ReconcileProjects: %v", err)
	}
	for _, ns := range []string{"proj-legacy", testNS} {
		if _, err := cs.RbacV1().RoleBindings(ns).Get(ctx, "tysoncloud-backend", metav1.GetOptions{}); err != nil {
			t.Fatalf("%s: role binding: %v", ns, err)
		}
	}
	legacyPolicies, _ := cs.NetworkingV1().NetworkPolicies("proj-legacy").List(ctx, metav1.ListOptions{})
	if len(legacyPolicies.Items) != 0 {
		t.Fatalf("reconcile applied %d network policies, want none", len(legacyPolicies.Items))
	}
	policies, _ := cs.NetworkingV1().NetworkPolicies("tc-system").List(ctx, metav1.ListOptions{})
	bindings, _ := cs.RbacV1().RoleBindings("tc-system").List(ctx, metav1.ListOptions{})
	if len(policies.Items) != 0 || len(bindings.Items) != 0 {
		t.Fatalf("tc-system reconciled as a project: %d policies, %d role bindings", len(policies.Items), len(bindings.Items))
	}
}

func TestCreateProjectRollsBackNamespace(t *testing.T) {
	ctx := context.Background()
	d, cs, _ := newTestDeploy(t)
	cs.PrependReactor("patch", "networkpolicies", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("policy failed")
	})

	if err := d.CreateProject(ctx, testNS); err == nil {
		t.Fatalf("expected error when network policy fails")
	}
	if _, err := cs.CoreV1().Namespaces().Get(ctx, testNS, metav1.GetOptions{}); err == nil {
		t.Fatalf("namespace not cleaned up after network policy failure")
	}
}

func TestDatabaseUnsupportedEngine(t *testing.T) {
	d, _, _ := newTestDeploy(t)
	db := Database{Namespace: testNS, Name: "db", Engine: "mysql"}
	if err := d.CreateDatabase(context.Background(), db); err == nil {
		t.Fatalf("CreateDatabase accepted unsupported engine")
	}
	if err := d.DeleteDatabase(context.Background(), db); err == nil {
		t.Fatalf("DeleteDatabase accepted unsupported engine")
	}
}

func TestVolumeAttachDetach(t *testing.T) {
	ctx := context.Background()
	existing := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: testNS},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "web"}}},
			},
		},
	}
	d, cs, _ := newTestDeploy(t, existing)
	s := Service{Namespace: testNS, Name: "web"}

	if err := d.AttachVolume(ctx, s, Volume{MountPath: "/data", StorageGB: 2}); err != nil {
		t.Fatalf("AttachVolume: %v", err)
	}
	if _, err := cs.CoreV1().PersistentVolumeClaims(testNS).Get(ctx, "web", metav1.GetOptions{}); err != nil {
		t.Fatalf("pvc missing: %v", err)
	}
	dep, _ := cs.AppsV1().Deployments(testNS).Get(ctx, "web", metav1.GetOptions{})
	if mounts := dep.Spec.Template.Spec.Containers[0].VolumeMounts; len(mounts) != 1 || mounts[0].MountPath != "/data" {
		t.Fatalf("mounts = %+v", mounts)
	}

	if err := d.DetachVolume(ctx, s); err != nil {
		t.Fatalf("DetachVolume: %v", err)
	}
	if _, err := cs.CoreV1().PersistentVolumeClaims(testNS).Get(ctx, "web", metav1.GetOptions{}); err == nil {
		t.Fatalf("pvc still exists after detach")
	}
}

func always(public bool) Visibility {
	return func() (bool, error) { return public, nil }
}

func hasRoute(t *testing.T, gw *gatewayfake.Clientset) bool {
	t.Helper()
	_, err := gw.GatewayV1().HTTPRoutes(testNS).Get(context.Background(), "web", metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

func TestPrivateServiceHasNoRoute(t *testing.T) {
	ctx := context.Background()
	d, cs, gw := newTestDeploy(t)
	s := Service{Namespace: testNS, Name: "web", Hostname: "web.example.com", Image: "nginx", Port: 80}

	for i, public := range []bool{false, false, true, false, true} {
		if err := d.CreateService(ctx, s, always(public)); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got := hasRoute(t, gw); got != public {
			t.Errorf("step %d: route exists = %v, want %v", i, got, public)
		}
		if _, err := cs.CoreV1().Services(testNS).Get(ctx, "web", metav1.GetOptions{}); err != nil {
			t.Errorf("step %d: k8s service missing: %v", i, err)
		}
	}
}

func TestPrivateServiceLosesRouteEvenIfDeployFails(t *testing.T) {
	ctx := context.Background()
	d, cs, gw := newTestDeploy(t)
	s := Service{Namespace: testNS, Name: "web", Hostname: "web.example.com", Image: "nginx", Port: 80}
	if err := d.CreateService(ctx, s, always(true)); err != nil {
		t.Fatal(err)
	}
	cs.PrependReactor("patch", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("deployment apply failed")
	})
	if err := d.CreateService(ctx, s, always(false)); err == nil {
		t.Fatal("want the deployment error")
	}
	if hasRoute(t, gw) {
		t.Error("route still exists")
	}
}

func TestSwitchToPrivateDuringDeploy(t *testing.T) {
	d, _, gw := newTestDeploy(t)
	public := true
	gw.PrependReactor("patch", "httproutes", func(k8stesting.Action) (bool, runtime.Object, error) {
		public = false
		return false, nil, nil
	})
	s := Service{Namespace: testNS, Name: "web", Hostname: "web.example.com", Image: "nginx", Port: 80}
	if err := d.CreateService(context.Background(), s, func() (bool, error) { return public, nil }); err != nil {
		t.Fatal(err)
	}
	if public || hasRoute(t, gw) {
		t.Errorf("public = %v, route exists = %v; want neither", public, hasRoute(t, gw))
	}
}

func TestUnknownVisibilityCreatesNoRoute(t *testing.T) {
	d, _, gw := newTestDeploy(t)
	s := Service{Namespace: testNS, Name: "web", Hostname: "web.example.com", Image: "nginx", Port: 80}
	if err := d.CreateService(context.Background(), s, func() (bool, error) { return true, errors.New("db down") }); err == nil {
		t.Fatal("want the lookup error")
	}
	if hasRoute(t, gw) {
		t.Error("route created without knowing the visibility")
	}
}
