package extpod

import (
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
)

const (
	PodTargetType     = "com.steadybit.extension_kubernetes.kubernetes-pod"
	DeletePodActionId = "com.steadybit.extension_kubernetes.delete_pod"
	CrashLoopActionId = "com.steadybit.extension_kubernetes.crash_loop_pod"
)

var (
	targetSelectionTemplates = action_kit_api.TargetSelection{
		TargetType: PodTargetType,
		SelectionTemplates: new([]action_kit_api.TargetSelectionTemplate{
			{
				Label:       "Kubernetes deployment",
				Description: new("Find pods by cluster, namespace and deployment."),
				Query:       "k8s.cluster-name=\"\" AND k8s.namespace=\"\" AND k8s.deployment=\"\"",
			},
			{
				Label:       "Kubernetes StatefulSet",
				Description: new("Find pods by cluster, namespace and StatefulSet."),
				Query:       "k8s.cluster-name=\"\" and k8s.namespace=\"\" and k8s.statefulset=\"\"",
			},
			{
				Label:       "Kubernetes DaemonSet",
				Description: new("Find pods by cluster, namespace and DaemonSet."),
				Query:       "k8s.cluster-name=\"\" and k8s.namespace=\"\" and k8s.daemonset=\"\"",
			},
		}),
	}
)
