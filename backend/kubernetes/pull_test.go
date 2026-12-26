package kubernetes

import (
	"context"
	"errors"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func waiting(reason string) corev1.PodStatus {
	return corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
		Name: "web", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: "details"}},
	}}}
}

func startError() corev1.PodStatus {
	return corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{
		Name: "web", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "StartError", ExitCode: 128}},
	}}}
}

func servicePod(name, image string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNS, Labels: map[string]string{"app": "web"}},
		Spec:       corev1.PodSpec{NodeName: "node-a", Containers: []corev1.Container{{Name: "web", Image: image}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{
			Name: "web", Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		}}},
	}
}

func volumeDeployment() *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: testNS, UID: "dep-uid"},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "web", Image: "db:1"}},
			Volumes: []corev1.Volume{{Name: "vol-web", VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "web"},
			}}},
		}}},
	}
}

func setPodStatus(t *testing.T, cs *fake.Clientset, name string, status corev1.PodStatus) {
	t.Helper()
	pod, err := cs.CoreV1().Pods(testNS).Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod.Status = status
	if _, err := cs.CoreV1().Pods(testNS).UpdateStatus(context.Background(), pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestStartPullOnlyWhenNeeded(t *testing.T) {
	ctx := context.Background()
	noVolume := volumeDeployment()
	noVolume.Spec.Template.Spec.Volumes = nil

	for name, tt := range map[string]struct {
		deployment *appsv1.Deployment
		pod        *corev1.Pod
		image      string
		want       bool
	}{
		"new image":               {volumeDeployment(), servicePod("old", "db:1"), "db:2", true},
		"latest may have moved":   {volumeDeployment(), servicePod("old", "db:latest"), "db:latest", true},
		"same image":              {volumeDeployment(), servicePod("old", "db:1"), "db:1", false},
		"no volume":               {noVolume, servicePod("old", "db:1"), "db:2", false},
		"nothing running to keep": {volumeDeployment(), nil, "db:2", false},
	} {
		t.Run(name, func(t *testing.T) {
			svc, cs, _, _ := newTestService(t, tt.deployment)
			if tt.pod != nil {
				if _, err := cs.CoreV1().Pods(testNS).Create(ctx, tt.pod, metav1.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			pull, err := svc.StartPull(ctx, Resource{Namespace: testNS, Name: "web", Image: tt.image, Port: 80})
			if err != nil || (pull != "") != tt.want {
				t.Fatalf("StartPull = %q, %v, want a pull = %v", pull, err, tt.want)
			}
			if !tt.want {
				return
			}
			pod, err := cs.CoreV1().Pods(testNS).Get(ctx, pull, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := pod.Labels["app"]; ok {
				t.Error("pull pod has the app label, so it would get traffic and set the service's status")
			}
			if pod.Spec.NodeName != "node-a" || pod.Spec.Containers[0].Image != tt.image || len(pod.Spec.Volumes) != 0 {
				t.Errorf("pull pod spec = %+v", pod.Spec)
			}
			if len(pod.OwnerReferences) != 1 || pod.OwnerReferences[0].UID != "dep-uid" {
				t.Errorf("owners = %+v, want the deployment", pod.OwnerReferences)
			}
		})
	}
}

func TestStartPullWithoutDeployment(t *testing.T) {
	svc, _, _, _ := newTestService(t)
	if pull, err := svc.StartPull(context.Background(), Resource{Namespace: testNS, Name: "web", Image: "db:2"}); pull != "" || err != nil {
		t.Fatalf("StartPull = %q, %v", pull, err)
	}
}

func TestWaitForPull(t *testing.T) {
	pullPoll = time.Millisecond
	ctx := context.Background()
	res := Resource{Namespace: testNS, Name: "web", Image: "db:2", Port: 80}

	start := func(t *testing.T) (*KubernetesService, *fake.Clientset, string) {
		t.Helper()
		svc, cs, _, _ := newTestService(t, volumeDeployment(), servicePod("old", "db:1"))
		pull, err := svc.StartPull(ctx, res)
		if err != nil || pull == "" {
			t.Fatalf("StartPull = %q, %v", pull, err)
		}
		return svc, cs, pull
	}
	pullPods := func(t *testing.T, cs *fake.Clientset) int {
		t.Helper()
		list, err := cs.CoreV1().Pods(testNS).List(ctx, metav1.ListOptions{LabelSelector: pullLabel + "=web"})
		if err != nil {
			t.Fatal(err)
		}
		return len(list.Items)
	}

	t.Run("recovers from a failed attempt", func(t *testing.T) {
		svc, cs, pull := start(t)
		setPodStatus(t, cs, pull, waiting("ErrImagePull"))
		failing := 0
		pulled, err := svc.WaitForPull(ctx, res, pull, func() {
			failing++
			setPodStatus(t, cs, pull, startError())
		})
		if !pulled || err != nil || failing != 1 {
			t.Fatalf("WaitForPull = %v, %v after %d failing calls", pulled, err, failing)
		}
		if n := pullPods(t, cs); n != 0 {
			t.Errorf("%d pull pods left", n)
		}
	})

	t.Run("gives up at the deadline and keeps the reason", func(t *testing.T) {
		svc, cs, pull := start(t)
		status := waiting("ImagePullBackOff")
		status.Phase, status.Reason = corev1.PodFailed, "DeadlineExceeded"
		setPodStatus(t, cs, pull, status)
		if pulled, err := svc.WaitForPull(ctx, res, pull, func() {}); pulled || err == nil {
			t.Fatalf("WaitForPull = %v, %v, want an error", pulled, err)
		}
		logCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		lines := make(chan string)
		go func() { _ = svc.GetDeploymentDiagnosticLogs(logCtx, res, lines) }()
		select {
		case line := <-lines:
			if line != "container waiting: ImagePullBackOff (the image couldn't be pulled) — details" {
				t.Errorf("log line = %q", line)
			}
		case <-time.After(5 * time.Second):
			t.Error("the logs don't show the pull error")
		}
	})

	t.Run("deploys without a pull when the node is full", func(t *testing.T) {
		svc, cs, pull := start(t)
		setPodStatus(t, cs, pull, corev1.PodStatus{Phase: corev1.PodFailed, Reason: "OutOfcpu"})
		if pulled, err := svc.WaitForPull(ctx, res, pull, func() {}); pulled || err != nil {
			t.Fatalf("WaitForPull = %v, %v, want false and no error", pulled, err)
		}
	})

	t.Run("a newer deploy wins", func(t *testing.T) {
		svc, cs, pull := start(t)
		setPodStatus(t, cs, pull, startError())
		newer, err := svc.StartPull(ctx, Resource{Namespace: testNS, Name: "web", Image: "db:3", Port: 80})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.WaitForPull(ctx, res, pull, func() {}); !errors.Is(err, ErrPullSuperseded) {
			t.Fatalf("err = %v, want ErrPullSuperseded", err)
		}
		if newer == "" || pullPods(t, cs) != 1 {
			t.Errorf("newer pull = %q, pull pods = %d, want only the newer one", newer, pullPods(t, cs))
		}
	})
}

func TestPullState(t *testing.T) {
	for reason, want := range map[string]struct {
		pulled  bool
		failure string
	}{
		"":                           {false, ""},
		"ContainerCreating":          {false, ""},
		"ErrImagePull":               {false, "ErrImagePull"},
		"ImagePullBackOff":           {false, "ImagePullBackOff"},
		"InvalidImageName":           {false, "InvalidImageName"},
		"CreateContainerError":       {true, ""},
		"RunContainerError":          {true, ""},
		"CreateContainerConfigError": {true, ""},
	} {
		if pulled, failure := pullState(&corev1.Pod{Status: waiting(reason)}); pulled != want.pulled || failure != want.failure {
			t.Errorf("%q: got %v, %q", reason, pulled, failure)
		}
	}
	if pulled, _ := pullState(&corev1.Pod{Status: startError()}); !pulled {
		t.Error("StartError means the image was pulled")
	}
	if pulled, _ := pullState(&corev1.Pod{}); pulled {
		t.Error("a pod without a container status hasn't pulled anything")
	}
}

func TestDrainOnlyWithoutVolume(t *testing.T) {
	ctx := context.Background()
	svc, cs, _, _ := newTestService(t)
	res := Resource{Namespace: testNS, Name: "web", Image: "app:latest", Port: 80, StorageGB: 1, MountPath: "/data"}
	check := func(step string, drains bool) {
		t.Helper()
		d, err := cs.AppsV1().Deployments(testNS).Get(ctx, "web", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		spec := d.Spec.Template.Spec
		lifecycle := spec.Containers[0].Lifecycle
		if got := lifecycle != nil && lifecycle.PreStop != nil && lifecycle.PreStop.Sleep != nil; got != drains {
			t.Errorf("%s: drains = %v, want %v", step, got, drains)
		}
		if grace := spec.TerminationGracePeriodSeconds; drains && (grace == nil || *grace <= drainSeconds) {
			t.Errorf("%s: grace period = %v leaves no time to shut down", step, grace)
		}
	}
	deploy := func() {
		t.Helper()
		if err := svc.CreateDeployment(ctx, res); err != nil {
			t.Fatal(err)
		}
	}
	deploy()
	check("deploy", true)
	if err := svc.AttachPVCToDeployment(ctx, res); err != nil {
		t.Fatal(err)
	}
	check("attach", false)
	res.ImagePulled = true
	deploy()
	check("redeploy with volume", false)
	d, _ := cs.AppsV1().Deployments(testNS).Get(ctx, "web", metav1.GetOptions{})
	if got := d.Spec.Template.Spec.Containers[0].ImagePullPolicy; got != corev1.PullIfNotPresent {
		t.Errorf("pull policy = %s, want the image that was just pulled to be used", got)
	}
	if err := svc.DetachPVCToDeployment(ctx, res); err != nil {
		t.Fatal(err)
	}
	check("detach", true)
	deploy()
	check("redeploy after detach", true)
}

func TestServiceTargetsPortByName(t *testing.T) {
	ctx := context.Background()
	unnamed := servicePod("old", "app")
	named := servicePod("named", "app")
	named.Spec.Containers[0].Ports = []corev1.ContainerPort{{Name: servicePortName, ContainerPort: 80}}
	finished := servicePod("evicted", "app")
	finished.Status.Phase = corev1.PodFailed

	for name, tt := range map[string]struct {
		pods []*corev1.Pod
		want string
	}{
		"first deploy":                  {nil, servicePortName},
		"running pod has a named port":  {[]*corev1.Pod{named, finished}, servicePortName},
		"running pod predates the name": {[]*corev1.Pod{named, unnamed}, "8080"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, cs, _, _ := newTestService(t)
			for _, pod := range tt.pods {
				if _, err := cs.CoreV1().Pods(testNS).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			if err := svc.CreateService(ctx, Resource{Namespace: testNS, Name: "web", Port: 8080}); err != nil {
				t.Fatal(err)
			}
			s, err := cs.CoreV1().Services(testNS).Get(ctx, "web", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Spec.Ports[0].TargetPort.String(); got != tt.want {
				t.Errorf("target port = %s, want %s", got, tt.want)
			}
		})
	}
}
