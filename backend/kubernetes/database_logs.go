package kubernetes

import (
	"bufio"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Labels and names CNPG gives the pods it runs.
const (
	cnpgClusterLabel      = "cnpg.io/cluster"
	cnpgJobRoleLabel      = "cnpg.io/jobRole" // initdb and other setup jobs
	cnpgPostgresContainer = "postgres"
)

var databaseLogPollInterval = 3 * time.Second

type databaseLogStream struct {
	svc      *KubernetesService
	ctx      context.Context
	resource Resource
	lines    chan string
	password string
	noted    map[string]bool // diagnostics already written
	read     map[string]bool // container runs whose logs were already written
}

// GetPostgresLogs streams a database's logs. While PostgreSQL isn't running it
// reports why, along with the output of whatever failed, and switches to the
// logs once it starts. It returns when the PostgreSQL container's logs end.
func (d *KubernetesService) GetPostgresLogs(ctx context.Context, resource Resource, lines chan string) error {
	s := &databaseLogStream{
		svc:      d,
		ctx:      ctx,
		resource: resource,
		lines:    lines,
		noted:    map[string]bool{},
		read:     map[string]bool{},
	}

	for {
		// The secret appears shortly after the database is created.
		if s.password == "" {
			if secret, err := d.GetSecret(ctx, Resource{Namespace: resource.Namespace, Name: resource.Name + "-app"}); err == nil {
				s.password = secret["password"]
			}
		}

		list, err := d.clientset.CoreV1().Pods(resource.Namespace).List(ctx, metav1.ListOptions{
			LabelSelector: cnpgClusterLabel + "=" + resource.Name,
		})
		if err != nil {
			s.send("couldn't reach the cluster to read the database's logs")
			return err
		}
		pods := list.Items
		slices.SortFunc(pods, func(a, b corev1.Pod) int {
			return a.CreationTimestamp.Compare(b.CreationTimestamp.Time)
		})

		s.diagnose(pods)

		if pod, container, job := s.runningContainer(pods); pod != nil {
			err := s.stream(pod.Name, container, &corev1.PodLogOptions{Follow: true, TailLines: int64Ptr(200)})
			if !job {
				if err != nil && ctx.Err() == nil {
					s.send("couldn't read the database's logs")
				}
				return err
			}
			// A finished setup job leads on to the database itself.
			s.read[runKey(pod, container, 0)] = true
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(databaseLogPollInterval):
		}
	}
}

func int64Ptr(i int64) *int64 { return &i }

func runKey(pod *corev1.Pod, container string, restarts int32) string {
	return fmt.Sprintf("%s/%s/%d", pod.Name, container, restarts)
}

// runningContainer picks what to follow: PostgreSQL if it's running, else a
// setup job that hasn't been followed yet.
func (s *databaseLogStream) runningContainer(pods []corev1.Pod) (pod *corev1.Pod, container string, job bool) {
	for i := range pods {
		p := &pods[i]
		if p.DeletionTimestamp != nil {
			continue
		}
		role := p.Labels[cnpgJobRoleLabel]
		name := cnpgPostgresContainer
		if role != "" {
			name = role
		}
		for _, cs := range p.Status.ContainerStatuses {
			if cs.Name != name || cs.State.Running == nil {
				continue
			}
			if role == "" {
				return p, name, false
			}
			if !s.read[runKey(p, name, 0)] {
				pod, container, job = p, name, true
			}
		}
	}
	return pod, container, job
}

// diagnose writes why the database isn't ready. It writes nothing for one that
// is, and repeats nothing it has already written.
func (s *databaseLogStream) diagnose(pods []corev1.Pod) {
	cluster, err := s.svc.getPostgresCluster(s.ctx, s.resource)
	switch {
	case apierrors.IsNotFound(err):
		s.note("The database was never set up. Save it again to retry.")
	case err != nil:
		s.note("couldn't read the database's status")
	case clusterStatus(cluster) == DatabaseRunning:
		return
	default:
		s.note("%s", describeCluster(cluster))
	}

	if len(pods) == 0 {
		s.note("no pods yet")
		return
	}

	// Only the newest failure's output is written: a failed job leaves several
	// pods behind with the same error.
	var failed struct {
		pod       *corev1.Pod
		container string
		restarts  int32
		previous  bool
	}
	for i := range pods {
		pod := &pods[i]
		for _, c := range pod.Status.Conditions {
			if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
				s.note("pod %s can't be scheduled: %s", pod.Name, c.Message)
			}
		}
		for _, cs := range slices.Concat(pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses) {
			if w := cs.State.Waiting; w != nil && w.Reason != "" && w.Reason != "PodInitializing" {
				s.note("pod %s, container %s waiting: %s %s", pod.Name, cs.Name, w.Reason, w.Message)
			}
			term, previous := cs.State.Terminated, false
			if term == nil {
				term, previous = cs.LastTerminationState.Terminated, true
			}
			if term == nil || term.ExitCode == 0 {
				continue
			}
			s.note("pod %s, container %s terminated: %s (exit %d) %s", pod.Name, cs.Name, term.Reason, term.ExitCode, term.Message)
			failed.pod, failed.container, failed.restarts, failed.previous = pod, cs.Name, cs.RestartCount, previous
		}
	}

	if failed.pod == nil {
		return
	}
	key := runKey(failed.pod, failed.container, failed.restarts)
	if s.read[key] {
		return
	}
	s.read[key] = true
	s.send(fmt.Sprintf("last output of pod %s, container %s:", failed.pod.Name, failed.container))
	if err := s.stream(failed.pod.Name, failed.container, &corev1.PodLogOptions{Previous: failed.previous, TailLines: int64Ptr(50)}); err != nil {
		s.note("couldn't read the output of pod %s", failed.pod.Name)
	}
}

func describeCluster(cluster cnpgv1.Cluster) string {
	phase := cluster.Status.Phase
	if phase == "" {
		phase = "not set up yet"
	}
	if reason := cluster.Status.PhaseReason; reason != "" {
		phase += " (" + reason + ")"
	}
	return fmt.Sprintf("database not ready: %s; %d of %d instances ready", phase, cluster.Status.ReadyInstances, cluster.Spec.Instances)
}

func (s *databaseLogStream) stream(pod, container string, opts *corev1.PodLogOptions) error {
	opts.Container = container
	stream, err := s.svc.clientset.CoreV1().Pods(s.resource.Namespace).GetLogs(pod, opts).Stream(s.ctx)
	if err != nil {
		return err
	}
	defer stream.Close()

	scanner := bufio.NewScanner(stream)
	scanner.Buffer(nil, 1<<20) // CNPG wraps each record in JSON, so lines get long
	for scanner.Scan() {
		if !s.send(formatCNPGLine(scanner.Text())) {
			return s.ctx.Err()
		}
	}
	return scanner.Err()
}

// send is the only way out of the stream, so everything is redacted.
func (s *databaseLogStream) send(line string) bool {
	select {
	case s.lines <- redactCredentials(line, s.password):
		return true
	case <-s.ctx.Done():
		return false
	}
}

func (s *databaseLogStream) note(format string, args ...any) {
	// Pod messages are often empty.
	line := strings.TrimSpace(fmt.Sprintf(format, args...))
	if !s.noted[line] && s.send(line) {
		s.noted[line] = true
	}
}
