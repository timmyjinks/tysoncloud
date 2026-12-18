package store

import (
	"time"
)

type PreviewEnvironment struct {
	Id        string    `json:"id,omitempty" db:"id"`
	ProjectId string    `json:"project_id" db:"project_id"`
	Name      string    `json:"name" db:"name"`
	CommentID int64     `json:"comment_id,omitempty" db:"comment_id"`
	Pr        int       `json:"pr,omitempty" db:"pr"`
	Namespace string    `json:"namespace" db:"namespace"`
	CreatedAt time.Time `json:"created_at,omitempty" db:"created_at"`
}

const previewEnvironmentColumns = "e.id, e.project_id, e.name, coalesce(e.comment_id, 0) as comment_id, e.pr, e.namespace, e.created_at"

func nullableInt(v int) interface{} {
	if v == 0 {
		return nil
	}
	return v
}

func nullableInt64(v int64) interface{} {
	if v == 0 {
		return nil
	}
	return v
}

func (s *Store) GetPreviewEnvironmentsByProject(projectId string) ([]PreviewEnvironment, error) {
	return queryAll[PreviewEnvironment](s, `
		select `+previewEnvironmentColumns+` from preview_environments e
		where e.project_id = $1
		order by e.created_at desc`,
		projectId)
}

func (s *Store) GetPreviewEnvironmentByID(id string) (PreviewEnvironment, error) {
	return queryOne[PreviewEnvironment](s, `select `+previewEnvironmentColumns+` from preview_environments e where e.id = $1`, id)
}

func (s *Store) GetPreviewEnvironmentByNamespace(namespace string) (PreviewEnvironment, error) {
	return queryOne[PreviewEnvironment](s, `select `+previewEnvironmentColumns+` from preview_environments e where e.namespace = $1`, namespace)
}

func (s *Store) GetPreviewEnvironmentByProjectPR(projectId string, prNumber int) (PreviewEnvironment, error) {
	return queryOne[PreviewEnvironment](s, `
		select `+previewEnvironmentColumns+` from preview_environments e
		where e.project_id = $1 and e.pr = $2`,
		projectId, prNumber)
}

func (s *Store) EnsurePreviewEnvironment(projectId, name string, prNumber int, namespace string, commentID int64) (PreviewEnvironment, error) {
	existing, err := queryOne[PreviewEnvironment](s, `
		select `+previewEnvironmentColumns+` from preview_environments e
		where e.project_id = $1 and e.name = $2`,
		projectId, name)
	if err == nil && existing.Id != "" {
		return existing, nil
	}
	out, err := queryOne[PreviewEnvironment](s, `
		insert into preview_environments as e (project_id, name, comment_id, pr, namespace)
		values ($1, $2, $3, $4, $5)
		returning `+previewEnvironmentColumns,
		projectId, name, nullableInt64(commentID), nullableInt(prNumber), namespace)
	if err != nil {
		if adopted, aerr := s.GetPreviewEnvironmentByNamespace(namespace); aerr == nil && adopted.Id != "" {
			return adopted, nil
		}
		return PreviewEnvironment{}, err
	}
	return out, nil
}

func (s *Store) DeletePreviewEnvironment(id string) error {
	return exec(s, `delete from preview_environments where id = $1`, id)
}

func (s *Store) GetPreviewEnvironmentsForProject(projectId string) ([]PreviewEnvironment, []PreviewEnvironmentService, error) {
	owned, err := s.GetPreviewEnvironmentsByProject(projectId)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for _, e := range owned {
		seen[e.Id] = true
	}
	envs := append([]PreviewEnvironment{}, owned...)
	var membership []PreviewEnvironmentService
	collect := func(ids []string) {
		for _, id := range ids {
			views, err := s.GetPreviewEnvironmentViewsBySource(id)
			if err != nil {
				continue
			}
			for _, v := range views {
				membership = append(membership, v.Service)
				if !seen[v.Environment.Id] {
					seen[v.Environment.Id] = true
					envs = append(envs, v.Environment)
				}
			}
		}
	}
	githubSources, err := s.GetGithubServicesByProjectId(projectId)
	if err != nil {
		return envs, membership, nil
	}
	githubIDs := make([]string, 0, len(githubSources))
	for _, svc := range githubSources {
		githubIDs = append(githubIDs, svc.Id)
	}
	collect(githubIDs)
	plainSources, err := s.GetServicesByProjectId(projectId)
	if err == nil {
		plainIDs := make([]string, 0, len(plainSources))
		for _, svc := range plainSources {
			plainIDs = append(plainIDs, svc.Id)
		}
		collect(plainIDs)
	}
	dbSources, err := s.GetDatabasesByProjectId(projectId)
	if err == nil {
		dbIDs := make([]string, 0, len(dbSources))
		for _, db := range dbSources {
			dbIDs = append(dbIDs, db.Id)
		}
		collect(dbIDs)
	}
	return envs, membership, nil
}

func (s *Store) GetPreviewCommentID(projectId string, prNumber int) int64 {
	env, err := s.GetPreviewEnvironmentByProjectPR(projectId, prNumber)
	if err != nil {
		return 0
	}
	return env.CommentID
}

func (s *Store) SetPreviewCommentID(projectId string, prNumber int, commentID int64) {
	env, err := s.GetPreviewEnvironmentByProjectPR(projectId, prNumber)
	if err != nil || env.Id == "" {
		return
	}
	_ = exec(s, `update preview_environments set comment_id = $2 where id = $1`, env.Id, commentID)
}

func (s *Store) GetPreviewCommentIDByRepoPR(repoId int64, prNumber int) int64 {
	views, err := s.GetPreviewEnvironmentViewsByRepoPR(repoId, prNumber)
	if err != nil {
		return 0
	}
	for _, v := range views {
		if v.Environment.CommentID != 0 {
			return v.Environment.CommentID
		}
	}
	return 0
}

func (s *Store) SetPreviewCommentIDByRepoPR(repoId int64, prNumber int, commentID int64) {
	views, err := s.GetPreviewEnvironmentViewsByRepoPR(repoId, prNumber)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, v := range views {
		if v.Environment.Id == "" || seen[v.Environment.Id] || v.Environment.CommentID == commentID {
			continue
		}
		seen[v.Environment.Id] = true
		_ = exec(s, `update preview_environments set comment_id = $2 where id = $1`, v.Environment.Id, commentID)
	}
}
