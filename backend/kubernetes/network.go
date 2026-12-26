package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net/netip"

	"github.com/timmyjinks/tysoncloud/util"
	corev1 "k8s.io/api/core/v1"

	netv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	appmetav1 "k8s.io/client-go/applyconfigurations/meta/v1"
	v1 "k8s.io/client-go/applyconfigurations/networking/v1"
)

var privateEgressExcept = []string{
	"169.254.0.0/16",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"100.64.0.0/10",
}

func (d *KubernetesService) CreateNetworkPolicy(ctx context.Context, namespace string) error {
	_, err := d.clientset.NetworkingV1().NetworkPolicies(namespace).Apply(ctx, &v1.NetworkPolicyApplyConfiguration{
		TypeMetaApplyConfiguration: appmetav1.TypeMetaApplyConfiguration{
			Kind:       util.StringPtr("NetworkPolicy"),
			APIVersion: util.StringPtr("networking.k8s.io/v1"),
		},
		ObjectMetaApplyConfiguration: &appmetav1.ObjectMetaApplyConfiguration{
			Name:      &namespace,
			Namespace: &namespace,
		},
		Spec: &v1.NetworkPolicySpecApplyConfiguration{
			PolicyTypes: []netv1.PolicyType{
				"Ingress",
				"Egress",
			},
			Ingress: []v1.NetworkPolicyIngressRuleApplyConfiguration{
				{
					From: []v1.NetworkPolicyPeerApplyConfiguration{
						{
							PodSelector: &appmetav1.LabelSelectorApplyConfiguration{},
						},
						{
							NamespaceSelector: &appmetav1.LabelSelectorApplyConfiguration{
								MatchLabels: map[string]string{
									"kubernetes.io/metadata.name": "tc-system",
								},
							},
						},
					},
				},
			},
			Egress: []v1.NetworkPolicyEgressRuleApplyConfiguration{
				{
					To: []v1.NetworkPolicyPeerApplyConfiguration{
						{

							PodSelector: &appmetav1.LabelSelectorApplyConfiguration{},
						},
					},
				},
				{
					To: []v1.NetworkPolicyPeerApplyConfiguration{
						{
							NamespaceSelector: &appmetav1.LabelSelectorApplyConfiguration{
								MatchLabels: map[string]string{
									"kubernetes.io/metadata.name": "kube-system",
								},
							},
						},
					},
					Ports: []v1.NetworkPolicyPortApplyConfiguration{
						{
							Protocol: (*corev1.Protocol)(util.StringPtr("UDP")),
							Port:     &intstr.IntOrString{IntVal: 53},
						},
						{
							Protocol: (*corev1.Protocol)(util.StringPtr("TCP")),
							Port:     &intstr.IntOrString{IntVal: 53},
						},
					},
				},
				{
					To: []v1.NetworkPolicyPeerApplyConfiguration{
						{
							IPBlock: &v1.IPBlockApplyConfiguration{
								CIDR:   util.StringPtr("0.0.0.0/0"),
								Except: privateEgressExcept,
							},
						},
					},
					Ports: []v1.NetworkPolicyPortApplyConfiguration{
						{
							Protocol: (*corev1.Protocol)(util.StringPtr("TCP")),
							Port:     &intstr.IntOrString{IntVal: 80},
						},
						{
							Protocol: (*corev1.Protocol)(util.StringPtr("TCP")),
							Port:     &intstr.IntOrString{IntVal: 443},
						},
					},
				},
			},
		},
	}, metav1.ApplyOptions{FieldManager: "tysoncloud"})
	if err != nil {
		return err
	}

	apiServerEgress, err := d.apiServerEgress(ctx)
	if err != nil {
		return fmt.Errorf("find the kubernetes API server for the database network policy: %w", err)
	}

	if _, err := d.clientset.NetworkingV1().NetworkPolicies(namespace).Apply(ctx, &v1.NetworkPolicyApplyConfiguration{
		TypeMetaApplyConfiguration: appmetav1.TypeMetaApplyConfiguration{
			Kind:       util.StringPtr("NetworkPolicy"),
			APIVersion: util.StringPtr("networking.k8s.io/v1"),
		},
		ObjectMetaApplyConfiguration: &appmetav1.ObjectMetaApplyConfiguration{
			Name:      util.StringPtr(namespace + "-database"),
			Namespace: &namespace,
		},
		Spec: &v1.NetworkPolicySpecApplyConfiguration{
			PolicyTypes: []netv1.PolicyType{
				"Egress",
			},
			PodSelector: &appmetav1.LabelSelectorApplyConfiguration{
				MatchLabels: map[string]string{
					"app.kubernetes.io/component": "database",
				},
			},
			Egress: apiServerEgress,
		},
	}, metav1.ApplyOptions{FieldManager: "tysoncloud", Force: true}); err != nil {
		return err
	}
	return nil
}

func (d *KubernetesService) apiServerEgress(ctx context.Context) ([]v1.NetworkPolicyEgressRuleApplyConfiguration, error) {
	if d.ClusterIP != "" {
		rule, err := tcpEgressRule([]string{d.ClusterIP}, []int32{6443})
		if err != nil {
			return nil, fmt.Errorf("CLUSTER_IP: %w", err)
		}
		return []v1.NetworkPolicyEgressRuleApplyConfiguration{rule}, nil
	}

	slice, err := d.clientset.DiscoveryV1().EndpointSlices("default").Get(ctx, "kubernetes", metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	var addresses []string
	for _, endpoint := range slice.Endpoints {
		if endpoint.Conditions.Ready == nil || *endpoint.Conditions.Ready {
			addresses = append(addresses, endpoint.Addresses...)
		}
	}
	var ports []int32
	for _, port := range slice.Ports {
		if port.Port != nil && (port.Protocol == nil || *port.Protocol == corev1.ProtocolTCP) {
			ports = append(ports, *port.Port)
		}
	}
	if len(addresses) == 0 || len(ports) == 0 {
		return nil, errors.New("EndpointSlice default/kubernetes has no ready address or no TCP port")
	}
	rule, err := tcpEgressRule(addresses, ports)
	if err != nil {
		return nil, err
	}
	return []v1.NetworkPolicyEgressRuleApplyConfiguration{rule}, nil
}

func tcpEgressRule(addresses []string, ports []int32) (v1.NetworkPolicyEgressRuleApplyConfiguration, error) {
	var rule v1.NetworkPolicyEgressRuleApplyConfiguration
	for _, address := range addresses {
		ip, err := netip.ParseAddr(address)
		if err != nil {
			return rule, err
		}
		rule.To = append(rule.To, v1.NetworkPolicyPeerApplyConfiguration{
			IPBlock: &v1.IPBlockApplyConfiguration{
				CIDR: util.StringPtr(netip.PrefixFrom(ip, ip.BitLen()).String()),
			},
		})
	}
	for _, port := range ports {
		rule.Ports = append(rule.Ports, v1.NetworkPolicyPortApplyConfiguration{
			Protocol: (*corev1.Protocol)(util.StringPtr("TCP")),
			Port:     &intstr.IntOrString{IntVal: port},
		})
	}
	return rule, nil
}

func (d *KubernetesService) DeleteNetwork(ctx context.Context, resource Resource) error {
	return d.clientset.NetworkingV1().NetworkPolicies(resource.Namespace).Delete(ctx, resource.Name, metav1.DeleteOptions{})
}
