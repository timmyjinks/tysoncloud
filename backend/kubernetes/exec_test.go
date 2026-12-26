package kubernetes

import (
	"context"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunningPod(t *testing.T) {
	now := time.Now()
	pod := func(name, app string, age time.Duration, running, deleting bool) *corev1.Pod {
		p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: testNS, Labels: map[string]string{"app": app}, CreationTimestamp: metav1.NewTime(now.Add(-age)),
		}}
		status := corev1.ContainerStatus{Name: app}
		if running {
			status.State.Running = &corev1.ContainerStateRunning{}
		} else {
			status.State.Waiting = &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}
		}
		p.Status.ContainerStatuses = []corev1.ContainerStatus{status}
		if deleting {
			p.DeletionTimestamp = &metav1.Time{Time: now}
			p.Finalizers = []string{"test"}
		}
		return p
	}
	svc, _, _, _ := newTestService(t,
		pod("svc-a-old", "svc-a", 3*time.Hour, true, false),
		pod("svc-a-current", "svc-a", 2*time.Hour, true, false),
		pod("svc-a-crashing", "svc-a", time.Hour, false, false),
		pod("svc-a-leaving", "svc-a", time.Minute, true, true),
		pod("svc-b-crashing", "svc-b", time.Hour, false, false),
	)
	if name, err := svc.RunningPod(context.Background(), Resource{Namespace: testNS, Name: "svc-a"}); err != nil || name != "svc-a-current" {
		t.Errorf("svc-a: %q, %v", name, err)
	}
	for _, app := range []string{"svc-b", "svc-missing"} {
		if name, err := svc.RunningPod(context.Background(), Resource{Namespace: testNS, Name: app}); !errors.Is(err, ErrNotRunning) {
			t.Errorf("%s: %q, %v, want ErrNotRunning", app, name, err)
		}
	}
}
