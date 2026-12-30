package kubernetes

import (
	"context"
	"net/url"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestCreateContainerDatabase(t *testing.T) {
	tests := []struct {
		engine, image, dataDir, uriPrefix, uriSuffix string
		port                                         int32
	}{
		{"redis", "redis:8.2", "/data", "redis://default:", "@db-1-rw.proj-1.svc.cluster.local:6379", 6379},
		{"mongodb", "mongo:8.0", "/data/db", "mongodb://app:", "@db-1-rw.proj-1.svc.cluster.local:27017/app?authSource=admin", 27017},
	}
	for _, tt := range tests {
		t.Run(tt.engine, func(t *testing.T) {
			ctx := context.Background()
			svc, cs, _, _ := newTestService(t)
			res := Resource{Namespace: testNS, Name: "db-1", Engine: tt.engine}
			if err := svc.CreateContainerDatabase(ctx, res); err != nil {
				t.Fatal(err)
			}

			secret, err := svc.GetSecret(ctx, Resource{Namespace: testNS, Name: "db-1-app"})
			if err != nil {
				t.Fatal(err)
			}
			if len(secret["password"]) < 20 || secret["uri"] != tt.uriPrefix+secret["password"]+tt.uriSuffix {
				t.Errorf("credentials = %v", secret)
			}
			if _, err := url.Parse(secret["uri"]); err != nil {
				t.Errorf("uri: %v", err)
			}

			service, err := cs.CoreV1().Services(testNS).Get(ctx, "db-1-rw", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if service.Spec.Ports[0].Port != tt.port || service.Spec.Selector[databaseLabel] != "db-1" {
				t.Errorf("service = %+v", service.Spec)
			}

			deployment, err := cs.AppsV1().Deployments(testNS).Get(ctx, "db-1", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			pod := deployment.Spec.Template
			container := pod.Spec.Containers[0]
			if container.Image != tt.image || container.VolumeMounts[0].MountPath != tt.dataDir {
				t.Errorf("container = %+v", container)
			}
			if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType || *deployment.Spec.Replicas != 1 {
				t.Errorf("two pods could share the volume: %+v", deployment.Spec)
			}
			if !*pod.Spec.SecurityContext.RunAsNonRoot || *pod.Spec.AutomountServiceAccountToken {
				t.Errorf("pod security = %+v", pod.Spec)
			}
			if _, ok := pod.Labels["app"]; ok {
				t.Error("the app label is for service pods: tysoncloud-status watches it")
			}
			if pod.Labels["app.kubernetes.io/component"] == "database" {
				t.Error("the label opens egress to the Kubernetes API")
			}
			if strings.Contains(deployment.String(), secret["password"]) {
				t.Error("the deployment has the password in it")
			}

			claim, err := cs.CoreV1().PersistentVolumeClaims(testNS).Get(ctx, "db-1", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if size := claim.Spec.Resources.Requests.Storage().String(); size != "5Gi" {
				t.Errorf("default storage = %s", size)
			}

			res.StorageGB = 50
			if err := svc.CreateContainerDatabase(ctx, res); err != nil {
				t.Fatalf("saving again: %v", err)
			}
			again, _ := svc.GetSecret(ctx, Resource{Namespace: testNS, Name: "db-1-app"})
			if again["password"] != secret["password"] {
				t.Error("saving a database changed its password")
			}
			claim, _ = cs.CoreV1().PersistentVolumeClaims(testNS).Get(ctx, "db-1", metav1.GetOptions{})
			if size := claim.Spec.Resources.Requests.Storage().String(); size != "5Gi" {
				t.Errorf("resized a volume that local-path can't expand: %s", size)
			}

			for range 2 {
				if err := svc.DeleteContainerDatabase(ctx, res); err != nil {
					t.Fatalf("delete: %v", err)
				}
			}
			_, deploymentErr := cs.AppsV1().Deployments(testNS).Get(ctx, "db-1", metav1.GetOptions{})
			_, serviceErr := cs.CoreV1().Services(testNS).Get(ctx, "db-1-rw", metav1.GetOptions{})
			_, claimErr := cs.CoreV1().PersistentVolumeClaims(testNS).Get(ctx, "db-1", metav1.GetOptions{})
			_, secretErr := cs.CoreV1().Secrets(testNS).Get(ctx, "db-1-app", metav1.GetOptions{})
			for kind, err := range map[string]error{"deployment": deploymentErr, "service": serviceErr, "volume": claimErr, "secret": secretErr} {
				if !apierrors.IsNotFound(err) {
					t.Errorf("%s left behind: %v", kind, err)
				}
			}
		})
	}
}

func TestCreateContainerDatabaseUnknownEngine(t *testing.T) {
	svc, cs, _, _ := newTestService(t)
	if err := svc.CreateContainerDatabase(context.Background(), Resource{Namespace: testNS, Name: "db", Engine: "mysql"}); err == nil {
		t.Fatal("accepted an unknown engine")
	}
	if len(cs.Actions()) != 0 {
		t.Fatalf("actions = %v", cs.Actions())
	}
}

func containerDatabaseDeployment(name string, status appsv1.DeploymentStatus) *appsv1.Deployment {
	return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNS, Labels: databaseLabels(name)}, Status: status}
}

func TestContainerDatabaseStatus(t *testing.T) {
	failing := func(kind appsv1.DeploymentConditionType, status corev1.ConditionStatus, message string) appsv1.DeploymentStatus {
		return appsv1.DeploymentStatus{Conditions: []appsv1.DeploymentCondition{{Type: kind, Status: status, Message: message}}}
	}
	want := map[string]DatabaseStatus{
		"new":     {DatabasePending, "Waiting for the database to start"},
		"ready":   {DatabaseRunning, ""},
		"quota":   {DatabaseFailed, "exceeded quota"},
		"stalled": {DatabaseFailed, "timed out progressing"},
	}
	svc, _, _, _ := newTestService(t,
		containerDatabaseDeployment("new", appsv1.DeploymentStatus{}),
		containerDatabaseDeployment("ready", appsv1.DeploymentStatus{ReadyReplicas: 1}),
		containerDatabaseDeployment("quota", failing(appsv1.DeploymentReplicaFailure, corev1.ConditionTrue, "exceeded quota")),
		containerDatabaseDeployment("stalled", failing(appsv1.DeploymentProgressing, corev1.ConditionFalse, "timed out progressing")),
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "svc-web", Namespace: testNS, Labels: map[string]string{"app": "svc-web"}}},
	)

	listed, err := svc.ListContainerDatabaseStatuses(context.Background(), testNS)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != len(want) {
		t.Errorf("listed = %v", listed)
	}
	for name, status := range want {
		got, err := svc.GetContainerDatabaseStatus(context.Background(), Resource{Namespace: testNS, Name: name})
		if err != nil || got != status || listed[name] != status {
			t.Errorf("%s: get = %+v (%v), list = %+v, want %+v", name, got, err, listed[name], status)
		}
	}
	if got, err := svc.GetContainerDatabaseStatus(context.Background(), Resource{Namespace: testNS, Name: "gone"}); err != nil || got != MissingDatabaseStatus {
		t.Errorf("missing = %+v, %v", got, err)
	}
}

func TestGetContainerDatabaseLogs(t *testing.T) {
	pod := func(name string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name + "-abc", Namespace: testNS, Labels: databaseLabels(name)},
			Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
				{Name: "redis", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
			}},
		}
	}
	svc, _, _, _ := newTestService(t, containerDatabaseDeployment("db", appsv1.DeploymentStatus{ReadyReplicas: 1}), pod("db"), pod("other"))

	lines := make(chan string, 10)
	if err := svc.GetContainerDatabaseLogs(context.Background(), Resource{Namespace: testNS, Name: "db", Engine: "redis"}, lines); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || <-lines != "fake logs" {
		t.Fatal("a healthy database should get its logs and nothing else")
	}
}

func TestGetContainerDatabaseLogsExplainsACrash(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "db-abc", Namespace: testNS, Labels: databaseLabels("db")},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:                 "mongodb",
			State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
			LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "Error", ExitCode: 139}},
		}}},
	}
	svc, _, _, _ := newTestService(t, containerDatabaseDeployment("db", appsv1.DeploymentStatus{}), pod)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lines := make(chan string, 20)
	go func() {
		_ = svc.GetContainerDatabaseLogs(ctx, Resource{Namespace: testNS, Name: "db", Engine: "mongodb"}, lines)
	}()
	want := []string{
		"Waiting for the database to start",
		"pod db-abc, container mongodb waiting: CrashLoopBackOff",
		"pod db-abc, container mongodb terminated: Error (exit 139)",
		"last output of pod db-abc, container mongodb:",
		"fake logs",
	}
	for i, line := range readLines(t, lines, len(want)) {
		if line != want[i] {
			t.Errorf("line %d = %q, want %q", i, line, want[i])
		}
	}
}

func TestFormatMongoDBLine(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain text", "plain text"},
		{`{"ok":1}`, `{"ok":1}`},
		{
			`{"t":{"$date":"2026-01-01T00:00:00.000+00:00"},"s":"I","c":"NETWORK","id":23016,"ctx":"listener","msg":"Waiting for connections","attr":{"port":27017}}`,
			"2026-01-01T00:00:00.000+00:00 I NETWORK: Waiting for connections",
		},
		{
			`{"t":{"$date":"T"},"s":"I","c":"ACCESS","msg":"Authentication failed","attr":{"user":"app","error":"AuthenticationFailed: SCRAM failed"}}`,
			"T I ACCESS: Authentication failed: AuthenticationFailed: SCRAM failed",
		},
		{
			`{"t":{"$date":"T"},"s":"E","c":"STORAGE","msg":"Failed","attr":{"error":{"code":1,"codeName":"DiskFull","errmsg":"no space"}}}`,
			"T E STORAGE: Failed: DiskFull no space",
		},
		{
			`{"t":{"$date":"T"},"s":"I","c":"COMMAND","msg":"Slow query","attr":{"command":{"find":"users","filter":{"token":"hunter2"}}}}`,
			"T I COMMAND: Slow query",
		},
	}
	for _, tt := range tests {
		if got := formatMongoDBLine(tt.in); got != tt.want {
			t.Errorf("formatMongoDBLine(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
