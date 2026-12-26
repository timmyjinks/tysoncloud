package kubernetes

type Resource struct {
	Namespace string
	Name      string
	Hostname  string
	Env       map[string][]byte
	Image     string
	Port      int32
	Engine    string
	StorageGB int32
	MountPath string
	// ImagePulled is set once StartPull has put the image on the pod's node.
	ImagePulled bool
}
