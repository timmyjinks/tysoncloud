package kubernetes

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Trimmed from what a CloudNativePG instance serves.
const sampleMetrics = `# HELP cnpg_collector_pg_wal Total size in bytes of WAL segments
# TYPE cnpg_collector_pg_wal gauge
cnpg_collector_pg_wal{value="count"} 9
cnpg_collector_pg_wal{value="slots_max"} NaN
cnpg_collector_pg_wal{value="size"} 1.50994944e+08
cnpg_collector_pg_wal{value="volume_size"} 2.147483648e+09
# HELP cnpg_pg_database_size_bytes Disk space used by the database
# TYPE cnpg_pg_database_size_bytes gauge
cnpg_pg_database_size_bytes{datname="app"} 2.5e+07
cnpg_pg_database_size_bytes{datname="postgres"} 7.5e+06
cnpg_pg_database_size_bytes{datname="template1"} 7.5e+06
`

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func answer(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func usageDatabasePod(name, cluster, role, ip string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNS, Labels: map[string]string{
			"cnpg.io/cluster": cluster, "cnpg.io/instanceRole": role,
		}},
		Status: corev1.PodStatus{PodIP: ip},
	}
}

func TestDatabaseUsage(t *testing.T) {
	svc, _, _, _ := newTestService(t,
		usageDatabasePod("db-1-2", "db-1", "replica", "10.42.0.9"),
		usageDatabasePod("db-1-1", "db-1", "primary", "10.42.0.5"),
		usageDatabasePod("db-2-1", "db-2", "primary", "10.42.0.7"),
	)
	var asked string
	svc.metricsClient = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		asked = r.URL.String()
		return answer(http.StatusOK, sampleMetrics), nil
	})}

	usage, err := svc.DatabaseUsage(context.Background(), Resource{Namespace: testNS, Name: "db-1"})
	if err != nil {
		t.Fatal(err)
	}
	if asked != "http://10.42.0.5:9187/metrics" {
		t.Errorf("asked %s, want the primary's metrics", asked)
	}
	if usage.DataBytes != 40_000_000 || usage.WALBytes == nil || *usage.WALBytes != 150_994_944 {
		t.Errorf("usage = %+v", usage)
	}
}

func TestDatabaseUsageUnavailable(t *testing.T) {
	ctx := context.Background()
	resource := Resource{Namespace: testNS, Name: "db-1"}

	svc, _, _, _ := newTestService(t)
	if _, err := svc.DatabaseUsage(ctx, resource); !errors.Is(err, ErrNotRunning) {
		t.Errorf("no pod: err = %v", err)
	}

	for name, reply := range map[string]*http.Response{
		"error status": answer(http.StatusInternalServerError, sampleMetrics),
		"not metrics":  answer(http.StatusOK, "<html>nope</html>"),
		"no sizes":     answer(http.StatusOK, "# TYPE cnpg_collector_up gauge\ncnpg_collector_up 0\n"),
		"redirect":     {StatusCode: http.StatusFound, Header: http.Header{"Location": {"http://169.254.169.254/"}}, Body: io.NopCloser(strings.NewReader(""))},
	} {
		svc, _, _, _ := newTestService(t, usageDatabasePod("db-1-1", "db-1", "primary", "10.42.0.5"))
		calls := 0
		svc.metricsClient = &http.Client{CheckRedirect: metricsClient.CheckRedirect, Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			calls++
			return reply, nil
		})}
		if usage, err := svc.DatabaseUsage(ctx, resource); err == nil {
			t.Errorf("%s: usage = %+v, want an error", name, usage)
		}
		if calls != 1 {
			t.Errorf("%s: %d requests, want 1", name, calls)
		}
	}
}

func TestDatabaseUsageStopsAtTheDeadline(t *testing.T) {
	svc, _, _, _ := newTestService(t, usageDatabasePod("db-1-1", "db-1", "primary", "10.42.0.5"))
	svc.metricsClient = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := svc.DatabaseUsage(ctx, Resource{Namespace: testNS, Name: "db-1"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want a deadline", err)
	}
}
