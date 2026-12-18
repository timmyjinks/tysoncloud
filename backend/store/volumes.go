package store

import (
	"time"
)

type VolumesTable struct {
	Id        string    `json:"id" db:"id"`
	ServiceId string    `json:"service_id" db:"service_id"`
	StorageGB int32     `json:"storage_gb" db:"storage_gb"`
	MountPath string    `json:"mount_path" db:"mount_path"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

const volumeColumns = "v.id, v.service_id, v.storage_gb, v.mount_path, v.created_at"

func (s *Store) GetVolume(serviceId string) (VolumesTable, error) {
	return queryOne[VolumesTable](s, `select `+volumeColumns+` from volumes v where v.service_id = $1`, serviceId)
}

func (s *Store) CreateVolume(serviceId, userId, mountPath string, storageGB int32) (VolumesTable, error) {
	res, err := queryOne[VolumesTable](s, `
		select `+volumeColumns+` from create_volume(
			p_service_id => $1, p_user_id => $2, p_mount_path => $3, p_storage_gb => $4
		) v`,
		serviceId, userId, mountPath, storageGB)
	if err != nil {
		return VolumesTable{}, rpcError("create_volume", err)
	}
	return res, nil
}

func (s *Store) DeleteVolume(serviceId, userId string) error {
	if err := exec(s, `select delete_volume(p_service_id => $1, p_user_id => $2)`, serviceId, userId); err != nil {
		return rpcError("delete_volume", err)
	}
	return nil
}
