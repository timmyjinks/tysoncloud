package kubernetes

import (
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	gatewayclient "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

type KubernetesService struct {
	ClusterIP            string
	Instance             string
	TenantServiceAccount string
	clientset            kubernetes.Interface
	gatewayClient        gatewayclient.Interface
	dynamicClient        dynamic.Interface
}

func NewKubernetesService(kubeconfigPath string, clusterIp string, instance string, tenantServiceAccount string) (*KubernetesService, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}

	clientset := kubernetes.NewForConfigOrDie(config)
	gatewayClient := gatewayclient.NewForConfigOrDie(config)
	dynamicClient := dynamic.NewForConfigOrDie(config)

	return NewKubernetesServiceWithClients(clusterIp, instance, tenantServiceAccount, clientset, gatewayClient, dynamicClient), nil
}

func NewKubernetesServiceWithClients(clusterIp string, instance string, tenantServiceAccount string, clientset kubernetes.Interface, gatewayClient gatewayclient.Interface, dynamicClient dynamic.Interface) *KubernetesService {
	return &KubernetesService{
		ClusterIP:            clusterIp,
		Instance:             instance,
		TenantServiceAccount: tenantServiceAccount,
		clientset:            clientset,
		gatewayClient:        gatewayClient,
		dynamicClient:        dynamicClient,
	}
}
