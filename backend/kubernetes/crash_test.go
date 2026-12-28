package kubernetes

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func webPod(name, restartedAt string, age time.Duration, status corev1.ContainerStatus) *corev1.Pod {
	status.Name = "web"
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: testNS, Labels: map[string]string{"app": "web"},
			Annotations:       map[string]string{restartedAtAnnotation: restartedAt},
			CreationTimestamp: metav1.NewTime(time.Now().Add(-age)),
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: "web",
			Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{
				corev1.ResourceMemory: resourcev1.MustParse("1Gi"),
			}},
		}}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{status}},
	}
}

func terminated(reason string, code int32) *corev1.ContainerStateTerminated {
	return &corev1.ContainerStateTerminated{
		Reason: reason, ExitCode: code,
		FinishedAt: metav1.NewTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)),
	}
}

func collect(t *testing.T, stream func(context.Context, Resource, chan string) error) []string {
	t.Helper()
	lines := make(chan string, 20)
	if err := stream(context.Background(), Resource{Namespace: testNS, Name: "web"}, lines); err != nil {
		t.Fatalf("stream: %v", err)
	}
	close(lines)
	var got []string
	for l := range lines {
		got = append(got, l)
	}
	return got
}

func logRequests(cs *fake.Clientset) []corev1.PodLogOptions {
	var out []corev1.PodLogOptions
	for _, a := range cs.Actions() {
		if g, ok := a.(k8stesting.GenericAction); ok && a.GetSubresource() == "log" {
			out = append(out, *g.GetValue().(*corev1.PodLogOptions))
		}
	}
	return out
}

func TestGetDeploymentLogsCrashLoop(t *testing.T) {
	svc, cs, _, _ := newTestService(t, webPod("web-a", "", 0, corev1.ContainerStatus{
		RestartCount:         3,
		State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
		LastTerminationState: corev1.ContainerState{Terminated: terminated("OOMKilled", 137)},
	}))

	got := collect(t, svc.GetDeploymentLogs)
	want := []string{
		"container waiting: CrashLoopBackOff",
		"last termination: OOMKilled (exit 137: out of memory, the limit is 1Gi)",
		"restart count: 3, last stopped at 2026-01-02 03:04:05 UTC",
		"--- output from before the container stopped (not live), last 50 lines at most ---",
		"fake logs",
		"--- end of earlier output ---",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
	if r := logRequests(cs); len(r) != 1 || !r[0].Previous || r[0].Follow || *r[0].TailLines != 50 {
		t.Fatalf("log requests = %+v", r)
	}
}

func TestGetDeploymentPreviousLogs(t *testing.T) {
	running := corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	tests := []struct {
		name         string
		status       corev1.ContainerStatus
		wantPrevious []bool
		wantLine     string
	}{
		{
			name: "recovered",
			status: corev1.ContainerStatus{
				Ready: true, RestartCount: 1, State: running,
				LastTerminationState: corev1.ContainerState{Terminated: terminated("Error", 1)},
			},
			wantPrevious: []bool{true},
			wantLine:     "fake logs",
		},
		{
			name:         "stopped and not yet restarted",
			status:       corev1.ContainerStatus{State: corev1.ContainerState{Terminated: terminated("Error", 1)}},
			wantPrevious: []bool{false},
			wantLine:     "fake logs",
		},
		{
			name:     "never stopped",
			status:   corev1.ContainerStatus{Ready: true, State: running},
			wantLine: "no earlier output is available: the container hasn't stopped since the current pod was created",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, cs, _, _ := newTestService(t, webPod("web-a", "", 0, tt.status))
			got := collect(t, svc.GetDeploymentPreviousLogs)
			if !slices.Contains(got, tt.wantLine) {
				t.Fatalf("lines = %q, want %q", got, tt.wantLine)
			}
			var previous []bool
			for _, r := range logRequests(cs) {
				previous = append(previous, r.Previous)
			}
			if !slices.Equal(previous, tt.wantPrevious) {
				t.Fatalf("previous = %v, want %v", previous, tt.wantPrevious)
			}
		})
	}
}

func TestNewestPod(t *testing.T) {
	status := corev1.ContainerStatus{}
	// An old rollout's pod recreated after the new one was made.
	old := *webPod("old", "2026-01-01T00:00:00Z", 0, status)
	current := *webPod("current", "2026-01-02T00:00:00Z", time.Hour, status)
	replacement := *webPod("replacement", "2026-01-02T00:00:00Z", time.Minute, status)
	deleting := *webPod("deleting", "2026-01-03T00:00:00Z", 0, status)
	deleting.DeletionTimestamp = &metav1.Time{Time: time.Now()}

	if got := newestPod([]corev1.Pod{old, current, deleting}).Name; got != "current" {
		t.Fatalf("newest = %s, want current", got)
	}
	if got := newestPod([]corev1.Pod{current, replacement, old}).Name; got != "replacement" {
		t.Fatalf("newest = %s, want replacement", got)
	}
}

func TestDescribeExit(t *testing.T) {
	for code, want := range map[int32]string{
		1:   "Error (exit 1)",
		126: "Error (exit 126: command not executable)",
		127: "Error (exit 127: command not found)",
		137: "Error (exit 137: killed with SIGKILL, not reported as out of memory)",
		143: "Error (exit 143: stopped with SIGTERM)",
	} {
		if got := describeExit(terminated("Error", code), "1Gi"); got != want {
			t.Errorf("describeExit(%d) = %q, want %q", code, got, want)
		}
	}
}

func TestReadOutput(t *testing.T) {
	long := strings.Repeat("x", 100_000)
	for input, want := range map[string]int{
		"": 0,
		"unable to retrieve container logs for containerd://abc": 0,
		"a\n" + long + "\n": 2,
	} {
		got, err := readOutput(strings.NewReader(input))
		if err != nil || len(got) != want {
			t.Errorf("readOutput(%.20q) = %d lines, %v, want %d", input, len(got), err, want)
		}
	}
}

func TestGetDeploymentDiagnosticLogsExplainsFailedPull(t *testing.T) {
	running := webPod("web-a", "", 0, corev1.ContainerStatus{Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}})
	pull := func(name string, state corev1.ContainerState) *corev1.Pod {
		pod := webPod(name, "", 0, corev1.ContainerStatus{State: state})
		pod.Labels = map[string]string{pullLabel: "web"}
		return pod
	}
	svc, cs, _, _ := newTestService(t, running,
		pull("web-pull-a", corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "not found"}}),
		pull("web-pull-b", corev1.ContainerState{Terminated: terminated("StartError", 128)}),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lines := make(chan string, 20)
	done := make(chan error, 1)
	go func() { done <- svc.GetDeploymentDiagnosticLogs(ctx, Resource{Namespace: testNS, Name: "web"}, lines) }()

	for _, want := range []string{
		"container waiting: ImagePullBackOff (the image couldn't be pulled) — not found",
		"container terminated: StartError (exit 128)",
	} {
		select {
		case got := <-lines:
			if got != want {
				t.Fatalf("line = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %q", want)
		}
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(lines) != 0 || len(logRequests(cs)) != 0 {
		t.Fatalf("pull pods should only get status lines: %d extra lines, log requests = %+v", len(lines), logRequests(cs))
	}
}
