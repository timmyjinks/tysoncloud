package store

import (
	"strconv"
	"time"
)

type GithubConnectionsTable struct {
	Id             string    `json:"id,omitempty" db:"id"`
	UserId         string    `json:"user_id" db:"user_id"`
	InstallationId int64     `json:"installation_id" db:"installation_id"`
	CreatedAt      time.Time `json:"created_at,omitempty" db:"created_at"`
}

const githubConnectionColumns = "id, user_id, installation_id, created_at"

func (s *Store) GetGithubConnection(userId string) (GithubConnectionsTable, error) {
	return queryOne[GithubConnectionsTable](s, `select `+githubConnectionColumns+` from github_connections where user_id = $1`, userId)
}

func (s *Store) GetGithubConnectionByInstallationId(installationId string) (GithubConnectionsTable, error) {
	id, err := strconv.ParseInt(installationId, 10, 64)
	if err != nil {
		return GithubConnectionsTable{}, err
	}
	return queryOne[GithubConnectionsTable](s, `select `+githubConnectionColumns+` from github_connections where installation_id = $1`, id)
}

func (s *Store) CreateGithubConnection(userId string, installationId int64) error {
	return exec(s, `insert into github_connections (user_id, installation_id) values ($1, $2)`, userId, installationId)
}

func (s *Store) DeleteGithubConnection(id, userId string) error {
	return exec(s, `delete from github_connections where id = $1 and user_id = $2`, id, userId)
}

func (s *Store) DeleteGithubConnectionByInstallationId(installationId string) error {
	id, err := strconv.ParseInt(installationId, 10, 64)
	if err != nil {
		return err
	}
	return exec(s, `delete from github_connections where installation_id = $1`, id)
}
