package server

import (
	"context"
	"net/http"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/store"
)

type ownedProjectKey struct{}

func ownedProject(ctx context.Context) (store.ProjectsTable, bool) {
	project, ok := ctx.Value(ownedProjectKey{}).(store.ProjectsTable)
	return project, ok
}

func (app *Application) RequireProjectOwner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		projectId := mux.Vars(r)["project_id"]
		if projectId == "" {
			writeError(w, http.StatusBadRequest, "A project ID is required.", nil)
			return
		}

		claims, ok := clerk.SessionClaimsFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
			return
		}

		project, err := app.Store.GetProject(projectId, claims.Subject)
		if err != nil {
			writeError(w, http.StatusNotFound, "We couldn't find that project.", err)
			return
		}

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ownedProjectKey{}, project)))
	})
}
