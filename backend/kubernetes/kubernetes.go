package kubernetes

import (
	"net/http"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

type KubernetesService struct {
	ClusterIP     string
	clientset     kubernetes.Interface
	gatewayClient gatewayclient.Interface
	dynamicClient dynamic.Interface
	restConfig    *rest.Config
	metricsClient *http.Client

	registryURL        string
	registryPullConfig []byte
}

func NewKubernetesService(kubeconfigPath string, clusterIp string) (*KubernetesService, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	config.QPS = -1

	clientset := kubernetes.NewForConfigOrDie(config)
	gatewayClient := gatewayclient.NewForConfigOrDie(config)
	dynamicClient := dynamic.NewForConfigOrDie(config)

	svc := NewKubernetesServiceWithClients(clusterIp, clientset, gatewayClient, dynamicClient)
	svc.restConfig = config
	return svc, nil
}

func NewKubernetesServiceWithClients(clusterIp string, clientset kubernetes.Interface, gatewayClient gatewayclient.Interface, dynamicClient dynamic.Interface) *KubernetesService {
	return &KubernetesService{
		ClusterIP:     clusterIp,
		clientset:     clientset,
		gatewayClient: gatewayClient,
		dynamicClient: dynamicClient,
		metricsClient: metricsClient,
	}
}
