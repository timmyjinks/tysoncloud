package store

import "time"

type ServicesTable struct {
	Id            string    `json:"id" db:"id"`
	ProjectId     string    `json:"project_id" db:"project_id"`
	EnvironmentId string    `json:"environment_id" db:"environment_id"`
	Namespace     string    `json:"namespace" db:"namespace"`
	Name          string    `json:"name" db:"name"`
	ResourceName  string    `json:"resource_name" db:"kubernetes_name"`
	Status        string    `json:"status" db:"status"`
	URL           string    `json:"url" db:"-"`
	PublicDomain  string    `json:"public_domain" db:"public_domain"`
	PrivateDomain string    `json:"private_domain" db:"private_domain"`
	Public        bool      `json:"public" db:"is_public"`
	Port          int32     `json:"port" db:"port"`
	Image         string    `json:"image" db:"image"`
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
}

const serviceColumns = "s.id, (select project_id from environments where id = s.environment_id) as project_id, s.environment_id, s.namespace, s.name, s.kubernetes_name, s.status, s.public_domain, s.private_domain, s.is_public, s.port, s.image, s.created_at"

func (s *Store) GetService(id, userId string) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `
		select `+serviceColumns+` from services s
		join environments e on e.id = s.environment_id
		join projects p on p.id = e.project_id
		where s.id = $1 and p.user_id = $2`,
		id, userId)
}

func (s *Store) GetServiceById(id string) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `select `+serviceColumns+` from services s where s.id = $1`, id)
}

func (s *Store) GetServices(environmentId string) ([]ServicesTable, error) {
	return queryAll[ServicesTable](s, `
		select `+serviceColumns+` from services s
		where s.environment_id = $1
		order by s.created_at desc`,
		environmentId)
}

func (s *Store) GetProjectServices(projectId, environment string) ([]ServicesTable, error) {
	return queryAll[ServicesTable](s, `
		select `+serviceColumns+` from services s
		join environments e on e.id = s.environment_id
		where e.project_id = $1 and ($2 = '' or e.name = $2 or e.id::text = $2)
		order by s.created_at desc`,
		projectId, environment)
}

func (s *Store) GetUserServices(userId, environment string) ([]ServicesTable, error) {
	return queryAll[ServicesTable](s, `
		select `+serviceColumns+` from services s
		join environments e on e.id = s.environment_id
		join projects p on p.id = e.project_id
		where p.user_id = $1 and ($2 = '' or e.name = $2 or e.id::text = $2)
		order by s.created_at desc`,
		userId, environment)
}

// CreateService creates it in production when environmentId is empty.
func (s *Store) CreateService(userId, projectId, environmentId, name, image string, domain *string, port int32, public bool) (ServicesTable, error) {
	serviceId, err := s.writeService("services", &public, `
		select id from create_service(
			p_project_id => $1, p_user_id => $2, p_name => $3, p_image => $4, p_port => $5, p_domain => $6,
			p_environment_id => $7
		)`,
		projectId, userId, name, image, port, domain, nullable(environmentId))
	if err != nil {
		return ServicesTable{}, rpcError("create_service", err)
	}
	return s.GetServiceById(serviceId)
}

// UpdateService keeps the current visibility when public is nil.
func (s *Store) UpdateService(id, userId, name, image string, domain *string, port int32, public *bool) (ServicesTable, error) {
	serviceId, err := s.writeService("services", public, `
		select id from update_service(
			p_id => $1, p_user_id => $2, p_name => $3, p_image => $4, p_port => $5, p_domain => $6
		)`,
		id, userId, name, image, port, domain)
	if err != nil {
		return ServicesTable{}, rpcError("update_service", err)
	}
	return s.GetServiceById(serviceId)
}

func (s *Store) UpdateServiceStatus(id, userId, status string) (ServicesTable, error) {
	res, err := queryOne[ServicesTable](s, `
		select `+serviceColumns+` from update_service_status(p_id => $1, p_user_id => $2, p_status => $3) s`,
		id, userId, status)
	if err != nil {
		return ServicesTable{}, rpcError("update_service_status", err)
	}
	return res, nil
}

func (s *Store) DeleteService(id, userId string) error {
	if err := exec(s, `select delete_service(p_id => $1, p_user_id => $2)`, id, userId); err != nil {
		return rpcError("delete_service", err)
	}
	return nil
}

func (s *Store) UpdateServiceStatusById(id, status string) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `update services s set status = $2 where s.id = $1 returning `+serviceColumns, id, status)
}

// PromoteService changes only what a promotion does, unlike UpdateService, which
// also sets the domain.
func (s *Store) PromoteService(id, image string, port int32) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `update services s set image = $2, port = $3 where s.id = $1 returning `+serviceColumns, id, image, port)
}

func (s *Store) UpdateServicePortById(id string, port int32) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `update services s set port = $2 where s.id = $1 returning `+serviceColumns, id, port)
}
