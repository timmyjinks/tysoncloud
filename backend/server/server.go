package server

import (
	"context"
	"fmt"
	"github.com/timmyjinks/tysoncloud/buildclaim"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/mux"
	"github.com/timmyjinks/tysoncloud/config"
	"github.com/timmyjinks/tysoncloud/deploy"
	gh "github.com/timmyjinks/tysoncloud/github"
	"github.com/timmyjinks/tysoncloud/store"
)

type Application struct {
	Config       config.Config
	Store        *store.Store
	Deploy       *deploy.DeployService
	Github       *gh.Service
	TaskRegistry *TaskRegistry

	clerkKeys clerkKeyCache
	proxies   tunnelCounter
	promoting sync.Map // project id to *sync.Mutex
	claims    buildclaim.Claims
	shells    tunnelCounter
	dial      func(ctx context.Context, network, addr string) (net.Conn, error)
	build     func(ctx context.Context, req gh.BuildRequest) (gh.Build, error)
}

func (app *Application) promotionLock(projectId string) *sync.Mutex {
	lock, _ := app.promoting.LoadOrStore(projectId, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

func Mount(app *Application) http.Handler {
	r := mux.NewRouter()
	app.registerRoutes(r)

	return r
}

func (app *Application) Start(mux http.Handler) error {
	server := &http.Server{
		Addr:              app.Config.Server.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       90 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	fmt.Printf("Server running on http://localhost%s\n", app.Config.Server.Addr)
	fmt.Printf("Server running on http://0.0.0.0%s\n", app.Config.Server.Addr)
	return server.ListenAndServe()
}
