package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return New(pool)
}

func randSuffix(t *testing.T) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func randInt64(t *testing.T) int64 {
	t.Helper()
	n, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	return n.Int64() + 1
}

func newProject(t *testing.T, s *Store, userId string) ProjectsTable {
	t.Helper()
	p, err := s.CreateProject(userId, "proj-"+randSuffix(t))
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = s.DeleteProject(userId, p.Id) })
	return p
}

func TestIntegrationProjects(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)

	empty, err := s.GetProjects(user)
	if err != nil {
		t.Fatalf("GetProjects: %v", err)
	}
	if b, _ := json.Marshal(empty); string(b) != "[]" {
		t.Errorf("empty GetProjects marshals to %s, want []", b)
	}

	p := newProject(t, s, user)
	if p.Namespace != "proj-"+p.Id {
		t.Errorf("namespace = %q, want proj-%s", p.Namespace, p.Id)
	}

	if err := s.UpdateProject(p.Id, user, "renamed"); err != nil {
		t.Fatalf("UpdateProject: %v", err)
	}
	got, err := s.GetProject(p.Id, user)
	if err != nil || got.Name != "renamed" {
		t.Fatalf("GetProject = %+v, %v", got, err)
	}

	if _, err := s.GetProject(p.Id, "someone-else"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetProject for another user: err = %v, want ErrNoRows", err)
	}

	owner, err := s.GetProjectOwnerId(p.Id)
	if err != nil || owner != user {
		t.Errorf("GetProjectOwnerId = %q, %v", owner, err)
	}

	if _, err := s.CreateProject(user, "renamed"); err == nil {
		t.Errorf("duplicate project name should fail")
	} else if msg, ok := GetPostgresErrorMessage(err.Error()); !ok || !strings.Contains(msg, "name is already taken") {
		t.Errorf("duplicate project error %q maps to %q", err, msg)
	}
}

func TestIntegrationServicesAndVolumes(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p := newProject(t, s, user)

	svc, err := s.CreateService(user, p.Id, "web", "nginx:1", nil, 8080, true)
	if err != nil {
		t.Fatalf("CreateService: %v", err)
	}
	if svc.PublicDomain != "tc-"+svc.Id+".tysonjenkins.dev" {
		t.Errorf("public_domain = %q", svc.PublicDomain)
	}
	if svc.PrivateDomain != "svc-"+svc.Id+"."+p.Namespace+".svc.cluster.local" {
		t.Errorf("private_domain = %q", svc.PrivateDomain)
	}
	if svc.ResourceName != "svc-"+svc.Id || svc.Status != "pending" || svc.Port != 8080 {
		t.Errorf("unexpected service row: %+v", svc)
	}

	domain := "custom-" + randSuffix(t)
	custom, err := s.CreateService(user, p.Id, "api", "api:1", &domain, 3000, true)
	if err != nil {
		t.Fatalf("CreateService with domain: %v", err)
	}
	if custom.PublicDomain != "tc-"+domain+".tysonjenkins.dev" {
		t.Errorf("custom public_domain = %q", custom.PublicDomain)
	}

	if _, err := s.CreateService(user, p.Id, "api2", "api:1", &domain, 3000, true); err == nil {
		t.Errorf("reusing a public domain should fail")
	} else if msg, _ := GetPostgresErrorMessage(err.Error()); !strings.Contains(msg, "domain is already taken") {
		t.Errorf("duplicate domain error %q maps to %q", err, msg)
	}

	if _, err := s.CreateService("someone-else", p.Id, "x", "x", nil, 80, true); err == nil {
		t.Errorf("CreateService on another user's project should fail")
	}

	if _, err := s.GetService(svc.Id, "someone-else"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetService for another user: err = %v, want ErrNoRows", err)
	}

	list, err := s.GetServices(p.Id, user)
	if err != nil || len(list) != 2 || list[0].Id != custom.Id {
		t.Fatalf("GetServices = %d rows (first %v), %v; want 2 newest first", len(list), list, err)
	}

	updated, err := s.UpdateService(svc.Id, user, "web2", "nginx:2", nil, 8081, nil)
	if err != nil || updated.Name != "web2" || updated.Image != "nginx:2" || updated.Port != 8081 {
		t.Fatalf("UpdateService = %+v, %v", updated, err)
	}

	if st, err := s.UpdateServiceStatus(svc.Id, user, "running"); err != nil || st.Status != "running" {
		t.Errorf("UpdateServiceStatus = %+v, %v", st, err)
	}
	if _, err := s.UpdateServiceStatus(svc.Id, user, "bogus"); err == nil {
		t.Errorf("invalid status should violate the check constraint")
	}
	if st, err := s.UpdateServiceStatusById(svc.Id, "failed"); err != nil || st.Status != "failed" {
		t.Errorf("UpdateServiceStatusById = %+v, %v", st, err)
	}
	if img, err := s.UpdateServiceImageById(svc.Id, "nginx:3"); err != nil || img.Image != "nginx:3" {
		t.Errorf("UpdateServiceImageById = %+v, %v", img, err)
	}
	if prt, err := s.UpdateServicePortById(svc.Id, 9090); err != nil || prt.Port != 9090 {
		t.Errorf("UpdateServicePortById = %+v, %v", prt, err)
	}

	vol, err := s.CreateVolume(svc.Id, user, "/data", 5)
	if err != nil || vol.MountPath != "/data" || vol.StorageGB != 5 {
		t.Fatalf("CreateVolume = %+v, %v", vol, err)
	}
	if _, err := s.CreateVolume(svc.Id, user, "/other", 5); err == nil || !strings.Contains(err.Error(), "already has a volume") {
		t.Errorf("second volume: err = %v", err)
	}
	if got, err := s.GetVolume(svc.Id); err != nil || got.Id != vol.Id {
		t.Errorf("GetVolume = %+v, %v", got, err)
	}
	if err := s.DeleteVolume(svc.Id, "someone-else"); err == nil {
		t.Errorf("DeleteVolume by another user should fail")
	}
	if err := s.DeleteVolume(svc.Id, user); err != nil {
		t.Errorf("DeleteVolume: %v", err)
	}

	if err := s.DeleteService(svc.Id, "someone-else"); err == nil {
		t.Errorf("DeleteService by another user should fail")
	}
	if err := s.DeleteService(svc.Id, user); err != nil {
		t.Errorf("DeleteService: %v", err)
	}
	if _, err := s.GetServiceById(svc.Id); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("deleted service still found: %v", err)
	}
}

func TestIntegrationDatabases(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p := newProject(t, s, user)

	d, err := s.CreateDatabase(user, p.Id, "main", "postgres", 5432, 4)
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if d.InternalDomain != "db-"+d.Id+"-rw."+p.Namespace+".svc.cluster.local" || d.ResourceName != "db-"+d.Id {
		t.Errorf("unexpected database row: %+v", d)
	}

	if got, err := s.GetDatabase(d.Id, user); err != nil || got.Id != d.Id {
		t.Errorf("GetDatabase = %+v, %v", got, err)
	}
	up, err := s.UpdateDatabase(d.Id, user, "main2", 8)
	if err != nil || up.Name != "main2" || up.StorageGB != 8 {
		t.Errorf("UpdateDatabase = %+v, %v", up, err)
	}
	if list, err := s.GetDatabases(p.Id, user); err != nil || len(list) != 1 {
		t.Errorf("GetDatabases = %v, %v", list, err)
	}
	if err := s.DeleteDatabase(d.Id, user); err != nil {
		t.Errorf("DeleteDatabase: %v", err)
	}
	if err := s.DeleteDatabase(d.Id, user); err == nil {
		t.Errorf("deleting a missing database should fail")
	}
}

func TestIntegrationGithub(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p := newProject(t, s, user)
	installation := randInt64(t)
	installationStr := big.NewInt(installation).String()

	if err := s.CreateGithubConnection(user, installation); err != nil {
		t.Fatalf("CreateGithubConnection: %v", err)
	}
	t.Cleanup(func() { _ = s.DeleteGithubConnectionByInstallationId(installationStr) })

	conn, err := s.GetGithubConnectionByInstallationId(installationStr)
	if err != nil || conn.UserId != user || conn.InstallationId != installation {
		t.Fatalf("GetGithubConnectionByInstallationId = %+v, %v", conn, err)
	}
	if byUser, err := s.GetGithubConnection(user); err != nil || byUser.Id != conn.Id {
		t.Errorf("GetGithubConnection = %+v, %v", byUser, err)
	}

	repoId := randInt64(t)
	g, err := s.CreateGithubService(user, p.Id, "app", conn.Id, "me/app", repoId, "/", "main", nil, 3000, true)
	if err != nil {
		t.Fatalf("CreateGithubService: %v", err)
	}
	if g.GithubConnectionId != conn.Id || g.PrivateDomain != "svc-"+g.Id+"."+p.Namespace+".svc.cluster.local" {
		t.Errorf("unexpected github service row: %+v", g)
	}

	if st, err := s.UpdateGithubServiceStatus(g.Id, user, "building"); err != nil || st.Status != "building" {
		t.Errorf("UpdateGithubServiceStatus = %+v, %v", st, err)
	}
	if _, err := s.UpdateGithubServiceStatus(g.Id, "someone-else", "running"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("UpdateGithubServiceStatus by another user: err = %v, want ErrNoRows", err)
	}
	if st, err := s.UpdateGithubServiceStatusById(g.Id, "running"); err != nil || st.Status != "running" {
		t.Errorf("UpdateGithubServiceStatusById = %+v, %v", st, err)
	}
	if prt, err := s.UpdateGithubServicePortById(g.Id, 4000); err != nil || prt.Port != 4000 {
		t.Errorf("UpdateGithubServicePortById = %+v, %v", prt, err)
	}

	branch := "dev"
	if up, err := s.UpdateGithubService(g.Id, user, "app2", nil, 5000, &branch, nil); err != nil || up.Name != "app2" || up.Branch != "dev" || up.Port != 5000 {
		t.Errorf("UpdateGithubService = %+v, %v", up, err)
	}

	if list, err := s.GetGithubServicesByRepoId(repoId); err != nil || len(list) != 1 {
		t.Errorf("GetGithubServicesByRepoId = %v, %v", list, err)
	}

	if err := s.DeleteGithubConnectionByInstallationId(installationStr); err != nil {
		t.Fatalf("DeleteGithubConnectionByInstallationId: %v", err)
	}
	detached, err := s.GetGithubServiceById(g.Id)
	if err != nil || detached.GithubConnectionId != "" {
		t.Fatalf("detached service = %+v, %v", detached, err)
	}
	if err := s.CreateGithubConnection(user, installation); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	conn2, err := s.GetGithubConnection(user)
	if err != nil {
		t.Fatalf("GetGithubConnection after reconnect: %v", err)
	}
	if err := s.RelinkGithubServices(user, conn2.Id); err != nil {
		t.Fatalf("RelinkGithubServices: %v", err)
	}
	if relinked, err := s.GetGithubServiceById(g.Id); err != nil || relinked.GithubConnectionId != conn2.Id {
		t.Errorf("relinked service = %+v, %v", relinked, err)
	}

	if err := s.DeleteGithubService(g.Id, user); err != nil {
		t.Errorf("DeleteGithubService: %v", err)
	}
}

func TestIntegrationPreviewEnvironments(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p := newProject(t, s, user)

	src, err := s.CreateService(user, p.Id, "web", "nginx:1", nil, 80, true)
	if err != nil {
		t.Fatalf("CreateService: %v", err)
	}
	copy, err := s.EnsureServiceCopy(user, src, 7)
	if err != nil || copy.Name != "web-pr-7" {
		t.Fatalf("EnsureServiceCopy = %+v, %v", copy, err)
	}
	if again, err := s.EnsureServiceCopy(user, src, 7); err != nil || again.Id != copy.Id {
		t.Errorf("EnsureServiceCopy is not idempotent: %+v, %v", again, err)
	}

	ns := "preview-" + randSuffix(t)
	env, err := s.EnsurePreviewEnvironment(p.Id, "pr-7", 7, ns, 0)
	if err != nil || env.Pr != 7 || env.CommentID != 0 {
		t.Fatalf("EnsurePreviewEnvironment = %+v, %v", env, err)
	}
	if again, err := s.EnsurePreviewEnvironment(p.Id, "pr-7", 7, ns, 0); err != nil || again.Id != env.Id {
		t.Errorf("EnsurePreviewEnvironment is not idempotent: %+v, %v", again, err)
	}

	link, err := s.EnsurePreviewEnvironmentService(env.Id, "service", copy.Id)
	if err != nil {
		t.Fatalf("EnsurePreviewEnvironmentService: %v", err)
	}
	if again, err := s.EnsurePreviewEnvironmentService(env.Id, "service", copy.Id); err != nil || again.Id != link.Id {
		t.Errorf("EnsurePreviewEnvironmentService is not idempotent: %+v, %v", again, err)
	}

	s.SetPreviewCommentID(p.Id, 7, 12345)
	if got := s.GetPreviewCommentID(p.Id, 7); got != 12345 {
		t.Errorf("GetPreviewCommentID = %d, want 12345", got)
	}

	ids, err := s.GetPreviewCopyIDs(p.Id)
	if err != nil || !ids[copy.Id] || ids[src.Id] {
		t.Errorf("GetPreviewCopyIDs = %v, %v", ids, err)
	}
	prod, err := s.GetProductionServices(p.Id, user)
	if err != nil || len(prod) != 1 || prod[0].Id != src.Id {
		t.Errorf("GetProductionServices = %v, %v", prod, err)
	}

	source, err := s.GetPreviewEnvironmentSource("service", copy.Id)
	if err != nil || source.Name != "web-pr-7" {
		t.Errorf("GetPreviewEnvironmentSource = %+v, %v", source, err)
	}

	if err := s.DeletePreviewEnvironmentServicesBySource(copy.Id); err != nil {
		t.Errorf("DeletePreviewEnvironmentServicesBySource: %v", err)
	}
	if svcs, err := s.GetPreviewEnvironmentServices(env.Id); err != nil || len(svcs) != 0 {
		t.Errorf("GetPreviewEnvironmentServices after delete = %v, %v", svcs, err)
	}
	if err := s.DeletePreviewEnvironment(env.Id); err != nil {
		t.Errorf("DeletePreviewEnvironment: %v", err)
	}
}

func TestIntegrationVisibility(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p := newProject(t, s, user)
	private, public := false, true

	domain := "cache-" + randSuffix(t)
	svc, err := s.CreateService(user, p.Id, "cache", "redis", &domain, 6379, false)
	if err != nil || svc.Public || svc.PublicDomain != "tc-"+domain+".tysonjenkins.dev" {
		t.Fatalf("private service = %+v, %v; want private with its domain reserved", svc, err)
	}
	for _, step := range []struct {
		set  *bool
		want bool
	}{{nil, false}, {&public, true}, {nil, true}, {&private, false}} {
		got, err := s.UpdateService(svc.Id, user, "cache", "redis", &domain, 6379, step.set)
		if err != nil || got.Public != step.want || got.PublicDomain != svc.PublicDomain {
			t.Errorf("after update: %+v, %v; want public = %v and the same domain", got, err, step.want)
		}
	}
	if _, err := s.UpdateService(svc.Id, "someone-else", "cache", "redis", nil, 6379, &public); err == nil {
		t.Error("another user changed the visibility")
	}
	if got, err := s.IsServicePublic(svc.Id); err != nil || got {
		t.Errorf("IsServicePublic = %v, %v", got, err)
	}
	if _, err := s.IsServicePublic("00000000-0000-4000-8000-000000000000"); err == nil {
		t.Error("a missing service has a visibility")
	}

	copy, err := s.EnsureServiceCopy(user, svc, 7)
	if err != nil || copy.Public {
		t.Fatalf("copy of a private service = %+v, %v", copy, err)
	}
	if _, err := s.UpdateService(svc.Id, user, "cache", "redis", &domain, 6379, &public); err != nil {
		t.Fatal(err)
	}
	if copy, err = s.EnsureServiceCopy(user, svc, 7); err != nil || !copy.Public {
		t.Errorf("copy = %+v, %v; want the source's current visibility", copy, err)
	}
	if hidden, err := s.HidePreviewCopies("service", p.Id, copy.Name); err != nil || len(hidden) != 1 || hidden[0].Id != copy.Id {
		t.Errorf("HidePreviewCopies = %+v, %v", hidden, err)
	}
	if src, err := s.GetPreviewEnvironmentSource("service", copy.Id); err != nil || src.Public {
		t.Errorf("hidden copy = %+v, %v", src, err)
	}

	installation := randInt64(t)
	if err := s.CreateGithubConnection(user, installation); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteGithubConnectionByInstallationId(big.NewInt(installation).String()) })
	conn, err := s.GetGithubConnection(user)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.CreateGithubService(user, p.Id, "worker", conn.Id, "me/worker", randInt64(t), "/", "main", nil, 3000, false)
	if err != nil || g.Public {
		t.Fatalf("private github service = %+v, %v", g, err)
	}
	if ghCopy, err := s.EnsureGithubServiceCopy(user, g, 7); err != nil || ghCopy.Public {
		t.Errorf("copy of a private github service = %+v, %v", ghCopy, err)
	}
	if g, err = s.UpdateGithubService(g.Id, user, "worker", nil, 3000, nil, nil); err != nil || g.Public {
		t.Errorf("update without a visibility = %+v, %v", g, err)
	}
	if g, err = s.UpdateGithubService(g.Id, user, "worker", nil, 3000, nil, &public); err != nil || !g.Public {
		t.Errorf("made public = %+v, %v", g, err)
	}
}
