package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/store"
	"github.com/timmyjinks/tysoncloud/util"
)

const (
	promoteCreate    = "create"
	promoteUpdate    = "update"
	promoteUnchanged = "unchanged"
	// promoteBlocked items differ from production but can't be promoted. Reason
	// says why.
	promoteBlocked = "blocked"
	// promoteMissing items are only in production. A promotion never deletes.
	promoteMissing = "only_in_production"
)

type PromotionChange struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

type PromotionItem struct {
	// Key names the item in a PromotionRequest.
	Key     string            `json:"key"`
	Type    string            `json:"type"`
	Name    string            `json:"name"`
	Action  string            `json:"action"`
	Reason  string            `json:"reason,omitempty"`
	Changes []PromotionChange `json:"changes"`
	// MissingEnv are the variables that production's service doesn't have. Their
	// values are never copied to a service that exists.
	MissingEnv []string `json:"missing_env"`
	// Requires are the keys of new items that this new item's variables refer to.
	Requires []string `json:"requires"`
	// Status is the status of the service that would be promoted.
	Status string `json:"status,omitempty"`
}

type PromotionResponse struct {
	EnvironmentId string          `json:"environment_id"`
	Fingerprint   string          `json:"fingerprint"`
	Items         []PromotionItem `json:"items"`
}

type PromotionRequest struct {
	Fingerprint string   `json:"fingerprint"`
	Items       []string `json:"items"`
}

type PromotionStartedResponse struct {
	Items []string `json:"items"`
}

func promotionKey(resourceType, name string) string { return resourceType + ":" + name }

// promotionPlan pairs each resource with production's of the same type and name.
// The copy is empty if production doesn't have one yet.
type promotionPlan struct {
	PromotionResponse
	paired environmentCopy
}

func pairByName[T any](from, to []T, resource func(T) store.EnvironmentResource) (pairs []copyOf[T], onlyInTo []store.EnvironmentResource) {
	targets := map[string]T{}
	for _, target := range to {
		targets[resource(target).Name] = target
	}
	for _, source := range from {
		name := resource(source).Name
		pairs = append(pairs, copyOf[T]{source, targets[name]})
		delete(targets, name)
	}
	for _, target := range targets {
		onlyInTo = append(onlyInTo, resource(target))
	}
	return pairs, onlyInTo
}

func (app *Application) planPromotion(ctx context.Context, from, production store.EnvironmentsTable) (promotionPlan, error) {
	plan := promotionPlan{
		PromotionResponse: PromotionResponse{EnvironmentId: from.Id, Items: []PromotionItem{}},
		paired:            environmentCopy{from: from, to: production},
	}
	var left []store.EnvironmentResource
	var errs []error
	load := func(err error) { errs = append(errs, err) }

	sourceDatabases, err := app.Store.GetDatabases(from.Id)
	load(err)
	databases, err := app.Store.GetDatabases(production.Id)
	load(err)
	sourceServices, err := app.Store.GetServices(from.Id)
	load(err)
	services, err := app.Store.GetServices(production.Id)
	load(err)
	sourceGithub, err := app.Store.GetGithubServices(from.Id)
	load(err)
	github, err := app.Store.GetGithubServices(production.Id)
	load(err)
	if err := errors.Join(errs...); err != nil {
		return plan, err
	}
	var only []store.EnvironmentResource
	plan.paired.databases, only = pairByName(sourceDatabases, databases, store.DatabasesTable.Resource)
	left = append(left, only...)
	plan.paired.services, only = pairByName(sourceServices, services, store.ServicesTable.Resource)
	left = append(left, only...)
	plan.paired.github, only = pairByName(sourceGithub, github, store.GithubServicesTable.Resource)
	left = append(left, only...)

	// What identifies each resource that production doesn't have yet.
	newResources := map[string][]string{}
	add := func(item PromotionItem, source store.EnvironmentResource) {
		item.Key, item.Type, item.Name, item.Status = promotionKey(source.Type, source.Name), source.Type, source.Name, source.Status
		plan.Items = append(plan.Items, item)
	}
	for _, db := range plan.paired.databases {
		item := PromotionItem{Action: promoteUnchanged}
		if db.copy.Id == "" {
			item.Action = promoteCreate
			password, err := app.databasePassword(ctx, db.source)
			if err != nil {
				return plan, err
			}
			newResources[promotionKey("database", db.source.Name)] = []string{db.source.ResourceName, password}
		} else if db.copy.Engine != db.source.Engine {
			item.Action = promoteBlocked
			item.Reason = "Production has a different database with this name: it uses another engine. Rename one of them to promote this."
			item.Changes = change(nil, "engine", db.copy.Engine, db.source.Engine)
			password, err := app.databasePassword(ctx, db.source)
			if err != nil {
				return plan, err
			}
			newResources[promotionKey("database", db.source.Name)] = []string{db.source.ResourceName, password}
		}
		add(item, db.source.Resource())
	}
	for _, s := range plan.paired.services {
		add(serviceItem(s), s.source.Resource())
		if s.copy.Id == "" {
			newResources[promotionKey("service", s.source.Name)] = []string{s.source.ResourceName, s.source.PublicDomain}
		}
	}
	for _, g := range plan.paired.github {
		add(githubItem(g), g.source.Resource())
		if g.copy.Id == "" {
			newResources[promotionKey("github_service", g.source.Name)] = []string{g.source.ResourceName, g.source.PublicDomain}
		}
	}

	// The variables of new services are copied, so changing them has to change the
	// fingerprint too.
	hash := sha256.New()
	variables := map[string][2]store.EnvironmentResource{}
	for _, s := range plan.paired.services {
		variables[promotionKey("service", s.source.Name)] = [2]store.EnvironmentResource{s.source.Resource(), s.copy.Resource()}
	}
	for _, g := range plan.paired.github {
		variables[promotionKey("github_service", g.source.Name)] = [2]store.EnvironmentResource{g.source.Resource(), g.copy.Resource()}
	}
	for i := range plan.Items {
		item := &plan.Items[i]
		pair, ok := variables[item.Key]
		if !ok {
			continue
		}
		source, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: pair[0].Namespace, Name: pair[0].ResourceName})
		if err != nil {
			return plan, err
		}
		if pair[1].Id == "" {
			item.Requires = requiredItems(item.Key, source, newResources)
			for _, key := range slices.Sorted(maps.Keys(source)) {
				fmt.Fprintf(hash, "%s %q=%q\n", item.Key, key, source[key])
			}
			continue
		}
		current, err := app.Deploy.GetServiceEnv(ctx, deploy.Service{Namespace: pair[1].Namespace, Name: pair[1].ResourceName})
		if err != nil {
			return plan, err
		}
		for _, key := range slices.Sorted(maps.Keys(source)) {
			if _, ok := current[key]; !ok && key != util.PreviewURLKey {
				item.MissingEnv = append(item.MissingEnv, key)
			}
		}
	}

	for _, res := range left {
		plan.Items = append(plan.Items, PromotionItem{Key: promotionKey(res.Type, res.Name), Type: res.Type, Name: res.Name, Action: promoteMissing, Status: res.Status})
	}
	order := map[string]int{"service": 0, "github_service": 1, "database": 2}
	slices.SortFunc(plan.Items, func(a, b PromotionItem) int {
		if a.Type != b.Type {
			return order[a.Type] - order[b.Type]
		}
		return strings.Compare(a.Name, b.Name)
	})
	for i := range plan.Items {
		item := &plan.Items[i]
		item.Changes = append([]PromotionChange{}, item.Changes...)
		item.MissingEnv = append([]string{}, item.MissingEnv...)
		item.Requires = append([]string{}, item.Requires...)
		// A rollout that finishes during the review isn't a reason to start over.
		reviewed := *item
		reviewed.Status = ""
		if err := json.NewEncoder(hash).Encode(reviewed); err != nil {
			return plan, err
		}
	}
	plan.Fingerprint = hex.EncodeToString(hash.Sum(nil))
	return plan, nil
}

func requiredItems(self string, env map[string]string, newResources map[string][]string) []string {
	var required []string
	for _, key := range slices.Sorted(maps.Keys(newResources)) {
		uses := func(value string) bool {
			return slices.ContainsFunc(newResources[key], func(id string) bool { return id != "" && strings.Contains(value, id) })
		}
		if key != self && slices.ContainsFunc(slices.Collect(maps.Values(env)), uses) {
			required = append(required, key)
		}
	}
	return required
}

func change(changes []PromotionChange, field, from, to string) []PromotionChange {
	if from == to {
		return changes
	}
	return append(changes, PromotionChange{field, from, to})
}

func portText(port int32) string {
	if port == 0 {
		return ""
	}
	return strconv.Itoa(int(port))
}

func serviceItem(s copyOf[store.ServicesTable]) PromotionItem {
	item := PromotionItem{Action: promoteUpdate}
	item.Changes = change(item.Changes, "image", s.copy.Image, s.source.Image)
	item.Changes = change(item.Changes, "port", portText(s.copy.Port), portText(s.source.Port))
	switch {
	case s.copy.Id == "":
		item.Action = promoteCreate
	case len(item.Changes) == 0:
		item.Action = promoteUnchanged
	}
	return item
}

func githubItem(g copyOf[store.GithubServicesTable]) PromotionItem {
	item := PromotionItem{Action: promoteUpdate}
	if g.copy.Id == "" {
		item.Action = promoteCreate
		item.Changes = change(item.Changes, "repository", "", g.source.RepoName)
		item.Changes = change(item.Changes, "branch", "", g.source.Branch)
	} else if g.copy.RepoId != g.source.RepoId || rootDir(g.copy) != rootDir(g.source) {
		return PromotionItem{
			Action:  promoteBlocked,
			Reason:  "Production has a different service with this name: it uses another repository or root directory. Rename one of them to promote this.",
			Changes: change(change(nil, "repository", g.copy.RepoName, g.source.RepoName), "root directory", rootDir(g.copy), rootDir(g.source)),
		}
	}
	item.Changes = change(item.Changes, "commit", g.copy.CommitSHA, g.source.CommitSHA)
	item.Changes = change(item.Changes, "port", portText(g.copy.Port), portText(g.source.Port))
	switch {
	case g.source.CommitSHA == "":
		item.Action = promoteBlocked
		item.Reason = "We don't know which commit this runs. Redeploy it in this environment first."
	case g.source.GithubConnectionId == "" || g.copy.Id != "" && g.copy.GithubConnectionId == "":
		item.Action = promoteBlocked
		item.Reason = "This service lost its GitHub connection. Reconnect GitHub, then try again."
	case len(item.Changes) == 0:
		item.Action = promoteUnchanged
	}
	return item
}

func rootDir(g store.GithubServicesTable) string {
	if dir, err := util.SanitizeRootDir(g.RootDir); err == nil {
		return dir
	}
	return g.RootDir
}

// promotable finds the environment in the request and production. It writes the
// error and returns false if that environment can't be promoted.
func (app *Application) promotable(w http.ResponseWriter, r *http.Request) (from, production store.EnvironmentsTable, ok bool) {
	projectId := mux.Vars(r)["project_id"]
	if from, ok = app.environmentOrProduction(w, projectId, mux.Vars(r)["environment_id"]); !ok {
		return from, production, false
	}
	if from.IsProduction() {
		writeError(w, http.StatusBadRequest, "This is production already.", nil)
		return from, production, false
	}
	if from.IsPreview() {
		writeError(w, http.StatusBadRequest, "Previews can't be promoted. Merge the pull request instead.", nil)
		return from, production, false
	}
	production, ok = app.environmentOrProduction(w, projectId, "")
	return from, production, ok
}

func (app *Application) GetPromotion(w http.ResponseWriter, r *http.Request) {
	from, production, ok := app.promotable(w, r)
	if !ok {
		return
	}
	plan, err := app.planPromotion(r.Context(), from, production)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't compare the environment with production.", err)
		return
	}
	writeJSON(w, http.StatusOK, plan.PromotionResponse)
}

// Promote copies the chosen items to production. It answers once production's
// rows are changed, and the deploys report through each service's status.
func (app *Application) Promote(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	userId := claims.Subject
	var req PromotionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "That promotion request wasn't valid.", err)
		return
	}
	from, production, ok := app.promotable(w, r)
	if !ok {
		return
	}

	// Two promotions at once would both see the same fingerprint.
	lock := app.promotionLock(production.ProjectId)
	lock.Lock()
	defer lock.Unlock()

	plan, err := app.planPromotion(r.Context(), from, production)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't compare the environment with production.", err)
		return
	}
	if req.Fingerprint != plan.Fingerprint {
		writeError(w, http.StatusConflict, "Something changed since you reviewed this. Please review the changes again.", nil)
		return
	}
	chosen, status, problem := choosePromotionItems(plan, req.Items)
	if problem != "" {
		writeError(w, status, problem, nil)
		return
	}

	var installationId int64
	for _, g := range plan.paired.github {
		if !chosen[promotionKey("github_service", g.source.Name)] {
			continue
		}
		if g.copy.Status == "building" || g.copy.Status == "deploying" {
			writeError(w, http.StatusConflict, fmt.Sprintf("%q is already deploying to production. Please wait for it to finish.", g.source.Name), nil)
			return
		}
		if installationId == 0 {
			connection, err := app.Store.GetGithubConnection(userId)
			if err != nil {
				writeError(w, http.StatusNotFound, "No GitHub connection found. Please install the GitHub App first.", err)
				return
			}
			installationId = connection.InstallationId
		}
	}

	created, err := app.promoteRows(userId, &plan, chosen)
	if err != nil {
		for _, res := range created {
			if err := app.deleteResource(context.WithoutCancel(r.Context()), userId, res); err != nil {
				slog.Error("promotion: failed to undo", "type", res.Type, "id", res.Id, "err", err)
			}
		}
		writeError(w, http.StatusInternalServerError, "Couldn't start the promotion, so production wasn't changed.", err)
		return
	}
	isNew := map[string]bool{}
	for _, res := range created {
		isNew[res.Id] = true
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		app.deployPromotion(ctx, userId, plan.paired, chosen, isNew, installationId)
	}()

	slog.Info("promotion started", "project_id", production.ProjectId, "environment_id", from.Id, "items", req.Items)
	writeJSON(w, http.StatusAccepted, PromotionStartedResponse{Items: slices.Sorted(maps.Keys(chosen))})
}

// choosePromotionItems returns the chosen keys, or an HTTP status and message if
// they can't be promoted together.
func choosePromotionItems(plan promotionPlan, keys []string) (map[string]bool, int, string) {
	if len(keys) == 0 {
		return nil, http.StatusBadRequest, "Choose at least one item to promote."
	}
	items := map[string]PromotionItem{}
	for _, item := range plan.Items {
		items[item.Key] = item
	}
	chosen := map[string]bool{}
	for _, key := range keys {
		if item := items[key]; item.Action != promoteCreate && item.Action != promoteUpdate {
			if item.Reason != "" {
				return nil, http.StatusBadRequest, fmt.Sprintf("%q can't be promoted. %s", item.Name, item.Reason)
			}
			return nil, http.StatusBadRequest, "One of the chosen items has nothing to promote."
		}
		chosen[key] = true
	}
	for _, key := range keys {
		for _, required := range items[key].Requires {
			if !chosen[required] {
				return nil, http.StatusBadRequest, fmt.Sprintf("%q uses %q, which isn't in production yet. Promote them together.", items[key].Name, items[required].Name)
			}
		}
	}
	return chosen, 0, ""
}

// promoteRows creates what production doesn't have and fills it in in the plan.
// It returns what it created, also when it fails. Only after everything exists
// does it change services that are there already.
func (app *Application) promoteRows(userId string, plan *promotionPlan, chosen map[string]bool) ([]store.EnvironmentResource, error) {
	var created []store.EnvironmentResource
	production := plan.paired.to
	for i := range plan.paired.databases {
		db := &plan.paired.databases[i]
		if db.copy.Id != "" || !chosen[promotionKey("database", db.source.Name)] {
			continue
		}
		copy, err := app.Store.CreateDatabase(userId, production.ProjectId, production.Id, db.source.Name, db.source.Engine, db.source.Port, db.source.StorageGB)
		if err != nil {
			return created, err
		}
		db.copy = copy
		created = append(created, copy.Resource())
	}
	for i := range plan.paired.services {
		s := &plan.paired.services[i]
		if s.copy.Id != "" || !chosen[promotionKey("service", s.source.Name)] {
			continue
		}
		copy, err := app.Store.CreateService(userId, production.ProjectId, production.Id, s.source.Name, s.source.Image, nil, s.source.Port, s.source.Public)
		if err != nil {
			return created, err
		}
		s.copy = copy
		created = append(created, copy.Resource())
	}
	for i := range plan.paired.github {
		g := &plan.paired.github[i]
		if g.copy.Id != "" || !chosen[promotionKey("github_service", g.source.Name)] {
			continue
		}
		copy, err := app.Store.CreateGithubService(userId, production.ProjectId, production.Id, g.source.Name, g.source.GithubConnectionId, g.source.RepoName, g.source.RepoId, g.source.RootDir, g.source.Branch, nil, g.source.Port, g.source.Public)
		if err != nil {
			return created, err
		}
		g.copy = copy
		created = append(created, copy.Resource())
	}

	for i := range plan.paired.services {
		s := &plan.paired.services[i]
		if !chosen[promotionKey("service", s.source.Name)] || s.copy.Image == s.source.Image && s.copy.Port == s.source.Port {
			continue
		}
		copy, err := app.Store.PromoteService(s.copy.Id, s.source.Image, s.source.Port)
		if err != nil {
			slog.Error("promotion: service update failed", "service_id", s.copy.Id, "err", err)
			delete(chosen, promotionKey("service", s.source.Name))
			app.setResourceStatus("service", s.copy.Id, "failed")
			continue
		}
		s.copy = copy
	}
	for _, g := range plan.paired.github {
		if chosen[promotionKey("github_service", g.source.Name)] {
			app.setResourceStatus("github_service", g.copy.Id, "building")
		}
	}
	return created, nil
}

func (app *Application) deployPromotion(ctx context.Context, userId string, paired environmentCopy, chosen, isNew map[string]bool, installationId int64) {
	fail := func(res store.EnvironmentResource, err error) {
		slog.Error("promotion: deploy failed", "type", res.Type, "id", res.Id, "err", err)
		app.setResourceStatus(res.Type, res.Id, "failed")
	}

	// Services that exist keep their variables, so they don't have to wait.
	for _, s := range paired.services {
		if !chosen[promotionKey("service", s.source.Name)] || isNew[s.copy.Id] {
			continue
		}
		target := deploy.Service{Namespace: s.copy.Namespace, Name: s.copy.ResourceName, Hostname: s.copy.PublicDomain, Image: s.copy.Image, Port: s.copy.Port}
		env, err := app.Deploy.GetServiceEnv(ctx, target)
		if err != nil {
			fail(s.copy.Resource(), err)
			continue
		}
		target.Env = envBytes(env)
		if err := app.rollOutService(ctx, s.copy.Id, userId, target); err != nil {
			slog.Error("promotion: deploy failed", "type", "service", "id", s.copy.Id, "err", err)
		}
	}
	for _, g := range paired.github {
		if chosen[promotionKey("github_service", g.source.Name)] && !isNew[g.copy.Id] {
			go app.buildPromotedCommit(g, installationId, nil)
		}
	}
	if len(isNew) == 0 {
		return
	}

	created := environmentCopy{from: paired.from, to: paired.to}
	known := created
	for _, db := range paired.databases {
		if isNew[db.copy.Id] {
			created.databases = append(created.databases, db)
		}
		if db.copy.Id != "" {
			known.databases = append(known.databases, db)
		}
	}
	for _, s := range paired.services {
		if s.copy.Id != "" {
			known.services = append(known.services, s)
		}
	}
	for _, g := range paired.github {
		if g.copy.Id != "" {
			known.github = append(known.github, g)
		}
	}
	app.createCopiedDatabases(ctx, created)
	rewriter, err := app.envRewriter(ctx, known)
	for _, s := range paired.services {
		if !isNew[s.copy.Id] {
			continue
		}
		if err != nil {
			fail(s.copy.Resource(), err)
			continue
		}
		env, err := app.rewrittenEnv(ctx, s.source.Resource(), rewriter)
		if err == nil {
			err = app.deployNewService(ctx, userId, s.copy, env, s.source.Id)
		}
		if err != nil {
			fail(s.copy.Resource(), err)
		}
	}
	for _, g := range paired.github {
		if !isNew[g.copy.Id] {
			continue
		}
		if err != nil {
			fail(g.copy.Resource(), err)
			continue
		}
		env, err := app.rewrittenEnv(ctx, g.source.Resource(), rewriter)
		if err != nil {
			fail(g.copy.Resource(), err)
			continue
		}
		go app.buildPromotedCommit(g, installationId, env)
	}
}

// buildPromotedCommit builds the source's commit again for production, because
// variables are used at build time. A nil env is production's current one.
func (app *Application) buildPromotedCommit(g copyOf[store.GithubServicesTable], installationId int64, env map[string][]byte) {
	ctx, cancel := context.WithTimeout(context.Background(), buildTimeout)
	defer cancel()
	_ = app.deployGithubService(ctx, g.copy, githubBuild{
		InstallationId: installationId,
		Commit:         g.source.CommitSHA,
		CommitRequired: true,
		// Nodes cache images by tag, and this commit may have been built before
		// with other variables.
		Tag:  fmt.Sprintf("%s-%d", util.ShortSHA(g.source.CommitSHA), time.Now().Unix()),
		Port: g.source.Port,
		Env:  env,
	})
}
