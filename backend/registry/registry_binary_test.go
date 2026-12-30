package registry

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type liveRegistry struct {
	t      *testing.T
	binary string
	config string
	url    string
	stop   func()
}

func (r *liveRegistry) start() {
	r.t.Helper()
	cmd := exec.Command(r.binary, "serve", r.config)
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.stop = func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	for range 100 {
		if res, err := http.Get(r.url + "/v2/"); err == nil {
			res.Body.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	r.stop()
	r.t.Fatal("the registry didn't start")
}

func (r *liveRegistry) collectGarbage() {
	r.t.Helper()
	r.stop()
	if out, err := exec.Command(r.binary, "garbage-collect", r.config).CombinedOutput(); err != nil {
		r.t.Fatalf("garbage-collect: %v\n%s", err, out)
	}
	r.start()
}

func (r *liveRegistry) do(method, url, contentType string, body []byte) (int, []byte, http.Header) {
	r.t.Helper()
	if !strings.HasPrefix(url, "http") {
		url = r.url + url
	}
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Add("Accept", "application/vnd.oci.image.manifest.v1+json")
	req.Header.Add("Accept", "application/vnd.oci.image.index.v1+json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	content, err := io.ReadAll(res.Body)
	if err != nil {
		r.t.Fatal(err)
	}
	return res.StatusCode, content, res.Header
}

type descriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int    `json:"size"`
}

func (r *liveRegistry) pushBlob(repo, mediaType, content string) descriptor {
	r.t.Helper()
	d := descriptor{mediaType, fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(content))), len(content)}
	if status, _, _ := r.do(http.MethodHead, "/v2/"+repo+"/blobs/"+d.Digest, "", nil); status == http.StatusOK {
		return d
	}
	status, body, header := r.do(http.MethodPost, "/v2/"+repo+"/blobs/uploads/", "", nil)
	if status != http.StatusAccepted {
		r.t.Fatalf("start upload: %d %s", status, body)
	}
	if status, body, _ := r.do(http.MethodPut, header.Get("Location")+"&digest="+d.Digest, "application/octet-stream", []byte(content)); status != http.StatusCreated {
		r.t.Fatalf("upload: %d %s", status, body)
	}
	return d
}

func (r *liveRegistry) pushManifest(repo, ref, mediaType string, manifest object) descriptor {
	r.t.Helper()
	manifest["schemaVersion"], manifest["mediaType"] = 2, mediaType
	raw, err := json.Marshal(manifest)
	if err != nil {
		r.t.Fatal(err)
	}
	d := descriptor{mediaType, fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), len(raw)}
	if ref == "" {
		ref = d.Digest
	}
	if status, body, _ := r.do(http.MethodPut, "/v2/"+repo+"/manifests/"+ref, mediaType, raw); status != http.StatusCreated {
		r.t.Fatalf("push %s:%s: %d %s", repo, ref, status, body)
	}
	return d
}

func (r *liveRegistry) pushImage(repo, tag, content string) descriptor {
	r.t.Helper()
	return r.pushManifest(repo, tag, "application/vnd.oci.image.manifest.v1+json", object{
		"config": r.pushBlob(repo, "application/vnd.oci.image.config.v1+json", `{"name":"`+content+`"}`),
		"layers": []descriptor{
			r.pushBlob(repo, "application/vnd.oci.image.layer.v1.tar", "shared layer"),
			r.pushBlob(repo, "application/vnd.oci.image.layer.v1.tar", "layer "+content),
		},
	})
}

func (r *liveRegistry) pull(repo, ref string) error {
	r.t.Helper()
	status, raw, _ := r.do(http.MethodGet, "/v2/"+repo+"/manifests/"+ref, "", nil)
	if status != http.StatusOK {
		return fmt.Errorf("manifest %s:%s: %d", repo, ref, status)
	}
	var m struct {
		Config    *descriptor
		Layers    []descriptor
		Manifests []descriptor
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	for _, child := range m.Manifests {
		if err := r.pull(repo, child.Digest); err != nil {
			return err
		}
	}
	if m.Config != nil {
		m.Layers = append(m.Layers, *m.Config)
	}
	for _, blob := range m.Layers {
		status, content, _ := r.do(http.MethodGet, "/v2/"+repo+"/blobs/"+blob.Digest, "", nil)
		if got := fmt.Sprintf("sha256:%x", sha256.Sum256(content)); status != http.StatusOK || got != blob.Digest {
			return fmt.Errorf("blob %s: %d, content %s", blob.Digest, status, got)
		}
	}
	return nil
}

func TestWithRegistryBinary(t *testing.T) {
	binary := os.Getenv("TEST_REGISTRY_BINARY")
	if binary == "" {
		t.Skip("TEST_REGISTRY_BINARY not set")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	f := newFixture(t)
	r := &liveRegistry{t: t, binary: binary, config: filepath.Join(t.TempDir(), "config.yml"), url: "http://" + addr}
	config := fmt.Sprintf("version: 0.1\nstorage:\n  cache:\n    blobdescriptor: inmemory\n  delete:\n    enabled: true\n  filesystem:\n    rootdirectory: %s\nhttp:\n  addr: %s\n", f.Root, addr)
	if err := os.WriteFile(r.config, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	r.start()
	defer func() { r.stop() }()

	r.pushImage("svc-deleted", "deployed", "promoted")
	r.pushImage("svc-deleted", "same-digest", "promoted")
	r.pushImage("svc-deleted", "old", "old")
	for _, tag := range []string{"aaaaaa1", "aaaaaa2", "aaaaaa3", "aaaaaa4", "pr-1-aaaaaa5"} {
		r.pushImage("svc-a", tag, tag)
		time.Sleep(10 * time.Millisecond)
	}
	r.pushImage("svc-a", "latest", "replaced")
	r.pushImage("svc-a", "latest", "aaaaaa4")
	const indexType = "application/vnd.oci.image.index.v1+json"
	for _, name := range []string{"used", "unused"} {
		r.pushManifest("multi", name, indexType, object{"manifests": []descriptor{
			r.pushImage("multi", "", name+" amd64"), r.pushImage("multi", "", name+" arm64"),
		}})
	}

	c := f.cleanup(host+"svc-deleted:deployed", host+"multi:used")
	c.Now = time.Now
	f.run(c)
	if f.gcRequested() || len(f.left()) != 14 {
		t.Fatalf("images pushed just now were deleted: %v", f.left())
	}
	c.Now = func() time.Time { return time.Now().Add(48 * time.Hour) }
	c.Delete = false
	f.run(c)
	if f.gcRequested() || len(f.left()) != 14 {
		t.Fatalf("the report deleted images: %v", f.left())
	}

	c.Delete = true
	f.run(c)
	if !f.gcRequested() {
		t.Fatal("no garbage collection was requested")
	}
	before := blobCount(t, f)
	r.collectGarbage()

	for _, ref := range []string{"svc-deleted:deployed", "svc-deleted:same-digest", "multi:used", "svc-a:aaaaaa2", "svc-a:aaaaaa3", "svc-a:aaaaaa4", "svc-a:latest"} {
		repo, tag, _ := strings.Cut(ref, ":")
		if err := r.pull(repo, tag); err != nil {
			t.Errorf("pull %s: %v", ref, err)
		}
	}
	for _, ref := range []string{"svc-deleted:old", "multi:unused", "svc-a:aaaaaa1", "svc-a:pr-1-aaaaaa5"} {
		repo, tag, _ := strings.Cut(ref, ":")
		if err := r.pull(repo, tag); err == nil {
			t.Errorf("%s can still be pulled", ref)
		}
	}
	if left := len(f.left()); left != 7 {
		t.Errorf("%d manifests left, want 7: %v", left, f.left())
	}
	if after := blobCount(t, f); before-after != 19 {
		t.Errorf("%d blobs before and %d after garbage collection, want 19 fewer", before, after)
	}

	if err := os.Remove(filepath.Join(f.Root, gcRequestFile)); err != nil {
		t.Fatal(err)
	}
	f.run(c)
	if f.gcRequested() {
		t.Error("the second run found something to collect")
	}
	r.pushImage("svc-a", "aaaaaa1", "aaaaaa1")
	if err := r.pull("svc-a", "aaaaaa1"); err != nil {
		t.Errorf("a deleted image can't be pushed again: %v", err)
	}
}

func blobCount(t *testing.T, f fixture) int {
	t.Helper()
	contents, err := f.Read()
	if err != nil {
		t.Fatal(err)
	}
	return len(contents.BlobSizes)
}
