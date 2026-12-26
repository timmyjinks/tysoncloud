package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

var ErrNotRunning = errors.New("no running pod")

type TerminalSize = remotecommand.TerminalSize

type ExecOptions struct {
	Command []string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer // unused with TTY, which merges it into Stdout
	TTY     bool
	Resize  <-chan TerminalSize
}

type sizeQueue <-chan TerminalSize

func (q sizeQueue) Next() *TerminalSize {
	size, ok := <-q
	if !ok {
		return nil
	}
	return &size
}

// RunningPod returns the newest pod whose container is running, or
// ErrNotRunning.
func (d *KubernetesService) RunningPod(ctx context.Context, resource Resource) (string, error) {
	pod, err := d.runningPod(ctx, resource)
	if err != nil {
		return "", err
	}
	return pod.Name, nil
}

func (d *KubernetesService) runningPod(ctx context.Context, resource Resource) (*corev1.Pod, error) {
	pods, err := d.clientset.CoreV1().Pods(resource.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("app=%s", resource.Name),
	})
	if err != nil {
		return nil, err
	}
	var newest *corev1.Pod
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || !containerRunning(pod, resource.Name) {
			continue
		}
		if newest == nil || newest.CreationTimestamp.Before(&pod.CreationTimestamp) {
			newest = pod
		}
	}
	if newest == nil {
		return nil, ErrNotRunning
	}
	return newest, nil
}

func containerRunning(pod *corev1.Pod, name string) bool {
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name == name {
			return status.State.Running != nil
		}
	}
	return false
}

func (d *KubernetesService) Exec(ctx context.Context, resource Resource, pod string, opts ExecOptions) error {
	if d.restConfig == nil {
		return errors.New("exec needs a cluster connection")
	}
	req := d.clientset.CoreV1().RESTClient().Post().
		Namespace(resource.Namespace).Resource("pods").Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: resource.Name,
			Command:   opts.Command,
			Stdin:     true,
			Stdout:    true,
			Stderr:    !opts.TTY,
			TTY:       opts.TTY,
		}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(d.restConfig, "POST", req.URL())
	if err != nil {
		return err
	}
	stream := remotecommand.StreamOptions{Stdin: opts.Stdin, Stdout: opts.Stdout, Tty: opts.TTY}
	if opts.TTY {
		stream.TerminalSizeQueue = sizeQueue(opts.Resize)
	} else {
		stream.Stderr = opts.Stderr
	}
	return executor.StreamWithContext(ctx, stream)
}
