package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"strconv"
	"strings"
	"sync"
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
	production, err := s.GetProductionEnvironment(p.Id)
	if err != nil || production.Namespace != "proj-"+p.Id {
		t.Errorf("GetProductionEnvironment = %+v, %v, want namespace proj-%s", production, err, p.Id)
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

	svc, err := s.CreateService(user, p.Id, "", "web", "nginx:1", nil, 8080, true)
	if err != nil {
		t.Fatalf("CreateService: %v", err)
	}
	if svc.PublicDomain != "tc-"+svc.Id+".tysonjenkins.dev" {
		t.Errorf("public_domain = %q", svc.PublicDomain)
	}
	if svc.PrivateDomain != "svc-"+svc.Id+".proj-"+p.Id+".svc.cluster.local" {
		t.Errorf("private_domain = %q", svc.PrivateDomain)
	}
	if svc.ResourceName != "svc-"+svc.Id || svc.Status != "pending" || svc.Port != 8080 {
		t.Errorf("unexpected service row: %+v", svc)
	}

	domain := "custom-" + randSuffix(t)
	custom, err := s.CreateService(user, p.Id, "", "api", "api:1", &domain, 3000, true)
	if err != nil {
		t.Fatalf("CreateService with domain: %v", err)
	}
	if custom.PublicDomain != "tc-"+domain+".tysonjenkins.dev" {
		t.Errorf("custom public_domain = %q", custom.PublicDomain)
	}

	if _, err := s.CreateService(user, p.Id, "", "api2", "api:1", &domain, 3000, true); err == nil {
		t.Errorf("reusing a public domain should fail")
	} else if msg, _ := GetPostgresErrorMessage(err.Error()); !strings.Contains(msg, "domain is already taken") {
		t.Errorf("duplicate domain error %q maps to %q", err, msg)
	}

	if _, err := s.CreateService("someone-else", p.Id, "", "x", "x", nil, 80, true); err == nil {
		t.Errorf("CreateService on another user's project should fail")
	}

	if _, err := s.GetService(svc.Id, "someone-else"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetService for another user: err = %v, want ErrNoRows", err)
	}

	list, err := s.GetServices(production(t, s, p).Id)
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
	if got, err := s.PromoteService(custom.Id, "nginx:3", 81); err != nil || got.Image != "nginx:3" || got.Port != 81 || got.PublicDomain != custom.PublicDomain {
		t.Errorf("PromoteService = %+v, %v; want the domain kept", got, err)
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

	d, err := s.CreateDatabase(user, p.Id, "", "main", "postgres", 5432, 4)
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if d.InternalDomain != "db-"+d.Id+"-rw."+"proj-"+p.Id+".svc.cluster.local" || d.ResourceName != "db-"+d.Id {
		t.Errorf("unexpected database row: %+v", d)
	}

	if got, err := s.GetDatabase(d.Id, user); err != nil || got.Id != d.Id {
		t.Errorf("GetDatabase = %+v, %v", got, err)
	}
	up, err := s.UpdateDatabase(d.Id, user, "main2", 8)
	if err != nil || up.Name != "main2" || up.StorageGB != 8 {
		t.Errorf("UpdateDatabase = %+v, %v", up, err)
	}
	if list, err := s.GetDatabases(production(t, s, p).Id); err != nil || len(list) != 1 {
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
	g, err := s.CreateGithubService(user, p.Id, "", "app", conn.Id, "me/app", repoId, "/", "main", nil, 3000, true)
	if err != nil {
		t.Fatalf("CreateGithubService: %v", err)
	}
	if g.GithubConnectionId != conn.Id || g.PrivateDomain != "svc-"+g.Id+".proj-"+p.Id+".svc.cluster.local" {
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

	if list, err := s.GetPushServicesByRepoId(repoId); err != nil || len(list) != 1 {
		t.Errorf("GetPushServicesByRepoId = %v, %v", list, err)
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

func production(t *testing.T, s *Store, p ProjectsTable) EnvironmentsTable {
	t.Helper()
	e, err := s.GetProductionEnvironment(p.Id)
	if err != nil {
		t.Fatalf("GetProductionEnvironment: %v", err)
	}
	return e
}

func newEnvironment(t *testing.T, s *Store, p ProjectsTable, name string) EnvironmentsTable {
	t.Helper()
	e, err := queryOne[EnvironmentsTable](s, `
		insert into environments as e (project_id, name, namespace) values ($1, $2, 'proj-' || gen_random_uuid())
		returning `+environmentColumns, p.Id, name)
	if err != nil {
		t.Fatalf("create environment %s: %v", name, err)
	}
	return e
}

func TestIntegrationProductionIsTheDefault(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p := newProject(t, s, user)

	prod := production(t, s, p)
	if prod.Namespace != "proj-"+p.Id || !prod.IsProduction() || prod.IsPreview() {
		t.Errorf("production = %+v, want the project's namespace %s", prod, "proj-"+p.Id)
	}
	svc, err := s.CreateService(user, p.Id, "", "web", "nginx", nil, 80, true)
	if err != nil || svc.EnvironmentId != prod.Id || svc.Namespace != prod.Namespace || svc.ResourceName != "svc-"+svc.Id {
		t.Errorf("service without an environment = %+v, %v; want it in production", svc, err)
	}
	db, err := s.CreateDatabase(user, p.Id, "", "main", "postgres", 5432, 1)
	if err != nil || db.EnvironmentId != prod.Id {
		t.Errorf("database without an environment = %+v, %v; want it in production", db, err)
	}
	if err := s.DeleteEnvironment(p.Id, prod.Id); err != nil {
		t.Fatal(err)
	}
	production(t, s, p)
}

func TestIntegrationEnvironmentsAreSeparate(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p, other := newProject(t, s, user), newProject(t, s, user)
	prod, staging := production(t, s, p), newEnvironment(t, s, p, "staging")

	for _, env := range []EnvironmentsTable{prod, staging} {
		svc, err := s.CreateService(user, p.Id, env.Id, "web", "nginx", nil, 80, true)
		if err != nil {
			t.Fatalf("web in %s: %v", env.Name, err)
		}
		if want := "svc-" + svc.Id + "." + env.Namespace + ".svc.cluster.local"; svc.PrivateDomain != want || svc.Namespace != env.Namespace {
			t.Errorf("web in %s = %+v, want private domain %s", env.Name, svc, want)
		}
		if list, err := s.GetServices(env.Id); err != nil || len(list) != 1 || list[0].Id != svc.Id {
			t.Errorf("services in %s = %v, %v", env.Name, list, err)
		}
	}
	if _, err := s.CreateService(user, p.Id, staging.Id, "web", "nginx", nil, 80, true); err == nil || !strings.Contains(err.Error(), "duplicate key") {
		t.Errorf("second web in staging: err = %v", err)
	}

	if _, err := s.CreateService(user, other.Id, staging.Id, "stray", "nginx", nil, 80, true); err == nil {
		t.Error("created a service in another project's environment")
	}
	if _, err := s.CreateDatabase(user, other.Id, staging.Id, "stray", "postgres", 5432, 1); err == nil {
		t.Error("created a database in another project's environment")
	}
	if _, err := s.GetEnvironment(other.Id, staging.Id); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("another project's environment: err = %v, want ErrNoRows", err)
	}

	if _, err := s.CreateDatabase(user, p.Id, staging.Id, "main", "postgres", 5432, 1); err != nil {
		t.Fatal(err)
	}
	stagingWeb, err := s.GetServices(staging.Id)
	if err != nil || len(stagingWeb) != 1 {
		t.Fatalf("services in staging = %v, %v", stagingWeb, err)
	}
	if err := s.DeleteEnvironment(p.Id, staging.Id); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.db.QueryRow(ctx(), `
		select (select count(*) from services where environment_id = $1)
		     + (select count(*) from docker_services where service_id = $2)
		     + (select count(*) from databases d where not exists (select 1 from services s where s.id = d.service_id))`,
		staging.Id, stagingWeb[0].Id).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left after deleting the environment = %d, %v", left, err)
	}
	if list, err := s.GetServices(prod.Id); err != nil || len(list) != 1 {
		t.Errorf("production after deleting staging = %v, %v", list, err)
	}
}

func TestIntegrationPreviews(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p := newProject(t, s, user)
	prod := production(t, s, p)

	src, err := s.CreateService(user, p.Id, "", "web", "nginx:1", nil, 80, true)
	if err != nil {
		t.Fatalf("CreateService: %v", err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := s.EnsurePreviewEnvironment(p.Id, 7); err != nil {
				t.Errorf("EnsurePreviewEnvironment: %v", err)
			}
		})
	}
	wg.Wait()
	envs, err := s.GetEnvironments(p.Id)
	if err != nil || len(envs) != 2 || !envs[0].IsProduction() || !envs[1].IsPreview() {
		t.Fatalf("environments = %+v, %v; want production and one preview", envs, err)
	}
	env := envs[1]
	if want := "prev-" + strings.ReplaceAll(p.Id, "-", "") + "-pr-7"; *env.Pr != 7 || env.Name != "pr-7" || env.Namespace != want {
		t.Errorf("preview = %+v, want namespace %s", env, want)
	}

	copy, err := s.EnsureServiceCopy(user, src, env.Id)
	if err != nil || copy.Name != "web" || copy.EnvironmentId != env.Id {
		t.Fatalf("EnsureServiceCopy = %+v, %v", copy, err)
	}
	if want := "svc-" + copy.Id + "-pr-7"; copy.ResourceName != want || copy.PrivateDomain != want+"."+env.Namespace+".svc.cluster.local" {
		t.Errorf("copy = %+v, want resource name %s", copy, want)
	}
	if want := "tc-preview-" + copy.Id[:8] + "-pr-7.tysonjenkins.dev"; copy.PublicDomain != want {
		t.Errorf("copy's domain = %s, want %s", copy.PublicDomain, want)
	}
	src.Image = "nginx:2"
	if again, err := s.EnsureServiceCopy(user, src, env.Id); err != nil || again.Id != copy.Id || again.Image != "nginx:2" {
		t.Errorf("second EnsureServiceCopy = %+v, %v; want the same row with the new image", again, err)
	}
	if edited, err := s.UpdateService(copy.Id, user, "web", "nginx:2", nil, 81, nil); err != nil || edited.PublicDomain != copy.PublicDomain {
		t.Errorf("edited copy = %+v, %v; want the same domain", edited, err)
	}

	db, err := s.CreateDatabase(user, p.Id, "", "main", "postgres", 5432, 1)
	if err != nil {
		t.Fatal(err)
	}
	dbCopy, err := s.EnsureDatabaseCopy(user, db, env.Id)
	if err != nil || dbCopy.Name != "main" || dbCopy.InternalDomain != "db-"+dbCopy.Id+"-pr-7-rw."+env.Namespace+".svc.cluster.local" {
		t.Errorf("EnsureDatabaseCopy = %+v, %v", dbCopy, err)
	}
	if list, err := s.GetServices(prod.Id); err != nil || len(list) != 1 || list[0].Id != src.Id {
		t.Errorf("production services = %v, %v", list, err)
	}
	if res, err := s.GetEnvironmentResources(env.Id); err != nil || len(res) != 2 {
		t.Errorf("preview resources = %v, %v", res, err)
	}
}

func TestIntegrationRepoLookups(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p := newProject(t, s, user)
	staging := newEnvironment(t, s, p, "staging")
	installation, repo := randInt64(t), randInt64(t)
	if err := s.CreateGithubConnection(user, installation); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteGithubConnectionByInstallationId(big.NewInt(installation).String()) })
	conn, err := s.GetGithubConnection(user)
	if err != nil {
		t.Fatal(err)
	}
	create := func(environmentId string) GithubServicesTable {
		t.Helper()
		g, err := s.CreateGithubService(user, p.Id, environmentId, "app", conn.Id, "me/app", repo, ".", "main", nil, 3000, true)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	inProd, inStaging := create(""), create(staging.Id)
	preview, err := s.EnsurePreviewEnvironment(p.Id, 7)
	if err != nil {
		t.Fatal(err)
	}
	inPreview, err := s.EnsureGithubServiceCopy(user, inProd, preview.Id)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(what string, got []GithubServicesTable, err error, want ...string) {
		t.Helper()
		ids := map[string]bool{}
		for _, g := range got {
			ids[g.Id] = true
		}
		ok := err == nil && len(ids) == len(want)
		for _, id := range want {
			ok = ok && ids[id]
		}
		if !ok {
			t.Errorf("%s = %v, %v; want %v", what, ids, err, want)
		}
	}
	got, err := s.GetPushServicesByRepoId(repo)
	expect("push services", got, err, inProd.Id, inStaging.Id)
	got, err = s.GetPreviewSourcesByRepoId(repo)
	expect("preview sources", got, err, inProd.Id)
	got, err = s.GetPreviewServicesByRepoPR(repo, 7)
	expect("preview services", got, err, inPreview.Id)
	if err := exec(s, `update projects set preview_base_environment_id = $2 where id = $1`, p.Id, staging.Id); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetPreviewSourcesByRepoId(repo)
	expect("preview sources from staging", got, err, inStaging.Id)
	if previews, err := s.GetPreviewsByRepoPR(repo, 7); err != nil || len(previews) != 1 || previews[0].Id != preview.Id {
		t.Errorf("previews of the pull request = %v, %v", previews, err)
	}
	if err := s.DeleteEnvironment(p.Id, staging.Id); err != nil {
		t.Fatal(err)
	}
	if base, err := s.GetPreviewBase(p.Id); err != nil || !base.IsProduction() {
		t.Errorf("preview base after deleting staging = %+v, %v; want production", base, err)
	}

	if err := s.SetGithubServiceCommit(inProd.Id, "abc"); err != nil {
		t.Fatal(err)
	}
	if g, err := s.GetGithubServiceById(inProd.Id); err != nil || g.CommitSHA != "abc" || inProd.CommitSHA != "" {
		t.Errorf("commit = %q, %v", g.CommitSHA, err)
	}
}

func TestIntegrationVisibility(t *testing.T) {
	s := testStore(t)
	user := "user_" + randSuffix(t)
	p := newProject(t, s, user)
	private, public := false, true

	domain := "cache-" + randSuffix(t)
	svc, err := s.CreateService(user, p.Id, "", "cache", "redis", &domain, 6379, false)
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

	preview, err := s.EnsurePreviewEnvironment(p.Id, 7)
	if err != nil {
		t.Fatal(err)
	}
	copy, err := s.EnsureServiceCopy(user, svc, preview.Id)
	if err != nil || copy.Public {
		t.Fatalf("copy of a private service = %+v, %v", copy, err)
	}
	if svc, err = s.UpdateService(svc.Id, user, "cache", "redis", &domain, 6379, &public); err != nil {
		t.Fatal(err)
	}
	if copy, err = s.EnsureServiceCopy(user, svc, preview.Id); err != nil || !copy.Public {
		t.Errorf("copy = %+v, %v; want the source's current visibility", copy, err)
	}
	if hidden, err := s.HidePreviewCopies("service", svc.EnvironmentId, svc.Name); err != nil || len(hidden) != 1 || hidden[0].Id != copy.Id || hidden[0].ResourceName != copy.ResourceName {
		t.Errorf("HidePreviewCopies = %+v, %v", hidden, err)
	}
	if src, err := s.GetServiceById(copy.Id); err != nil || src.Public {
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
	g, err := s.CreateGithubService(user, p.Id, "", "worker", conn.Id, "me/worker", randInt64(t), "/", "main", nil, 3000, false)
	if err != nil || g.Public {
		t.Fatalf("private github service = %+v, %v", g, err)
	}
	if ghCopy, err := s.EnsureGithubServiceCopy(user, g, preview.Id); err != nil || ghCopy.Public {
		t.Errorf("copy of a private github service = %+v, %v", ghCopy, err)
	}
	if g, err = s.UpdateGithubService(g.Id, user, "worker", nil, 3000, nil, nil); err != nil || g.Public {
		t.Errorf("update without a visibility = %+v, %v", g, err)
	}
	if g, err = s.UpdateGithubService(g.Id, user, "worker", nil, 3000, nil, &public); err != nil || !g.Public {
		t.Errorf("made public = %+v, %v", g, err)
	}
}

func TestIntegrationKindsShareServices(t *testing.T) {
	s := testStore(t)
	suffix := randSuffix(t)
	user := "user_" + suffix
	p := newProject(t, s, user)
	installation := randInt64(t)
	if err := s.CreateGithubConnection(user, installation); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteGithubConnectionByInstallationId(strconv.FormatInt(installation, 10)) })
	connection, err := s.GetGithubConnection(user)
	if err != nil {
		t.Fatal(err)
	}
	conn := connection.Id
	domain := "shared-" + suffix

	docker, err := s.CreateService(user, p.Id, "", "web", "nginx", &domain, 80, true)
	if err != nil {
		t.Fatal(err)
	}
	github, err := s.CreateGithubService(user, p.Id, "", "web", conn, "me/app", 1, "/", "main", nil, 3000, false)
	if err != nil {
		t.Fatalf("a GitHub service with a Docker service's name: %v", err)
	}
	database, err := s.CreateDatabase(user, p.Id, "", "web", "postgres", 5432, 3)
	if err != nil {
		t.Fatalf("a database with a Docker service's name: %v", err)
	}
	if database.ResourceName != "db-"+database.Id || !strings.HasPrefix(database.InternalDomain, "db-"+database.Id+"-rw.proj-") || database.StorageGB != 3 {
		t.Errorf("database = %+v", database)
	}
	if github.ResourceName != "svc-"+github.Id || github.Public || github.Port != 3000 {
		t.Errorf("GitHub service = %+v", github)
	}
	if _, err := s.CreateDatabase(user, p.Id, "", "web", "postgres", 5432, 1); err == nil {
		t.Error("two databases have the same name")
	}

	if _, err := s.CreateGithubService(user, p.Id, "", "other", conn, "me/app", 1, "/", "main", &domain, 3000, true); err == nil || !strings.Contains(err.Error(), "duplicate key") {
		t.Errorf("a GitHub service took a Docker service's hostname: %v", err)
	}
	if list, err := s.GetGithubServices(github.EnvironmentId); err != nil || len(list) != 1 {
		t.Errorf("GitHub services after a failed create = %+v, %v", list, err)
	}

	if _, err := s.GetService(github.Id, user); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a GitHub service is listed as a Docker service: %v", err)
	}
	if _, err := s.GetGithubService(database.Id, user); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a database is listed as a GitHub service: %v", err)
	}
	for _, id := range []string{github.Id, database.Id} {
		if _, err := s.CreateVolume(id, user, "/data", 1); err == nil {
			t.Error("attached a volume to something other than a Docker service")
		}
		if err := s.DeleteService(id, user); err == nil {
			t.Error("deleted something else as a Docker service")
		}
		if _, err := s.UpdateService(id, user, "x", "nginx", nil, 80, nil); err == nil {
			t.Error("edited something else as a Docker service")
		}
	}
	for name, err := range map[string]error{
		"service":        s.DeleteService(docker.Id, "someone else"),
		"GitHub service": s.DeleteGithubService(github.Id, "someone else"),
		"database":       s.DeleteDatabase(database.Id, "someone else"),
	} {
		if err == nil {
			t.Errorf("deleted another user's %s", name)
		}
	}

	if err := s.DeleteService(docker.Id, user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateGithubService(github.Id, user, "web", &domain, 3000, nil, nil); err != nil {
		t.Errorf("a deleted service still holds its hostname: %v", err)
	}
	if err := errors.Join(s.DeleteGithubService(github.Id, user), s.DeleteDatabase(database.Id, user)); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.db.QueryRow(ctx(), `
		select (select count(*) from docker_services where service_id = $1)
		     + (select count(*) from github_services where service_id = $2)
		     + (select count(*) from databases where service_id = $3)`,
		docker.Id, github.Id, database.Id).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left after deleting = %d, %v", left, err)
	}
}
