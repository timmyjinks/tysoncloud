package store

import (
	"time"

	"github.com/timmyjinks/tysoncloud/util"
)

type ServicesTable struct {
	Id            string    `json:"id" db:"id"`
	ProjectId     string    `json:"project_id" db:"project_id"`
	Name          string    `json:"name" db:"name"`
	ResourceName  string    `json:"resource_name" db:"resource_name"`
	Status        string    `json:"status" db:"status"`
	URL           string    `json:"url" db:"-"`
	PublicDomain  string    `json:"public_domain" db:"public_domain"`
	PrivateDomain string    `json:"private_domain" db:"private_domain"`
	Public        bool      `json:"public" db:"is_public"`
	Port          int32     `json:"port" db:"port"`
	Image         string    `json:"image" db:"image"`
	Production    *bool     `json:"production,omitempty" db:"-"`
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
}

const serviceColumns = "s.id, s.project_id, s.name, s.resource_name, s.status, s.public_domain, s.private_domain, s.is_public, s.port, s.image, s.created_at"

func IsProductionRow(p *bool) bool {
	return p == nil || *p
}

func (s *Store) GetService(id, userId string) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `
		select `+serviceColumns+` from services s
		join projects p on p.id = s.project_id
		where s.id = $1 and p.user_id = $2`,
		id, userId)
}

func (s *Store) GetServiceById(id string) (ServicesTable, error) {
	return queryOne[ServicesTable](s, `select `+serviceColumns+` from services s where s.id = $1`, id)
}

func (s *Store) GetServices(projectId, userId string) ([]ServicesTable, error) {
	return queryAll[ServicesTable](s, `
		select `+serviceColumns+` from services s
		join projects p on p.id = s.project_id
		where s.project_id = $1 and p.user_id = $2
		order by s.created_at desc`,
		projectId, userId)
}

func (s *Store) GetServicesByProjectId(projectId string) ([]ServicesTable, error) {
	return queryAll[ServicesTable](s, `
		select `+serviceColumns+` from services s
		where s.project_id = $1
		order by s.created_at desc`,
		projectId)
}

func (s *Store) GetProductionServicesByProjectId(projectId string) ([]ServicesTable, error) {
	all, err := s.GetServicesByProjectId(projectId)
	if err != nil {
		return nil, err
	}
	out := make([]ServicesTable, 0, len(all))
	for _, svc := range all {
		if IsProductionRow(svc.Production) {
			out = append(out, svc)
		}
	}
	return out, nil
}

func (s *Store) CreateService(userId, projectId, name, image string, domain *string, port int32, public bool) (ServicesTable, error) {
	serviceId, err := s.writeService("services", &public, `
		select id from create_service(
			p_project_id => $1, p_user_id => $2, p_name => $3, p_image => $4, p_port => $5, p_domain => $6
		)`,
		projectId, userId, name, image, port, domain)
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

func (s *Store) GetProductionServices(projectId, userId string) ([]ServicesTable, error) {
	services, err := s.GetServices(projectId, userId)
	if err != nil {
		return nil, err
	}
	copies, err := s.GetPreviewCopyIDs(projectId)
	if err != nil {
		return services, nil
	}
	return util.FilterPreviewCopies(services, func(v ServicesTable) string { return v.Id }, copies), nil
}
