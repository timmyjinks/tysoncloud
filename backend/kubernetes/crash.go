package kubernetes

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	crashTailLines    int64 = 50
	previousTailLines int64 = 200

	restartedAtAnnotation = "kubectl.kubernetes.io/restartedAt"
)

// newestPod picks the pod of the latest rollout, preferring one that isn't
// being deleted. Every deploy stamps restartedAt on the pod template; creation
// time alone would favour an old rollout's pod that was recreated after it.
func newestPod(pods []corev1.Pod) *corev1.Pod {
	newest := &pods[0]
	for i := 1; i < len(pods); i++ {
		if newerPod(&pods[i], newest) {
			newest = &pods[i]
		}
	}
	return newest
}

func newerPod(a, b *corev1.Pod) bool {
	if aLive, bLive := a.DeletionTimestamp == nil, b.DeletionTimestamp == nil; aLive != bLive {
		return aLive
	}
	// UTC RFC 3339 timestamps sort as strings.
	if x, y := a.Annotations[restartedAtAnnotation], b.Annotations[restartedAtAnnotation]; x != y {
		return x > y
	}
	return b.CreationTimestamp.Before(&a.CreationTimestamp)
}

func containerStatus(pod *corev1.Pod, name string) *corev1.ContainerStatus {
	for i := range pod.Status.ContainerStatuses {
		if pod.Status.ContainerStatuses[i].Name == name {
			return &pod.Status.ContainerStatuses[i]
		}
	}
	return nil
}

// isDown reports whether the container has stopped or can't start, as opposed
// to running or starting for the first time.
func isDown(cs *corev1.ContainerStatus) bool {
	if cs.State.Terminated != nil {
		return true
	}
	w := cs.State.Waiting
	if w == nil {
		return false
	}
	starting := w.Reason == "" || w.Reason == "ContainerCreating" || w.Reason == "PodInitializing"
	return !starting || cs.LastTerminationState.Terminated != nil
}

func (d *KubernetesService) IsDown(ctx context.Context, resource Resource) (bool, error) {
	pods, err := d.clientset.CoreV1().Pods(resource.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("app=%s", resource.Name),
	})
	if err != nil || len(pods.Items) == 0 {
		return false, err
	}
	pod := newestPod(pods.Items)
	cs := containerStatus(pod, resource.Name)
	return pod.DeletionTimestamp == nil && cs != nil && isDown(cs), nil
}

func lineSender(ctx context.Context, lines chan string) func(string) bool {
	return func(msg string) bool {
		select {
		case lines <- msg:
			return true
		case <-ctx.Done():
			return false
		}
	}
}

// describePod says why the pod's containers aren't healthy, with the output of
// the service's container from before it stopped.
func (d *KubernetesService) describePod(ctx context.Context, resource Resource, pod *corev1.Pod, send func(string) bool) {
	if cs := containerStatus(pod, resource.Name); cs != nil {
		describeContainer(pod, cs, send)
		sendRestarts(cs, send)

		recovered := cs.State.Running != nil && cs.Ready
		crashed := cs.State.Terminated != nil || cs.LastTerminationState.Terminated != nil
		if crashed && !recovered {
			d.sendEarlierOutput(ctx, resource, pod.Name, cs, crashTailLines, send)
		}
	}

	for _, cs := range pod.Status.InitContainerStatuses {
		if w := cs.State.Waiting; w != nil && w.Reason != "" {
			_ = send(withMessage(fmt.Sprintf("init container %s waiting: %s%s", cs.Name, w.Reason, explainWaiting(w.Reason)), w.Message))
		}

		if t := cs.State.Terminated; t != nil && t.ExitCode != 0 {
			_ = send(withMessage(fmt.Sprintf("init container %s terminated: %s", cs.Name, describeExit(t, "")), t.Message))
		}
	}
}

func describeContainer(pod *corev1.Pod, cs *corev1.ContainerStatus, send func(string) bool) {
	if w := cs.State.Waiting; w != nil && w.Reason != "" {
		_ = send(withMessage("container waiting: "+w.Reason+explainWaiting(w.Reason), w.Message))
	}
	limit := memoryLimit(pod, cs.Name)
	if t := cs.State.Terminated; t != nil && t.Reason != "" {
		_ = send(withMessage("container terminated: "+describeExit(t, limit), t.Message))
	}
	if t := cs.LastTerminationState.Terminated; t != nil && t.Reason != "" {
		_ = send(withMessage("last termination: "+describeExit(t, limit), t.Message))
	}
}

// GetDeploymentPreviousLogs sends what the service's container printed before
// it last stopped, then returns. Output from before the latest deploy is gone
// with its pod.
func (d *KubernetesService) GetDeploymentPreviousLogs(ctx context.Context, resource Resource, lines chan string) error {
	send := lineSender(ctx, lines)
	pods, err := d.clientset.CoreV1().Pods(resource.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("app=%s", resource.Name),
	})
	if err != nil {
		return err
	}
	if len(pods.Items) == 0 {
		_ = send("no earlier output is available: the service has no pods")
		return nil
	}

	pod := newestPod(pods.Items)
	cs := containerStatus(pod, resource.Name)
	if cs == nil || (cs.State.Terminated == nil && cs.LastTerminationState.Terminated == nil && cs.RestartCount == 0) {
		_ = send("no earlier output is available: the container hasn't stopped since the current pod was created")
		return nil
	}

	t := cs.State.Terminated
	if t == nil {
		t = cs.LastTerminationState.Terminated
	}
	if t != nil {
		_ = send(withMessage("last termination: "+describeExit(t, memoryLimit(pod, resource.Name)), t.Message))
	}
	sendRestarts(cs, send)
	d.sendEarlierOutput(ctx, resource, pod.Name, cs, previousTailLines, send)
	return ctx.Err()
}

func sendRestarts(cs *corev1.ContainerStatus, send func(string) bool) {
	t := cs.State.Terminated
	if t == nil {
		t = cs.LastTerminationState.Terminated
	}
	if t == nil && cs.RestartCount == 0 {
		return
	}
	msg := fmt.Sprintf("restart count: %d", cs.RestartCount)
	if t != nil && !t.FinishedAt.IsZero() {
		msg += ", last stopped at " + t.FinishedAt.UTC().Format("2006-01-02 15:04:05 UTC")
	}
	_ = send(msg)
}

// sendEarlierOutput sends the tail of the container's last stopped run. The
// output belongs to the tenant, so it must only go to send, never to our logs.
func (d *KubernetesService) sendEarlierOutput(ctx context.Context, resource Resource, pod string, cs *corev1.ContainerStatus, tail int64, send func(string) bool) {
	var output []string
	stream, err := d.clientset.CoreV1().Pods(resource.Namespace).GetLogs(pod, &corev1.PodLogOptions{
		Container: resource.Name,
		// A terminated container is still the current one; after a restart
		// the stopped run is the previous one.
		Previous:  cs.State.Terminated == nil,
		TailLines: &tail,
	}).Stream(ctx)
	if err == nil {
		defer stream.Close()
		output, err = readOutput(stream)
	}

	if len(output) == 0 {
		if err != nil {
			_ = send("no output from before the container stopped is available: it couldn't be read")
		} else {
			_ = send("no output from before the container stopped is available")
		}
		return
	}
	if !send(fmt.Sprintf("--- output from before the container stopped (not live), last %d lines at most ---", tail)) {
		return
	}
	for _, line := range output {
		if !send(line) {
			return
		}
	}
	if err != nil {
		_ = send("(the rest of this output couldn't be read)")
	}
	_ = send("--- end of earlier output ---")
}

func readOutput(r io.Reader) ([]string, error) {
	var out []string
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		out = append(out, scanner.Text())
	}
	// The kubelet answers with this text, not an error, once it has removed
	// the container's log.
	if len(out) == 1 && strings.HasPrefix(out[0], "unable to retrieve container logs for ") {
		return nil, scanner.Err()
	}
	return out, scanner.Err()
}

func memoryLimit(pod *corev1.Pod, container string) string {
	for _, c := range pod.Spec.Containers {
		if c.Name == container {
			if limit, ok := c.Resources.Limits[corev1.ResourceMemory]; ok {
				return limit.String()
			}
		}
	}
	return ""
}

func describeExit(t *corev1.ContainerStateTerminated, memLimit string) string {
	var meaning string
	switch {
	case t.Reason == "OOMKilled":
		meaning = "out of memory"
		if memLimit != "" {
			meaning += ", the limit is " + memLimit
		}
	case t.ExitCode == 137:
		meaning = "killed with SIGKILL, not reported as out of memory"
	case t.ExitCode == 143:
		meaning = "stopped with SIGTERM"
	case t.ExitCode == 127:
		meaning = "command not found"
	case t.ExitCode == 126:
		meaning = "command not executable"
	}
	exit := fmt.Sprintf("exit %d", t.ExitCode)
	if meaning != "" {
		exit += ": " + meaning
	}
	return fmt.Sprintf("%s (%s)", t.Reason, exit)
}

func explainWaiting(reason string) string {
	switch reason {
	case "ErrImagePull", "ImagePullBackOff":
		return " (the image couldn't be pulled)"
	case "InvalidImageName":
		return " (the image name isn't valid)"
	}
	return ""
}

func withMessage(line, message string) string {
	if message = strings.TrimSpace(message); message != "" {
		return line + " — " + message
	}
	return line
}
