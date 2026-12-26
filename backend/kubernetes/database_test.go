package kubernetes

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func addCluster(t *testing.T, dyn *dynamicfake.FakeDynamicClient, name, phase string, ready int) {
	t.Helper()
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&cnpgv1.Cluster{
		TypeMeta:   metav1.TypeMeta{APIVersion: "postgresql.cnpg.io/v1", Kind: "Cluster"},
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNS},
		Spec:       cnpgv1.ClusterSpec{Instances: 1},
		Status:     cnpgv1.ClusterStatus{Phase: phase, ReadyInstances: ready},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Resource(clusterResource).Namespace(testNS).Create(context.Background(), &unstructured.Unstructured{Object: obj}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresStatus(t *testing.T) {
	tests := []struct {
		name  string
		phase string
		ready int
		want  DatabaseStatus
	}{
		{"new", "", 0, DatabaseStatus{DatabasePending, "Waiting for the database to be set up"}},
		{"setting-up", cnpgv1.PhaseFirstPrimary, 0, DatabaseStatus{DatabasePending, cnpgv1.PhaseFirstPrimary}},
		{"healthy", cnpgv1.PhaseHealthy, 1, DatabaseStatus{DatabaseRunning, ""}},
		{"busy", cnpgv1.PhaseApplyingConfiguration, 1, DatabaseStatus{DatabaseRunning, cnpgv1.PhaseApplyingConfiguration}},
		{"lost", cnpgv1.PhaseHealthy, 0, DatabaseStatus{DatabasePending, "No instance is ready"}},
		{"broken", cnpgv1.PhaseUnrecoverable, 0, DatabaseStatus{DatabaseFailed, cnpgv1.PhaseUnrecoverable}},
	}
	svc, _, _, dyn := newTestService(t)
	for _, tt := range tests {
		addCluster(t, dyn, tt.name, tt.phase, tt.ready)
	}

	listed, err := svc.ListPostgresStatuses(context.Background(), testNS)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		got, err := svc.GetPostgresStatus(context.Background(), Resource{Namespace: testNS, Name: tt.name})
		if err != nil || got != tt.want || listed[tt.name] != tt.want {
			t.Errorf("%s: get = %+v (%v), list = %+v, want %+v", tt.name, got, err, listed[tt.name], tt.want)
		}
	}

	got, err := svc.GetPostgresStatus(context.Background(), Resource{Namespace: testNS, Name: "gone"})
	if err != nil || got != MissingDatabaseStatus {
		t.Errorf("missing cluster = %+v, %v", got, err)
	}
}

func TestFormatCNPGLine(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain text", "plain text"},
		{`{"level":"info"}`, `{"level":"info"}`},
		{
			`{"level":"info","ts":"2026-01-01T00:00:00Z","logger":"initdb","msg":"creating configuration files ... ok","pipe":"stdout"}`,
			"2026-01-01T00:00:00Z INFO initdb: creating configuration files ... ok",
		},
		{
			`{"level":"error","ts":"2026-01-01T00:00:00Z","msg":"Error while bootstrapping data directory","error":"exit status 1","stacktrace":"long"}`,
			"2026-01-01T00:00:00Z ERROR Error while bootstrapping data directory: exit status 1",
		},
		{
			`{"level":"info","logger":"postgres","msg":"record","record":{"log_time":"2026-01-01 00:00:00 UTC","error_severity":"ERROR","message":"relation \"x\" does not exist","detail":"d","hint":"h","query":"select 'hunter2'"}}`,
			`2026-01-01 00:00:00 UTC ERROR postgres: relation "x" does not exist | detail: d | hint: h`,
		},
	}
	for _, tt := range tests {
		if got := formatCNPGLine(tt.in); got != tt.want {
			t.Errorf("formatCNPGLine(%s)\n got %q\nwant %q", tt.in, got, tt.want)
		}
	}
}

func TestRedactCredentials(t *testing.T) {
	const password = "s3cretGenerated"
	secrets := []string{
		"the value is s3cretGenerated here",
		`ALTER ROLE app WITH PASSWORD 'hunter2'`,
		`create user x password E'hun\'ter2' login`,
		`ALTER ROLE app PASSWORD 'it''s hunter2`,
		`ALTER ROLE app PASSWORD $$hunter2$$`,
		`dsn: host=db user=app password=hunter2 dbname=app`,
		`dsn: password='hunter2 with spaces'`,
		`PGPASSWORD=hunter2 psql`,
		`{"password":"hunter2"}`,
		`dial postgresql://app:hunter2@db-rw:5432/app failed`,
		`jdbc:postgresql://db/app?password=hunter2&user=app`,
		`role has SCRAM-SHA-256$4096:aHVudGVyMg==$aHVudGVyMg==:aHVudGVyMg==`,
		`role has md50123456789abcdef0123456789abcdef`,
	}
	for _, line := range secrets {
		got := redactCredentials(line, password)
		for _, leak := range []string{password, "hunter2", "ter2", "aHVudGVyMg", "0123456789abcdef"} {
			if strings.Contains(got, leak) {
				t.Errorf("redactCredentials(%q) = %q, leaks %q", line, got, leak)
			}
		}
	}

	intact := []string{
		`FATAL: password authentication failed for user "app"`,
		`no password supplied`,
		`secrets "db-1-app" not found`,
		`connecting to postgres://db-rw:5432/app: connection refused`,
	}
	for _, line := range intact {
		if got := redactCredentials(line, password); got != line {
			t.Errorf("redactCredentials(%q) = %q, want it unchanged", line, got)
		}
	}
}

func databasePod(name, job string, status corev1.PodStatus) *corev1.Pod {
	labels := map[string]string{cnpgClusterLabel: "db"}
	if job != "" {
		labels[cnpgJobRoleLabel] = job
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNS, Labels: labels},
		Status:     status,
	}
}

func readLines(t *testing.T, lines chan string, n int) []string {
	t.Helper()
	var got []string
	for range n {
		select {
		case line := <-lines:
			got = append(got, line)
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for line %d, got %q", len(got)+1, got)
		}
	}
	return got
}

func TestGetPostgresLogsFollowsTheDatabase(t *testing.T) {
	other := databasePod("other-1", "", corev1.PodStatus{})
	other.Labels[cnpgClusterLabel] = "other"
	running := databasePod("db-1", "", corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{
		{Name: "postgres", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
	}})
	svc, cs, _, dyn := newTestService(t, other, running)
	addCluster(t, dyn, "db", cnpgv1.PhaseHealthy, 1)

	lines := make(chan string, 10)
	if err := svc.GetPostgresLogs(context.Background(), Resource{Namespace: testNS, Name: "db"}, lines); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || <-lines != "fake logs" {
		t.Fatalf("a healthy database should get its logs and nothing else")
	}
	for _, action := range cs.Actions() {
		if action.GetSubresource() == "log" {
			return
		}
	}
	t.Fatal("no log request")
}

func TestGetPostgresLogsExplainsAFailedInitdb(t *testing.T) {
	defer func(d time.Duration) { databaseLogPollInterval = d }(databaseLogPollInterval)
	databaseLogPollInterval = time.Millisecond

	job := databasePod("db-1-initdb-x", "initdb", corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
		Name: "initdb",
		State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
			Reason: "Error", ExitCode: 1, Message: "could not connect with password=hunter2",
		}},
	}}})
	svc, _, _, dyn := newTestService(t, job)
	addCluster(t, dyn, "db", cnpgv1.PhaseFirstPrimary, 0)

	ctx, cancel := context.WithCancel(context.Background())
	lines := make(chan string, 20)
	done := make(chan error, 1)
	go func() { done <- svc.GetPostgresLogs(ctx, Resource{Namespace: testNS, Name: "db"}, lines) }()

	got := readLines(t, lines, 4)
	want := []string{
		"database not ready: Setting up primary; 0 of 1 instances ready",
		"pod db-1-initdb-x, container initdb terminated: Error (exit 1) could not connect with password=[redacted]",
		"last output of pod db-1-initdb-x, container initdb:",
		"fake logs",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}

	// Several polls later nothing has been repeated.
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(lines) != 0 {
		t.Fatalf("repeated line %q", <-lines)
	}
}

func TestGetPostgresLogsWithoutPods(t *testing.T) {
	svc, _, _, dyn := newTestService(t)
	addCluster(t, dyn, "db", "", 0)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lines := make(chan string, 5)
	go func() { _ = svc.GetPostgresLogs(ctx, Resource{Namespace: testNS, Name: "db"}, lines) }()

	got := readLines(t, lines, 2)
	if got[0] != "database not ready: not set up yet; 0 of 1 instances ready" || got[1] != "no pods yet" {
		t.Fatalf("lines = %q", got)
	}
}
