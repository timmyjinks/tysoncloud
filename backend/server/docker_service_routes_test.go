package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestDockerServiceRoutesHaveAliases(t *testing.T) {
	routes := map[string][]string{}
	if err := Mount(&Application{}).(*mux.Router).Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		path, _ := route.GetPathTemplate()
		methods, _ := route.GetMethods()
		routes[path] = append(routes[path], methods...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	found := 0
	for path, methods := range routes {
		old, renamed := strings.CutPrefix(path, "/docker_services")
		if renamed {
			old = "/services" + old
		} else if old = strings.Replace(path, "/{project_id}/docker_services", "/{project_id}/services", 1); old == path {
			continue
		}
		found += len(methods)
		if !slices.Equal(routes[old], methods) {
			t.Errorf("%s has %v, but %s has %v", path, methods, old, routes[old])
		}
	}
	if found != 12 {
		t.Errorf("%d Docker service routes, want 12", found)
	}
}

func TestIntegrationDockerServicePaths(t *testing.T) {
	ts := newTestServer(t)
	other, production := ts.addProject(t, "other_"+ts.suffix, "foreign")
	foreign, err := ts.store.GetServices(production.Id)
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		status int
		body   string
	}
	send := func(method, path, body string) result {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+ts.token)
		rec := httptest.NewRecorder()
		ts.router.ServeHTTP(rec, req)
		return result{rec.Code, rec.Body.String()}
	}
	var seen [2][]result
	for i, docker := range []string{"/docker_services", "/services"} {
		ts.router = Mount(ts.app)
		record := func(want int, method, path, body string, ids ...string) string {
			t.Helper()
			got := send(method, path, body)
			if got.status != want {
				t.Fatalf("%s %s = %d %s, want %d", method, path, got.status, got.body, want)
			}
			masked := got
			for _, id := range ids {
				masked.body = strings.ReplaceAll(masked.body, id, "ID")
			}
			seen[i] = append(seen[i], masked)
			return got.body
		}

		ts.call(t, "POST", ts.path+docker, `{"name":"web","image":"nginx","port":80}`, http.StatusCreated, nil)
		var list []ServiceResponse
		ts.call(t, "GET", ts.path+docker, "", http.StatusOK, &list)
		if len(list) != 1 {
			t.Fatalf("%s lists %+v", docker, list)
		}
		id := list[0].Id
		var one ServiceResponse
		ts.call(t, "GET", docker+"/"+id, "", http.StatusOK, &one)
		if one.Id != id || one.Image != "nginx" {
			t.Errorf("%s/%s = %+v", docker, id, one)
		}
		for _, same := range []string{docker + "/" + id, ts.path + docker} {
			alias := strings.Replace(same, docker, map[string]string{"/services": "/docker_services", "/docker_services": "/services"}[docker], 1)
			if a, b := send("GET", same, ""), send("GET", alias, ""); a != b {
				t.Errorf("%s = %v, but %s = %v", same, a, alias, b)
			}
		}

		record(http.StatusOK, "PUT", ts.path+docker+"/"+id, `{"name":"web","image":"nginx","port":81}`, id)
		record(http.StatusCreated, "POST", ts.path+docker+"/"+id+"/volumes", `{"mount_path":"/data","storage_gb":1}`, id)
		var volume VolumeResponse
		ts.call(t, "GET", docker+"/"+id+"/volumes", "", http.StatusOK, &volume)
		if volume.ServiceId != id || volume.MountPath != "/data" {
			t.Errorf("volume = %+v", volume)
		}
		record(http.StatusNoContent, "DELETE", ts.path+docker+"/"+id+"/volumes", "")
		record(http.StatusNotFound, "GET", docker+"/"+id+"/volumes", "")

		record(http.StatusNotFound, "GET", docker+"/"+foreign[0].Id, "")
		record(http.StatusNotFound, "GET", docker+"/"+foreign[0].Id+"/volumes", "")
		for _, rest := range []string{"", "/" + foreign[0].Id} {
			record(http.StatusNotFound, "DELETE", "/projects/"+other.Id+docker+rest, `{"ids":["`+foreign[0].Id+`"]}`)
		}
		record(http.StatusNotFound, "GET", "/projects/"+other.Id+docker, "")
		record(http.StatusNotFound, "POST", "/projects/"+other.Id+docker, `{"name":"x","image":"nginx","port":80}`)
		record(http.StatusNotFound, "PUT", "/projects/"+other.Id+docker+"/"+foreign[0].Id, `{"name":"x","image":"nginx","port":80}`)

		record(http.StatusNoContent, "DELETE", ts.path+docker+"/"+id, "")
		ts.call(t, "POST", ts.path+docker, `{"name":"bulk","image":"nginx","port":80}`, http.StatusCreated, nil)
		ts.call(t, "GET", ts.path+docker, "", http.StatusOK, &list)
		record(http.StatusOK, "DELETE", ts.path+docker, `{"ids":["`+list[0].Id+`"]}`, list[0].Id)
		record(http.StatusOK, "GET", ts.path+docker, "")
	}
	if !slices.Equal(seen[0], seen[1]) {
		t.Errorf("the paths differ:\n%v\n%v", seen[0], seen[1])
	}
}

func TestIntegrationDockerServicePathsShareTheRateLimit(t *testing.T) {
	ts := newTestServer(t)
	limited := false
	for i := range 80 {
		req := httptest.NewRequest("GET", ts.path+[]string{"/docker_services", "/services"}[i%2], nil)
		req.Header.Set("Authorization", "Bearer "+ts.token)
		rec := httptest.NewRecorder()
		ts.router.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Error("80 requests across both paths weren't limited, so each path has its own limit")
	}
}

func TestIntegrationDockerServiceShellWithoutPod(t *testing.T) {
	ts := newTestServer(t)
	svc, err := ts.store.CreateService(ts.user, ts.project.Id, "", "web", "nginx", nil, 80, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, docker := range []string{"/docker_services/", "/services/"} {
		req := httptest.NewRequest("GET", ts.path+docker+svc.Id+"/shell", nil)
		req.Header.Set("Sec-WebSocket-Protocol", "bearer, "+ts.token)
		rec := httptest.NewRecorder()
		ts.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Errorf("%s: status = %d, want 409: %s", docker, rec.Code, rec.Body)
		}
	}
}

func TestIntegrationDockerServiceLogs(t *testing.T) {
	ts := newTestServer(t)
	svc, err := ts.store.CreateService(ts.user, ts.project.Id, "", "web", "nginx", nil, 80, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.store.UpdateServiceStatusById(svc.Id, "running"); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{"app": svc.ResourceName}
	if _, err := ts.cs.AppsV1().Deployments(svc.Namespace).Create(context.Background(), &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: svc.ResourceName},
		Spec:       appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: labels}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.cs.CoreV1().Pods(svc.Namespace).Create(context.Background(), &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: svc.ResourceName + "-1", Labels: labels},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: svc.ResourceName}}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ts.router)
	t.Cleanup(srv.Close)

	var first [2]string
	for i, docker := range []string{"/docker_services/", "/services/"} {
		dialer := websocket.Dialer{Subprotocols: []string{"bearer", ts.token}}
		ws, _, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+ts.path+docker+svc.Id+"/logs", nil)
		if err != nil {
			t.Fatalf("%s: %v", docker, err)
		}
		var line struct{ Message string }
		_, data, err := ws.ReadMessage()
		ws.Close()
		if err != nil || json.Unmarshal(data, &line) != nil {
			t.Fatalf("%s: %q, %v", docker, data, err)
		}
		first[i] = line.Message
	}
	if first[0] == "" || first[0] != first[1] {
		t.Errorf("logs = %q", first)
	}
}
