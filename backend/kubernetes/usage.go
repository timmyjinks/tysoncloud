package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"

	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// CloudNativePG's instance manager serves Prometheus metrics here, inside
	// the cluster network.
	cnpgMetricsPort  = "9187"
	cnpgMetricsLimit = 4 << 20
)

// The answer comes from a tenant's database pod, so never follow it elsewhere.
var metricsClient = &http.Client{
	Transport: &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type DatabaseUsage struct {
	DataBytes int64  // every database on the server
	WALBytes  *int64 // write-ahead log, nil if not reported
}

// DatabaseUsage reads the sizes CloudNativePG reports for a database's primary.
// It needs no rights beyond listing pods.
func (d *KubernetesService) DatabaseUsage(ctx context.Context, resource Resource) (DatabaseUsage, error) {
	pods, err := d.clientset.CoreV1().Pods(resource.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("cnpg.io/cluster=%s,cnpg.io/instanceRole=primary", resource.Name),
	})
	if err != nil {
		return DatabaseUsage{}, err
	}
	for _, pod := range pods.Items {
		if pod.DeletionTimestamp == nil && pod.Status.PodIP != "" {
			return d.scrapeDatabaseUsage(ctx, pod.Status.PodIP)
		}
	}
	return DatabaseUsage{}, ErrNotRunning
}

func (d *KubernetesService) scrapeDatabaseUsage(ctx context.Context, ip string) (DatabaseUsage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(ip, cnpgMetricsPort)+"/metrics", nil)
	if err != nil {
		return DatabaseUsage{}, err
	}
	res, err := d.metricsClient.Do(req)
	if err != nil {
		return DatabaseUsage{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return DatabaseUsage{}, fmt.Errorf("database metrics answered %s", res.Status)
	}
	return parseDatabaseUsage(io.LimitReader(res.Body, cnpgMetricsLimit))
}

func parseDatabaseUsage(metrics io.Reader) (DatabaseUsage, error) {
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(metrics)
	if err != nil {
		return DatabaseUsage{}, fmt.Errorf("read database metrics: %w", err)
	}

	var usage DatabaseUsage
	found := false
	for _, m := range families["cnpg_pg_database_size_bytes"].GetMetric() {
		if v := m.GetGauge().GetValue(); m.Gauge != nil && !math.IsNaN(v) {
			usage.DataBytes += int64(v)
			found = true
		}
	}
	if !found {
		return DatabaseUsage{}, errors.New("database metrics have no database size")
	}

	for _, m := range families["cnpg_collector_pg_wal"].GetMetric() {
		for _, label := range m.GetLabel() {
			if v := m.GetGauge().GetValue(); label.GetName() == "value" && label.GetValue() == "size" && m.Gauge != nil && !math.IsNaN(v) {
				size := int64(v)
				usage.WALBytes = &size
			}
		}
	}
	return usage, nil
}
