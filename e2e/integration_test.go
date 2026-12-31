// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025 Steadybit GmbH

package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/rs/zerolog/log"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_test/e2e"
	actValidate "github.com/steadybit/action-kit/go/action_kit_test/validate"
	advValidate "github.com/steadybit/advice-kit/go/advice_kit_test/validate"
	"github.com/steadybit/discovery-kit/go/discovery_kit_api"
	"github.com/steadybit/discovery-kit/go/discovery_kit_test/validate"
	"github.com/steadybit/extension-kubernetes/v2/extargorollout"
	"github.com/steadybit/extension-kubernetes/v2/extcluster"
	"github.com/steadybit/extension-kubernetes/v2/extcommon"
	"github.com/steadybit/extension-kubernetes/v2/extcontainer"
	"github.com/steadybit/extension-kubernetes/v2/extdaemonset"
	"github.com/steadybit/extension-kubernetes/v2/extdeployment"
	"github.com/steadybit/extension-kubernetes/v2/extenvoygateway"
	"github.com/steadybit/extension-kubernetes/v2/extingress"
	"github.com/steadybit/extension-kubernetes/v2/extnode"
	"github.com/steadybit/extension-kubernetes/v2/extpod"
	"github.com/steadybit/extension-kubernetes/v2/extstatefulset"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	acorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/utils/strings/slices"
)

var testCases = []e2e.WithMinikubeTestCase{
	{
		Name: "validate discovery",
		Test: validateDiscovery,
	}, {
		Name: "validate actions",
		Test: validateActions,
	},
	{
		Name: "validate advice",
		Test: validateAdvice,
	},
	{
		Name: "discovery",
		Test: testDiscovery,
	},
	{
		Name: "checkRolloutTwice",
		Test: testCheckRolloutTwice,
	},
	{
		Name: "checkRolloutReady",
		Test: testCheckRolloutReady,
	},
	{
		Name: "deletePod",
		Test: testDeletePod,
	},
	{
		Name: "drainNode",
		Test: testDrainNode,
	},
	{
		Name: "taintNode",
		Test: testTaintNode,
	},
	{
		Name: "scaleDeployment",
		Test: testScaleDeployment,
	},
	{
		Name: "causeCrashLoop",
		Test: testCauseCrashLoop,
	},
	{
		Name: "causeCrashLoopGracefulShutdown",
		Test: testCauseCrashLoopGracefulShutdown,
	},
	{
		Name: "logErrorCountCheck",
		Test: testLogErrorCountCheck,
	},
	{
		Name: "logErrorCountCheckStatefulSetAndDaemonSet",
		Test: testLogErrorCountCheckStatefulSetAndDaemonSet,
	},
	{
		Name: "logErrorCountCheckVolumeBudget",
		Test: testLogErrorCountCheckVolumeBudget,
	},
	{
		Name: "setImage",
		Test: testSetImage,
	},
}

// The tests below cover the third-party controllers the extension discovers and attacks. Each test
// installs its controller into the cluster, so they are slow: they run in their own Minikube suites, in
// parallel CI jobs of about 10 minutes each. They need the cluster-wide permissions, so the namespaced
// set-up (TestWithMinikubeViaRole) does not run them.

// nginxTestCases use the standard NGINX ingress controller.
var nginxTestCases = []e2e.WithMinikubeTestCase{
	{
		Name: "nginxIngressDiscovery",
		Test: testNginxIngressDiscovery,
	},
	{
		Name: "nginxBlockTraffic",
		Test: testNginxBlockTraffic,
	},
}

// nginxSteadybitModuleTestCases use the NGINX ingress controller built with the Steadybit module, which
// the delay attack needs.
var nginxSteadybitModuleTestCases = []e2e.WithMinikubeTestCase{
	{
		Name: "nginxDelayTraffic",
		Test: testNginxDelayTraffic,
	},
	{
		Name: "nginxMultipleControllers",
		Test: testNginxMultipleControllers,
	},
}

// addOnTestCases cover HAProxy ingress, Argo Rollouts and Envoy Gateway.
var addOnTestCases = []e2e.WithMinikubeTestCase{
	{
		Name: "haproxyIngressDiscovery",
		Test: testHAProxyIngressDiscovery,
	},
	{
		Name: "haproxyDelayTraffic",
		Test: testHAProxyDelayTraffic,
	},
	{
		Name: "haproxyBlockTraffic",
		Test: testHAProxyBlockTraffic,
	},
	{
		Name: "argoRolloutDiscovery",
		Test: testArgoRolloutDiscovery,
	},
	{
		Name: "scaleArgoRollout",
		Test: testScaleArgoRollout,
	},
	{
		Name: "envoyGatewayHttpRouteDiscovery",
		Test: testEnvoyGatewayHttpRouteDiscovery,
	},
	{
		Name: "envoyGatewayAbortAttack",
		Test: testEnvoyGatewayAbortAttack,
	},
}

// clusterWideExtension deploys the extension with its cluster role, as most installations do.
func clusterWideExtension() *e2e.HelmExtensionFactory {
	return &e2e.HelmExtensionFactory{
		Name: "extension-kubernetes",
		Port: 8088,
		ExtraArgs: func(m *e2e.Minikube) []string {
			return []string{
				"--set", "kubernetes.clusterName=e2e-cluster",
				"--set", "discovery.attributes.excludes.container={k8s.label.*}",
				"--set", "discovery.refreshThrottle=1",
				"--set", "logging.level=DEBUG",
				"--set", "discovery.disabled.argoRollout=false",
				"--set", "discovery.disabled.envoyGateway=false",
				"--set", "logErrorCount.maxLogMiBPerSecond=" + e2eLogBudgetMiBPerSecond,
			}
		},
	}
}

// e2eLogBudgetMiBPerSecond is well below the log flood of testLogErrorCountCheckVolumeBudget (about 4 MB/s), but lets it
// run for a few seconds before the budget is exceeded, so some errors are counted first.
const e2eLogBudgetMiBPerSecond = "1"

func TestWithMinikube(t *testing.T) {
	e2e.WithDefaultMinikube(t, clusterWideExtension(), testCases)
}

func TestWithMinikubeNginx(t *testing.T) {
	e2e.WithDefaultMinikube(t, clusterWideExtension(), nginxTestCases)
}

func TestWithMinikubeNginxSteadybitModule(t *testing.T) {
	e2e.WithDefaultMinikube(t, clusterWideExtension(), nginxSteadybitModuleTestCases)
}

func TestWithMinikubeAddOns(t *testing.T) {
	e2e.WithDefaultMinikube(t, clusterWideExtension(), addOnTestCases)
}

func TestWithMinikubeViaRole(t *testing.T) {
	extFactory := e2e.HelmExtensionFactory{
		Name: "extension-kubernetes",
		Port: 8088,
		ExtraArgs: func(m *e2e.Minikube) []string {
			return []string{
				"--set", "kubernetes.clusterName=e2e-cluster",
				"--set", "discovery.attributes.excludes.container={k8s.label.*}",
				"--set", "discovery.refreshThrottle=1",
				"--set", "logging.level=debug",
				"--set", "role.create=true",
				"--set", "kubernetes.namespaceFilter=default",
				"--set", "roleBinding.create=true",
				"--set", "clusterRole.create=false",
				"--set", "clusterRoleBinding.create=false",
				"--set", "discovery.disabled.argoRollout=false",
				"--set", "discovery.disabled.envoyGateway=false",
				"--set", "logErrorCount.maxLogMiBPerSecond=" + e2eLogBudgetMiBPerSecond,
				"--namespace", "default",
			}
		},
	}
	// add env var to use role binding to configure the tests
	t.Setenv("USE_K8S_ROLE_BINDING", "true")

	e2e.WithDefaultMinikube(t, &extFactory, testCases)
}

func validateDiscovery(t *testing.T, _ *e2e.Minikube, e *e2e.Extension) {
	assert.NoError(t, validate.ValidateEndpointReferences("/", e.Client))
}

func validateActions(t *testing.T, _ *e2e.Minikube, e *e2e.Extension) {
	assert.NoError(t, actValidate.ValidateEndpointReferences("/", e.Client))
}

func validateAdvice(t *testing.T, _ *e2e.Minikube, e *e2e.Extension) {
	assert.NoError(t, advValidate.ValidateEndpointReferences("/", e.Client))
}

func testCheckRolloutReady(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testCheckRolloutReady")

	nginx := e2e.NginxDeployment{Minikube: m}
	err := nginx.Deploy("nginx-check-rollout-ready")
	require.NoError(t, err, "failed to create deployment")
	defer func() { _ = nginx.Delete() }()

	tests := []struct {
		name            string
		wantedCompleted bool
		duration        int
	}{
		{
			name:            "should check status ok",
			wantedCompleted: true,
			duration:        15000,
		},
		{
			name:            "should check status not completed",
			wantedCompleted: false,
			duration:        5000,
		},
	}

	require.NoError(t, err)

	for _, tt := range tests {

		config := struct {
			Duration int `json:"duration"`
		}{
			Duration: tt.duration,
		}

		t.Run(tt.name, func(t *testing.T) {
			if tt.wantedCompleted {
				sout, err := m.PodExec(e.Pod, "extension", "kubectl", "rollout", "restart", "deployment/nginx-check-rollout-ready")
				require.NoError(t, err)
				log.Info().Msgf("kubectl rollout restart deployment/nginx-check-rollout-ready: %s", sout)
			} else {
				sout, err := m.PodExec(e.Pod, "extension", "kubectl", "rollout", "restart", "deployment/nginx-check-rollout-ready")
				require.NoError(t, err)
				log.Info().Msgf("kubectl rollout restart deployment/nginx-check-rollout-ready: %s", sout)
				sout, err = m.PodExec(e.Pod, "extension", "kubectl", "rollout", "pause", "deployment/nginx-check-rollout-ready")
				require.NoError(t, err)
				log.Info().Msgf("kubectl rollout pause deployment/nginx-check-rollout-ready: %s", sout)
			}

			target := action_kit_api.Target{
				Name: "test",
				Attributes: map[string][]string{
					"k8s.cluster-name": {"e2e-cluster"},
					"k8s.namespace":    {"default"},
					"k8s.deployment":   {"nginx-check-rollout-ready"},
				},
			}
			action, err := e.RunAction(extdeployment.RolloutStatusActionId, &target, config, nil)
			defer func() { _ = action.Cancel() }()
			require.NoError(t, err)

			err = action.Wait()
			if tt.wantedCompleted {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}

}

func testCheckRolloutTwice(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testCheckRolloutTwice")

	nginx := e2e.NginxDeployment{Minikube: m}
	err := nginx.Deploy("nginx-check-rollout-twice")
	require.NoError(t, err, "failed to create deployment")
	defer func() { _ = nginx.Delete() }()
	// Update the deployment to add a readiness probe
	cmdOut, cmdErr := m.PodExec(e.Pod, "extension", "kubectl", "patch", "deployment", "nginx-check-rollout-twice", "-n", "default", "--type", "json", "-p",
		`[{
        "op": "add",
        "path": "/spec/template/spec/containers/0/readinessProbe",
        "value": {
            "initialDelaySeconds": 5,
            "periodSeconds": 3,
            "failureThreshold": 3,
            "timeoutSeconds": 1,
            "successThreshold": 1,
            "tcpSocket": {
                "port": 80
            }
        }
    }]`)
	if cmdErr != nil {
		log.Error().Msgf("Failed to patch deployment: %s, %v", cmdOut, cmdErr)
		require.NoError(t, cmdErr, "failed to patch deployment")
	}
	// Wait for rollout to complete after patching
	waitCmd, waitErr := m.PodExec(e.Pod, "extension", "kubectl", "rollout", "status", "deployment/nginx-check-rollout-twice", "-n", "default", "--timeout=30s")
	if waitErr != nil {
		log.Error().Msgf("Failed to wait for rollout completion: %s, %v", waitCmd, waitErr)
		require.NoError(t, waitErr, "failed to wait for rollout completion")
	}
	log.Info().Msg("Deployment patched and rollout completed")

	tests := []struct {
		name      string
		firstWait bool
	}{
		{
			name:      "should rollout twice, second time should succeed",
			firstWait: true,
		},
		{
			name:      "should rollout twice, second time should fail",
			firstWait: false,
		},
	}

	require.NoError(t, err)

	for _, tt := range tests {

		config := struct {
			Duration    int  `json:"duration"`
			Wait        bool `json:"wait"`
			CheckBefore bool `json:"checkBefore"`
		}{
			Duration:    5000,
			Wait:        tt.firstWait,
			CheckBefore: true,
		}

		t.Run(tt.name, func(t *testing.T) {
			target := action_kit_api.Target{
				Name: "test",
				Attributes: map[string][]string{
					"k8s.cluster-name": {"e2e-cluster"},
					"k8s.namespace":    {"default"},
					"k8s.deployment":   {"nginx-check-rollout-twice"},
				},
			}
			action, err := e.RunAction(extdeployment.RolloutRestartActionId, &target, config, nil)
			defer func() { _ = action.Cancel() }()
			require.NoError(t, err)

			err = action.Wait()
			require.NoError(t, err)
			secoundTimeAction, secondErr := e.RunAction(extdeployment.RolloutRestartActionId, &target, config, nil)
			defer func() { _ = secoundTimeAction.Cancel() }()
			if tt.firstWait {
				require.NoError(t, secondErr)
				require.NoError(t, secoundTimeAction.Wait())
			} else {
				require.Error(t, secondErr)
				assert.Contains(t, secondErr.Error(), "Cannot start rollout restart: There is already an ongoing rollout for this deployment")
			}
		})
	}

}

func isUsingRoleBinding() bool {
	for _, e := range os.Environ() {
		pair := strings.Split(e, "=")
		if pair[0] == "USE_K8S_ROLE_BINDING" {
			return pair[1] == "true"
		}
	}
	return false
}

func testDiscovery(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testDiscovery")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	nginx := e2e.NginxDeployment{Minikube: m}
	err := nginx.Deploy("nginx")
	require.NoError(t, err, "failed to create deployment")
	defer func() { _ = nginx.Delete() }()

	target, err := e2e.PollForTarget(ctx, e, extdeployment.DeploymentTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.deployment", "nginx") && e2e.HasAttribute(target, "k8s.pod.name", nginx.Pods[0].Name) && e2e.HasAttribute(target, "k8s.pod.name", nginx.Pods[1].Name)
	})

	require.NoError(t, err)
	assert.Equal(t, target.TargetType, extdeployment.DeploymentTargetType)
	assert.Equal(t, target.Attributes["k8s.namespace"][0], "default")
	assert.Equal(t, target.Attributes["k8s.deployment"][0], "nginx")
	assert.Equal(t, target.Attributes["k8s.workload-type"][0], "deployment")
	assert.Equal(t, target.Attributes["k8s.workload-owner"][0], "nginx")
	assert.Equal(t, target.Attributes["k8s.deployment"][0], "nginx")
	assert.Equal(t, target.Attributes["k8s.deployment.label.app"][0], "nginx")
	assert.Equal(t, target.Attributes["k8s.cluster-name"][0], "e2e-cluster")
	assert.Contains(t, target.Attributes["k8s.pod.name"], nginx.Pods[0].Name)
	assert.Contains(t, target.Attributes["k8s.pod.name"], nginx.Pods[1].Name)
	assert.Equal(t, target.Attributes["k8s.distribution"][0], "kubernetes")

	enrichmentData, err := e2e.PollForEnrichmentData(ctx, e, extcontainer.KubernetesContainerEnrichmentDataType, func(enrichmentData discovery_kit_api.EnrichmentData) bool {
		return e2e.ContainsAttribute(enrichmentData.Attributes, "k8s.container.name", "nginx")
	})

	require.NoError(t, err)
	assert.Equal(t, enrichmentData.EnrichmentDataType, extcontainer.KubernetesContainerEnrichmentDataType)
	assert.Equal(t, enrichmentData.Attributes["k8s.container.name"][0], "nginx")
	// containerd reports the fully qualified image name
	assert.Contains(t, []string{"nginx:stable-alpine", "docker.io/library/nginx:stable-alpine"}, enrichmentData.Attributes["k8s.container.image"][0])
	assert.Equal(t, enrichmentData.Attributes["k8s.pod.label.app"][0], "nginx")
	assert.Equal(t, enrichmentData.Attributes["k8s.namespace"][0], "default")
	assert.Equal(t, m.Profile, enrichmentData.Attributes["k8s.node.name"][0])
	assert.NotContains(t, enrichmentData.Attributes, "k8s.label.app")

	podNames := make([]string, 0, len(nginx.Pods))
	for _, pod := range nginx.Pods {
		podNames = append(podNames, pod.Name)
	}
	assert.Contains(t, podNames, enrichmentData.Attributes["k8s.pod.name"][0])

	target, err = e2e.PollForTarget(ctx, e, extcluster.ClusterTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.cluster-name", "e2e-cluster")
	})
	require.NoError(t, err)
	assert.Equal(t, target.TargetType, extcluster.ClusterTargetType)

	target, err = e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.deployment", "nginx")
	})
	require.NoError(t, err)
	assert.Equal(t, target.TargetType, extpod.PodTargetType)

	if !isUsingRoleBinding() {
		target, err = e2e.PollForTarget(ctx, e, extnode.NodeTargetType, func(target discovery_kit_api.Target) bool {
			return true
		})
		require.NoError(t, err)
		assert.Equal(t, target.TargetType, extnode.NodeTargetType)
		assert.Equal(t, m.Profile, target.Attributes["host.hostname"][0])
	}

	// Initialize HAProxy and test resources
	if !isUsingRoleBinding() {

		_, testAppName, _, nginxDeployment, appService, appIngress := initHAProxyIngress(t, m, e, ctx, "haproxy-controller")
		defer func() { _ = m.DeleteDeployment(nginxDeployment) }()
		defer func() { _ = m.DeleteService(appService) }()
		defer func() { _ = m.DeleteIngress(appIngress) }()
		defer func() {
			cleanupHAProxyIngress(m, "haproxy-controller")
		}()

		haproxy, err := e2e.PollForTarget(ctx, e, extingress.HAProxyIngressTargetType, func(target discovery_kit_api.Target) bool {
			return e2e.HasAttribute(target, "k8s.ingress", testAppName)
		})
		require.NoError(t, err)
		assert.Equal(t, haproxy.TargetType, extingress.HAProxyIngressTargetType)
		assert.Equal(t, haproxy.Attributes["k8s.ingress"][0], testAppName)
		assert.Equal(t, haproxy.Attributes["k8s.ingress.controller"][0], "haproxy.org/ingress-controller/haproxy")
		assert.Equal(t, haproxy.Attributes["k8s.ingress.class"][0], "haproxy")
	}
}

func testDeletePod(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testDeletePod")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	//Start Deployment with 2 pods
	nginx := e2e.NginxDeployment{Minikube: m}
	err := nginx.Deploy("nginx-test-delete-pod")
	require.NoError(t, err, "failed to create deployment")
	defer func() { _ = nginx.Delete() }()
	podName1 := nginx.Pods[0].Name
	podName2 := nginx.Pods[1].Name
	log.Info().Msgf("Pods before Attack: podName1: %v, podName2: %v", podName1, podName2)

	//Delete both pods
	_, err = e.RunAction(extpod.DeletePodActionId, &action_kit_api.Target{
		Name:       podName1,
		Attributes: map[string][]string{"k8s.pod.name": {podName1}, "k8s.namespace": {"default"}},
	}, nil, nil)
	require.NoError(t, err)
	_, err = e.RunAction(extpod.DeletePodActionId, &action_kit_api.Target{
		Name:       podName2,
		Attributes: map[string][]string{"k8s.pod.name": {podName2}, "k8s.namespace": {"default"}},
	}, nil, nil)
	require.NoError(t, err)

	//Check if new pods are coming up
	_, err = e2e.PollForTarget(ctx, e, extdeployment.DeploymentTargetType, func(target discovery_kit_api.Target) bool {
		log.Debug().Msgf("pod: %v", target.Attributes["k8s.pod.name"])
		return e2e.HasAttribute(target, "k8s.deployment", "nginx-test-delete-pod") &&
			len(target.Attributes["k8s.pod.name"]) == 2 &&
			podName1 != target.Attributes["k8s.pod.name"][0] &&
			podName2 != target.Attributes["k8s.pod.name"][0]
	})
	require.NoError(t, err)
}

func testDrainNode(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testDrainNode because it is using role binding, and is therefore not supported")
		return
	}

	log.Info().Msg("Starting testDrainNode")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	//Start Deployment with 2 pods
	nginx := e2e.NginxDeployment{Minikube: m}
	err := nginx.Deploy("nginx-test-drain")
	require.NoError(t, err, "failed to create deployment")
	defer func() { _ = nginx.Delete() }()
	podName1 := nginx.Pods[0].Name
	podName2 := nginx.Pods[1].Name
	assert.Len(t, nginx.Pods, 2)
	log.Info().Msgf("Pods before Attack: podName1: %v, podName2: %v", podName1, podName2)

	//Check if node discovery is working and listing both pods
	nodeTarget, err := e2e.PollForTarget(ctx, e, extnode.NodeTargetType, func(target discovery_kit_api.Target) bool {
		return slices.Contains(target.Attributes["k8s.pod.name"], podName1) && slices.Contains(target.Attributes["k8s.pod.name"], podName2)
	})
	require.NoError(t, err)

	//Drain node
	config := struct {
		Duration int `json:"duration"`
	}{
		Duration: 10000,
	}
	_, err = e.RunAction(extnode.DrainNodeActionId, &action_kit_api.Target{
		Name: nodeTarget.Id,
		Attributes: map[string][]string{
			"host.hostname": nodeTarget.Attributes["host.hostname"],
		},
	}, config, nil)
	require.NoError(t, err)

	// pods are removed
	_, err = e2e.PollForTarget(ctx, e, extnode.NodeTargetType, func(target discovery_kit_api.Target) bool {
		return !slices.Contains(target.Attributes["k8s.pod.name"], podName1) && !slices.Contains(target.Attributes["k8s.pod.name"], podName2)
	})
	require.NoError(t, err)
	log.Info().Msgf("pods are removed")

	// pods are rescheduled after attack
	_, err = e2e.PollForTarget(ctx, e, extnode.NodeTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, "nginx-test-drain-") {
				return true
			}
		}
		return false
	})
	log.Info().Msgf("pods are rescheduled")
	require.NoError(t, err)
}

func testTaintNode(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testTaintNode because it is using role binding, and is therefore not supported")
		return
	}
	log.Info().Msg("Starting testTaintNode")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	//Start Deployment with 2 pods
	nginx := e2e.NginxDeployment{Minikube: m}
	err := nginx.Deploy("nginx-test-taint")
	require.NoError(t, err, "failed to create deployment")
	defer func() { _ = nginx.Delete() }()
	podName1 := nginx.Pods[0].Name
	podName2 := nginx.Pods[1].Name
	assert.Len(t, nginx.Pods, 2)
	log.Info().Msgf("Pods before Attack: podName1: %v, podName2: %v", podName1, podName2)

	//Check if node discovery is working and listing both pods
	nodeTarget, err := e2e.PollForTarget(ctx, e, extnode.NodeTargetType, func(target discovery_kit_api.Target) bool {
		return slices.Contains(target.Attributes["k8s.pod.name"], podName1) && slices.Contains(target.Attributes["k8s.pod.name"], podName2)
	})
	require.NoError(t, err)

	//Taint node
	// kubectl delete pod blocks until the pod is really gone. The taint has to
	// outlast that, or it expires while the deleted pods are still on the node, the
	// node turns schedulable again and "no pods came back" can never hold -- that
	// was a ~70% flake while the fixtures used the 30s default grace period.
	// action_kit_test v1.4.12 caps their termination at 5s, so the window below only
	// has to cover that plus the stretch we watch, with room to spare.
	const taintDuration = 25 * time.Second
	const observeRescheduling = 10 * time.Second
	config := struct {
		Duration int    `json:"duration"`
		Key      string `json:"key"`
		Value    string `json:"value"`
		Effect   string `json:"effect"`
	}{
		Duration: int(taintDuration.Milliseconds()),
		Key:      "allowed",
		Value:    "nothing",
		Effect:   "NoSchedule",
	}
	_, err = e.RunAction(extnode.TaintNodeActionId, &action_kit_api.Target{
		Name: nodeTarget.Id,
		Attributes: map[string][]string{
			"host.hostname": nodeTarget.Attributes["host.hostname"],
		},
	}, config, nil)
	require.NoError(t, err)
	attackStarted := time.Now()

	//Delete both pods
	_, err = e.RunAction(extpod.DeletePodActionId, &action_kit_api.Target{
		Name:       podName1,
		Attributes: map[string][]string{"k8s.pod.name": {podName1}, "k8s.namespace": {"default"}},
	}, nil, nil)
	require.NoError(t, err)
	_, err = e.RunAction(extpod.DeletePodActionId, &action_kit_api.Target{
		Name:       podName1,
		Attributes: map[string][]string{"k8s.pod.name": {podName2}, "k8s.namespace": {"default"}},
	}, nil, nil)
	require.NoError(t, err)

	// First wait for the pods we deleted to actually leave the node. How long that
	// takes is down to their grace period, not to the taint, so it is a precondition
	// rather than the property under test. Bound it by the taint window: once the
	// taint is lifted the node accepts pods again and nothing below can hold.
	taintExpires := attackStarted.Add(taintDuration)
	taintWindow, cancelTaintWindow := context.WithDeadline(ctx, taintExpires)
	defer cancelTaintWindow()
	_, err = e2e.PollForTarget(taintWindow, e, extnode.NodeTargetType, func(target discovery_kit_api.Target) bool {
		return !slices.Contains(target.Attributes["k8s.pod.name"], podName1) &&
			!slices.Contains(target.Attributes["k8s.pod.name"], podName2)
	})
	require.NoError(t, err, "the deleted pods never left the node while it was tainted")
	log.Info().Msgf("deleted pods left the node after %.1fs", time.Since(attackStarted).Seconds())

	// Now the actual property: while the taint is on, the replacements the
	// ReplicaSet creates must not be scheduled onto this node. Watch for a stretch
	// rather than sampling once, and stay inside the taint window.
	observeUntil := time.Now().Add(observeRescheduling)
	if observeUntil.After(taintExpires) {
		observeUntil = taintExpires
	}
	for time.Now().Before(observeUntil) {
		targets, discoverErr := e.DiscoverTargets(extnode.NodeTargetType)
		require.NoError(t, discoverErr)
		for _, target := range targets {
			for _, pod := range target.Attributes["k8s.pod.name"] {
				require.False(t, strings.HasPrefix(pod, "nginx-test-taint-"),
					"pod %s was scheduled onto the node while it was tainted", pod)
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	log.Info().Msgf("pods didn't come back within %s, node seems to be tainted", observeRescheduling)

	// pods are rescheduled after attack
	_, err = e2e.PollForTarget(ctx, e, extnode.NodeTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, "nginx-test-taint-") {
				return true
			}
		}
		return false
	})
	log.Info().Msgf("pods are rescheduled")
	require.NoError(t, err)
}

func testScaleDeployment(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testScaleDeployment")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	//Start Deployment with 2 pods
	nginx := e2e.NginxDeployment{Minikube: m}
	err := nginx.Deploy("nginx-test-scale")
	require.NoError(t, err, "failed to create deployment")
	defer func() { _ = nginx.Delete() }()
	assert.Len(t, nginx.Pods, 2)

	var distinctPodNames = make(map[string]string)
	//Check if node discovery is working and listing 2 pods
	nodeTarget, err := e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, "nginx-test-scale-") {
				distinctPodNames[pod] = pod
			}
		}
		return len(distinctPodNames) == 2
	})
	require.NoError(t, err)

	//scale deployment
	config := struct {
		Duration     int `json:"duration"`
		ReplicaCount int `json:"replicaCount"`
	}{
		Duration:     10000,
		ReplicaCount: 3,
	}
	action, err := e.RunAction(extdeployment.ScaleDeploymentActionId, &action_kit_api.Target{
		Name: nodeTarget.Id,
		Attributes: map[string][]string{
			"k8s.namespace":  {"default"},
			"k8s.deployment": {"nginx-test-scale"},
		},
	}, config, nil)
	require.NoError(t, err)

	// pods are upscaled
	distinctPodNames = make(map[string]string)
	_, err = e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, "nginx-test-scale-") {
				distinctPodNames[pod] = pod
			}
		}
		return len(distinctPodNames) == 3
	})
	require.NoError(t, err)
	log.Info().Msgf("pods are scaled to 3")

	// pod scale is reverted to 2 after attack
	distinctPodNames = make(map[string]string)
	_, err = e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, "nginx-test-scale-") {
				distinctPodNames[pod] = pod
			}
		}
		return len(distinctPodNames) == 2
	})
	require.NoError(t, err)
	log.Info().Msgf("pod replica count is back to 2")

	// the run log says how the change ended and how it was rolled back. The test client keeps only the Messages of
	// Status and Stop, so the line Start sends with the command can't be checked here.
	require.NoError(t, action.Wait())
	var messages []string
	for _, message := range action.Messages() {
		messages = append(messages, message.Message)
	}
	assert.Contains(t, messages, `Scale deployment "default/nginx-test-scale" completed successfully`)
	assert.Contains(t, messages, `Rolling back scale deployment "default/nginx-test-scale" with command 'kubectl scale --replicas=2 --namespace=default deployment/nginx-test-scale'`)
	assert.Contains(t, messages, `Rollback of scale deployment "default/nginx-test-scale" completed`)
}

func testCauseCrashLoop(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testCauseCrashLoop")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	//Start Deployment with 2 pods
	nginx := e2e.NginxDeployment{Minikube: m}
	err := nginx.Deploy("nginx-test-crashloop")
	require.NoError(t, err, "failed to create deployment")
	defer func() { _ = nginx.Delete() }()
	require.Len(t, nginx.Pods, 2)
	firstPod := nginx.Pods[0]
	require.Equal(t, int32(0), firstPod.Status.ContainerStatuses[0].RestartCount)

	target, err := e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.pod.name", firstPod.Name)
	})
	require.NoError(t, err)

	//CrashLoopPod
	config := struct {
		Duration int    `json:"duration"`
		Signal   string `json:"signal"`
	}{
		Duration: 30_000,
		Signal:   "SIGTERM",
	}
	action, err := e.RunAction(extpod.CrashLoopActionId, &action_kit_api.Target{
		Name: target.Id,
		Attributes: map[string][]string{
			"k8s.namespace": {"default"},
			"k8s.pod.name":  {firstPod.Name},
		},
	}, config, nil)
	defer func() { _ = action.Cancel() }()
	require.NoError(t, err)

	assert.EventuallyWithT(t, func(collect *assert.CollectT) {
		p, err := m.GetPod(firstPod.GetObjectMeta())
		require.NoError(t, err)
		assert.GreaterOrEqual(collect, p.Status.ContainerStatuses[0].RestartCount, int32(2))
	}, 20*time.Second, 1*time.Second, "pod should be restarted at least twice")
}

// testCauseCrashLoopGracefulShutdown kills containers that take a moment to shut down, so the status calls race with
// containers that are still reported as running but already stopping. The attack must keep going for the whole duration.
func testCauseCrashLoopGracefulShutdown(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testCauseCrashLoopGracefulShutdown")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	appName := "crashloop-graceful"
	var containers []corev1.Container
	for _, name := range []string{"app-1", "app-2", "app-3"} {
		containers = append(containers, corev1.Container{
			Name:    name,
			Image:   "busybox:1.36",
			Command: []string{"/bin/sh", "-c", "trap 'sleep 0.$((RANDOM%10)); exit 0' TERM; while true; do sleep 0.1; done"},
		})
	}
	deployment, pods, err := m.CreateDeployment(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: appName, Namespace: "default"},
		Spec: appsv1.DeploymentSpec{
			Replicas: new(int32(1)),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": appName}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": appName}},
				Spec:       corev1.PodSpec{Containers: containers, TerminationGracePeriodSeconds: new(int64(1))},
			},
		},
	})
	require.NoError(t, err)
	defer func() { _ = m.DeleteDeployment(deployment) }()
	require.Len(t, pods, 1)
	pod := pods[0]

	target, err := e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.pod.name", pod.Name)
	})
	require.NoError(t, err)

	config := struct {
		Duration int    `json:"duration"`
		Signal   string `json:"signal"`
	}{
		Duration: 60_000,
		Signal:   "SIGTERM",
	}
	action, err := e.RunAction(extpod.CrashLoopActionId, &action_kit_api.Target{
		Name: target.Id,
		Attributes: map[string][]string{
			"k8s.namespace": {"default"},
			"k8s.pod.name":  {pod.Name},
		},
	}, config, nil)
	require.NoError(t, err)

	require.NoError(t, action.Wait(), "crash loop must not fail while containers are shutting down")

	assert.EventuallyWithT(t, func(collect *assert.CollectT) {
		p, err := m.GetPod(&pod)
		require.NoError(collect, err)
		for _, cs := range p.Status.ContainerStatuses {
			assert.GreaterOrEqual(collect, cs.RestartCount, int32(2), "container %s should be restarted at least twice", cs.Name)
		}
	}, 30*time.Second, 1*time.Second)
}

func testLogErrorCountCheck(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testLogErrorCountCheck")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// A workload logging one error and one info line per second and container.
	noisyName := "log-error-noisy"
	replicas := int32(2)
	noisy, noisyPods, err := m.CreateDeployment(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: noisyName, Labels: map[string]string{"app": noisyName}},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": noisyName}},
			Template: errorLoggingPodTemplate(noisyName),
		},
	})
	require.NoError(t, err, "failed to create noisy deployment")
	defer func() { _ = m.DeleteDeployment(noisy) }()
	require.Len(t, noisyPods, 2)

	// A workload without any error logs.
	quiet := e2e.NginxDeployment{Minikube: m}
	err = quiet.Deploy("log-error-quiet")
	require.NoError(t, err, "failed to create quiet deployment")
	defer func() { _ = quiet.Delete() }()

	for _, name := range []string{noisyName, "log-error-quiet"} {
		_, err = e2e.PollForTarget(ctx, e, extdeployment.DeploymentTargetType, func(target discovery_kit_api.Target) bool {
			return e2e.HasAttribute(target, "k8s.deployment", name)
		})
		require.NoError(t, err)
	}

	type config struct {
		Duration      int    `json:"duration"`
		CheckMode     string `json:"checkMode"`
		MaxErrorCount int    `json:"maxErrorCount"`
		FailEarly     bool   `json:"failEarly"`
	}
	targetFor := func(deployment string) *action_kit_api.Target {
		return &action_kit_api.Target{
			Name: deployment,
			Attributes: map[string][]string{
				"k8s.cluster-name": {"e2e-cluster"},
				"k8s.namespace":    {"default"},
				"k8s.deployment":   {deployment},
			},
		}
	}
	lastValuePerPod := func(metrics []action_kit_api.Metric, name string) map[string]float64 {
		result := map[string]float64{}
		for _, metric := range metrics {
			if metric.Name != nil && *metric.Name == name {
				result[metric.Metric["k8s.pod.name"]] = metric.Value
			}
		}
		return result
	}

	t.Run("visualize only reports error counts per pod", func(t *testing.T) {
		// longer than the 10s request timeout of the regular Kubernetes client, which must not cut off the streams
		action, err := e.RunAction(extdeployment.DeploymentLogErrorCountCheckActionId, targetFor(noisyName), config{
			Duration:  25_000,
			CheckMode: "none",
		}, nil)
		defer func() { _ = action.Cancel() }()
		require.NoError(t, err)
		require.NoError(t, action.Wait())

		errorsPerPod := lastValuePerPod(action.Metrics(), extcommon.LogErrorCountMetricName)
		linesPerPod := lastValuePerPod(action.Metrics(), extcommon.LogLineCountMetricName)
		require.Len(t, errorsPerPod, 2, "one series per pod expected")
		for _, pod := range noisyPods {
			assert.GreaterOrEqual(t, errorsPerPod[pod.Name], float64(5), "pod %s should have logged errors during the step", pod.Name)
			assert.InDelta(t, errorsPerPod[pod.Name]*2, linesPerPod[pod.Name], 2, "half of the lines of pod %s are errors", pod.Name)
		}
		for _, message := range action.Messages() {
			assert.NotContains(t, message.Message, "something failed", "log lines must not be shipped to the platform")
			assert.NotContains(t, message.Message, "Failed to read logs", "log streams must not break off")
		}

		// the pods log an error per second and status is called every 2s: the count must grow steadily, without
		// stalling (a broken stream would only catch up after reconnecting)
		series := map[string][]float64{}
		for _, metric := range action.Metrics() {
			if metric.Name != nil && *metric.Name == extcommon.LogErrorCountMetricName {
				pod := metric.Metric["k8s.pod.name"]
				series[pod] = append(series[pod], metric.Value)
			}
		}
		for pod, values := range series {
			require.GreaterOrEqual(t, len(values), 8, "pod %s", pod)
			// skip the first points (stream opening) and the last one (lines after the end are ignored)
			for i := 3; i < len(values)-1; i++ {
				assert.False(t, values[i] == values[i-1] && values[i-1] == values[i-2], "error count of pod %s stalled: %v", pod, values)
			}
		}
	})

	t.Run("fails early when the total error count exceeds the threshold", func(t *testing.T) {
		start := time.Now()
		action, err := e.RunAction(extdeployment.DeploymentLogErrorCountCheckActionId, targetFor(noisyName), config{
			Duration:      60_000,
			CheckMode:     "totalErrorsExceeded",
			MaxErrorCount: 3,
			FailEarly:     true,
		}, nil)
		defer func() { _ = action.Cancel() }()
		require.NoError(t, err)
		err = action.Wait()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "max allowed is 3")
		assert.Less(t, time.Since(start), 45*time.Second, "check should fail before its duration elapsed")
	})

	t.Run("picks up the new pods of a rollout during the step", func(t *testing.T) {
		action, err := e.RunAction(extdeployment.DeploymentLogErrorCountCheckActionId, targetFor(noisyName), config{
			Duration:  30_000,
			CheckMode: "none",
		}, nil)
		defer func() { _ = action.Cancel() }()
		require.NoError(t, err)

		time.Sleep(5 * time.Second)
		out, err := m.PodExec(e.Pod, "extension", "kubectl", "rollout", "restart", "deployment/"+noisyName)
		require.NoError(t, err, out)
		require.NoError(t, action.Wait())

		errorsPerPod := lastValuePerPod(action.Metrics(), extcommon.LogErrorCountMetricName)
		oldPods := map[string]bool{}
		for _, pod := range noisyPods {
			oldPods[pod.Name] = true
		}
		newPodsWithErrors := 0
		for pod, count := range errorsPerPod {
			if !oldPods[pod] && count > 0 {
				newPodsWithErrors++
			}
		}
		assert.Equal(t, 2, newPodsWithErrors, "errors of the pods created by the rollout should be counted: %v", errorsPerPod)
	})

	t.Run("succeeds when no errors are logged", func(t *testing.T) {
		action, err := e.RunAction(extdeployment.DeploymentLogErrorCountCheckActionId, targetFor("log-error-quiet"), config{
			Duration:      8_000,
			CheckMode:     "podErrorsExceeded",
			MaxErrorCount: 0,
			FailEarly:     true,
		}, nil)
		defer func() { _ = action.Cancel() }()
		require.NoError(t, err)
		require.NoError(t, action.Wait())

		errorsPerPod := lastValuePerPod(action.Metrics(), extcommon.LogErrorCountMetricName)
		require.Len(t, errorsPerPod, 2)
		for pod, count := range errorsPerPod {
			assert.Equal(t, float64(0), count, "pod %s should not have error logs", pod)
		}
	})

	t.Run("rejects steps following more containers than allowed", func(t *testing.T) {
		// one pod with more containers than the default limit of 20 per step
		wideName := "log-error-wide"
		one := int32(1)
		containers := make([]corev1.Container, 21)
		for i := range containers {
			containers[i] = corev1.Container{Name: fmt.Sprintf("c%d", i), Image: "busybox:1.36", Command: []string{"sleep", "3600"}}
		}
		wide, _, err := m.CreateDeployment(&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: wideName, Labels: map[string]string{"app": wideName}},
			Spec: appsv1.DeploymentSpec{
				Replicas: &one,
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": wideName}},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": wideName}},
					Spec:       corev1.PodSpec{TerminationGracePeriodSeconds: new(int64(1)), Containers: containers},
				},
			},
		})
		require.NoError(t, err)
		defer func() { _ = m.DeleteDeployment(wide) }()
		_, err = e2e.PollForTarget(ctx, e, extdeployment.DeploymentTargetType, func(target discovery_kit_api.Target) bool {
			return e2e.HasAttribute(target, "k8s.deployment", wideName)
		})
		require.NoError(t, err)

		action, err := e.RunAction(extdeployment.DeploymentLogErrorCountCheckActionId, targetFor(wideName), config{
			Duration:  5_000,
			CheckMode: "none",
		}, nil)
		if err == nil {
			err = action.Wait()
			_ = action.Cancel()
		}
		require.Error(t, err)
		assert.Contains(t, err.Error(), "at most 20 containers")
	})
}

// errorLoggingPodTemplate returns a pod template logging one info and one error line per second.
func errorLoggingPodTemplate(app string) corev1.PodTemplateSpec {
	return corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": app}},
		Spec: corev1.PodSpec{
			TerminationGracePeriodSeconds: new(int64(1)),
			Containers: []corev1.Container{{
				Name:    "app",
				Image:   "busybox:1.36",
				Command: []string{"sh", "-c", `i=0; while true; do echo "INFO tick $i"; echo "ERROR something failed $i"; i=$((i+1)); sleep 1; done`},
			}},
		},
	}
}

func testLogErrorCountCheckStatefulSetAndDaemonSet(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testLogErrorCountCheckStatefulSetAndDaemonSet")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	client := m.GetClient()

	stsName := "log-error-sts"
	replicas := int32(2)
	_, err := client.AppsV1().StatefulSets("default").Create(ctx, &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: stsName},
		Spec: appsv1.StatefulSetSpec{
			Replicas:            &replicas,
			ServiceName:         stsName,
			PodManagementPolicy: appsv1.ParallelPodManagement,
			Selector:            &metav1.LabelSelector{MatchLabels: map[string]string{"app": stsName}},
			Template:            errorLoggingPodTemplate(stsName),
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	defer func() {
		_ = client.AppsV1().StatefulSets("default").Delete(context.Background(), stsName, metav1.DeleteOptions{GracePeriodSeconds: new(int64(0))})
	}()

	dsName := "log-error-ds"
	_, err = client.AppsV1().DaemonSets("default").Create(ctx, &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Name: dsName},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": dsName}},
			Template: errorLoggingPodTemplate(dsName),
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	defer func() {
		_ = client.AppsV1().DaemonSets("default").Delete(context.Background(), dsName, metav1.DeleteOptions{GracePeriodSeconds: new(int64(0))})
	}()

	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	require.NoError(t, err)

	tests := []struct {
		name         string
		actionId     string
		targetType   string
		attribute    string
		workload     string
		expectedPods int
	}{
		{name: "statefulset", actionId: extstatefulset.StatefulSetLogErrorCountCheckActionId, targetType: extstatefulset.StatefulSetTargetType, attribute: "k8s.statefulset", workload: stsName, expectedPods: int(replicas)},
		{name: "daemonset", actionId: extdaemonset.DaemonSetLogErrorCountCheckActionId, targetType: extdaemonset.DaemonSetTargetType, attribute: "k8s.daemonset", workload: dsName, expectedPods: len(nodes.Items)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				pods, err := m.ListPods(ctx, "default", "app="+tt.workload)
				require.NoError(c, err)
				require.Len(c, pods, tt.expectedPods)
				for _, pod := range pods {
					assert.Equal(c, corev1.PodRunning, pod.Status.Phase)
				}
			}, 2*time.Minute, time.Second)

			_, err := e2e.PollForTarget(ctx, e, tt.targetType, func(target discovery_kit_api.Target) bool {
				return e2e.HasAttribute(target, tt.attribute, tt.workload)
			})
			require.NoError(t, err)

			config := struct {
				Duration      int    `json:"duration"`
				CheckMode     string `json:"checkMode"`
				MaxErrorCount int    `json:"maxErrorCount"`
			}{Duration: 8_000, CheckMode: "podErrorsExceeded", MaxErrorCount: 1_000}
			action, err := e.RunAction(tt.actionId, &action_kit_api.Target{
				Name: tt.workload,
				Attributes: map[string][]string{
					"k8s.cluster-name": {"e2e-cluster"},
					"k8s.namespace":    {"default"},
					tt.attribute:       {tt.workload},
				},
			}, config, nil)
			defer func() { _ = action.Cancel() }()
			require.NoError(t, err)
			require.NoError(t, action.Wait())

			errorsPerPod := map[string]float64{}
			for _, metric := range action.Metrics() {
				if metric.Name != nil && *metric.Name == extcommon.LogErrorCountMetricName {
					assert.Equal(t, tt.workload, metric.Metric[tt.attribute])
					errorsPerPod[metric.Metric["k8s.pod.name"]] = metric.Value
				}
			}
			require.Len(t, errorsPerPod, tt.expectedPods)
			for pod, count := range errorsPerPod {
				assert.GreaterOrEqual(t, count, float64(4), "pod %s should have logged errors during the step", pod)
			}
		})
	}
}

func testLogErrorCountCheckVolumeBudget(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testLogErrorCountCheckVolumeBudget")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// A pod flooding its log with 1 KiB lines at about 4 MB/s. An unthrottled flood writes hundreds of MB/s with
	// containerd, so the current log file grows to gigabytes before the kubelet rotates it; the kubelet scans the file
	// from its start to the sinceTime of a stream and never reaches it, so the stream delivers nothing.
	floodName := "log-error-flood"
	one := int32(1)
	flood, _, err := m.CreateDeployment(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: floodName, Labels: map[string]string{"app": floodName}},
		Spec: appsv1.DeploymentSpec{
			Replicas: &one,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": floodName}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": floodName}},
				Spec: corev1.PodSpec{
					TerminationGracePeriodSeconds: new(int64(1)),
					Containers: []corev1.Container{{
						Name:    "app",
						Image:   "busybox:1.36",
						Command: []string{"sh", "-c", `line="ERROR $(head -c 1000 /dev/zero | tr '\0' x)"; while :; do yes "$line" | head -n 400; sleep 0.1; done`},
					}},
				},
			},
		},
	})
	require.NoError(t, err)
	defer func() { _ = m.DeleteDeployment(flood) }()
	_, err = e2e.PollForTarget(ctx, e, extdeployment.DeploymentTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.deployment", floodName)
	})
	require.NoError(t, err)

	config := struct {
		Duration  int    `json:"duration"`
		CheckMode string `json:"checkMode"`
	}{Duration: 25_000, CheckMode: "none"}
	action, err := e.RunAction(extdeployment.DeploymentLogErrorCountCheckActionId, &action_kit_api.Target{
		Name: floodName,
		Attributes: map[string][]string{
			"k8s.cluster-name": {"e2e-cluster"},
			"k8s.namespace":    {"default"},
			"k8s.deployment":   {floodName},
		},
	}, config, nil)
	defer func() { _ = action.Cancel() }()
	require.NoError(t, err)
	require.NoError(t, action.Wait(), "exceeding the budget must not fail the step")

	budgetWarnings := 0
	for _, message := range action.Messages() {
		if strings.Contains(message.Message, "log volume budget of "+e2eLogBudgetMiBPerSecond+" MiB/s") {
			budgetWarnings++
		}
	}
	assert.Equal(t, 1, budgetWarnings, "the step should report once that it stopped counting")

	// counting stopped: the error count doesn't grow anymore after the budget was exceeded
	var counts []float64
	for _, metric := range action.Metrics() {
		if metric.Name != nil && *metric.Name == extcommon.LogErrorCountMetricName {
			counts = append(counts, metric.Value)
		}
	}
	require.GreaterOrEqual(t, len(counts), 5)
	assert.Greater(t, counts[len(counts)-1], float64(0))
	assert.Equal(t, counts[len(counts)-3], counts[len(counts)-1], "counts should be frozen at the end of the step")

	// with a threshold, incomplete counts can't let the check pass
	thresholdConfig := struct {
		Duration      int    `json:"duration"`
		CheckMode     string `json:"checkMode"`
		MaxErrorCount int    `json:"maxErrorCount"`
	}{Duration: 20_000, CheckMode: "totalErrorsExceeded", MaxErrorCount: 1_000_000_000}
	thresholdAction, err := e.RunAction(extdeployment.DeploymentLogErrorCountCheckActionId, &action_kit_api.Target{
		Name: floodName,
		Attributes: map[string][]string{
			"k8s.cluster-name": {"e2e-cluster"},
			"k8s.namespace":    {"default"},
			"k8s.deployment":   {floodName},
		},
	}, thresholdConfig, nil)
	defer func() { _ = thresholdAction.Cancel() }()
	require.NoError(t, err)
	err = thresholdAction.Wait()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can't be verified")
}

func testSetImage(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	log.Info().Msg("Starting testSetImage")
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Second)
	defer cancel()

	// Start Deployment with 2 pods
	nginx := e2e.NginxDeployment{Minikube: m}
	err := nginx.Deploy("nginx-test-set-image")
	require.NoError(t, err, "failed to create deployment")
	defer func() { _ = nginx.Delete() }()
	assert.Len(t, nginx.Pods, 2)

	var distinctPodNames = make(map[string]string)

	// Check if node discovery is working and listing 2 pods
	target, err := e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, "nginx-test-set-image-") {
				distinctPodNames[pod] = pod
			}
		}
		return len(distinctPodNames) == 2
	})

	require.NoError(t, err)

	// Set image
	config := struct {
		Duration      int    `json:"duration"`
		Image         string `json:"image"`
		ContainerName string `json:"container_name"`
	}{
		Duration:      120000,
		Image:         "registry.k8s.io/pause:3.9",
		ContainerName: "nginx",
	}

	action, err := e.RunAction(
		extdeployment.SetImageActionId,
		&action_kit_api.Target{
			Name: target.Id,
			Attributes: map[string][]string{
				"k8s.namespace":      {"default"},
				"k8s.deployment":     {"nginx-test-set-image"},
				"k8s.container.name": {"nginx"},
			},
		}, config, nil)

	defer func() { _ = action.Cancel() }()

	require.NoError(t, err)

	newDistinctPodNames := make(map[string]string)
	httpdPodsCount := 0

	// Verify creation of new pods
	_, err = e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, "nginx-test-set-image-") {
				_, ok := distinctPodNames[pod]

				if !ok {
					newDistinctPodNames[pod] = pod
				}
			}
		}

		return len(newDistinctPodNames) == 2
	})

	require.NoError(t, err)

	// Verify new pods have the new image
	for _, pod := range newDistinctPodNames {
		podMeta := metav1.ObjectMeta{
			Name:      pod,
			Namespace: "default",
		}

		p, err := m.GetPod(podMeta.GetObjectMeta())
		require.NoError(t, err)

		containers := p.Spec.Containers

		for _, container := range containers {
			if container.Name == "nginx" && container.Image == "registry.k8s.io/pause:3.9" {
				httpdPodsCount++
			}
		}
	}

	assert.Equal(t, httpdPodsCount, 2)
}

func testHAProxyIngressDiscovery(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testHAProxyIngressDiscovery because it is using role binding, and is therefore not supported")
		return
	}
	log.Info().Msg("Starting testHAProxyIngressDiscovery")
	const haproxyControllerNamespace = "haproxy-controller"
	ctx, cancel := context.WithTimeout(context.Background(), 1800*time.Second)
	defer cancel()

	// Initialize NGINX Ingress Controller and test resources
	haproxyService, testAppName, _, appDeployment, appService, appIngress := initHAProxyIngress(t, m, e, ctx, haproxyControllerNamespace)
	defer func() {
		_ = m.DeleteDeployment(appDeployment)
		_ = m.DeleteService(appService)
		_ = m.DeleteIngress(appIngress)
		cleanupHAProxyIngress(m, haproxyControllerNamespace)
	}()

	// Test that we can find the NGINX Ingress target
	haproxy, err := e2e.PollForTarget(ctx, e, extingress.HAProxyIngressTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.ingress", testAppName)
	})
	require.NoError(t, err)
	assert.Equal(t, haproxy.TargetType, extingress.HAProxyIngressTargetType)
	assert.Equal(t, haproxy.Attributes["k8s.ingress"][0], testAppName)
	assert.Contains(t, haproxy.Attributes["k8s.ingress.controller"][0], "haproxy")
	assert.Equal(t, haproxy.Attributes["k8s.ingress.class"][0], "haproxy")

	// Verify the application is accessible HAProxy NGINX Ingress
	err = checkStatusCode(t, m, haproxyService, "/", 200)
	require.NoError(t, err)
	log.Info().Msg("Application is accessible through HAProxy Ingress")
}

func testHAProxyDelayTraffic(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testHAProxyDelayTraffic because it is using role binding, and is therefore not supported")
		return
	}
	log.Info().Msg("Starting testHAProxyDelayTraffic")
	const haProxyControllerNamespace = "haproxy-controller"
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	// Initialize HAProxy and test resources
	haProxyService, testAppName, ingressTarget, nginxDeployment, appService, appIngress := initHAProxyIngress(t, m, e, ctx, haProxyControllerNamespace)
	defer func() {
		_ = m.DeleteDeployment(nginxDeployment)
		_ = m.DeleteService(appService)
		_ = m.DeleteIngress(appIngress)

		cleanupHAProxyIngress(m, haProxyControllerNamespace)
	}()

	// Measure baseline latency
	baselineLatency, err := measureRequestLatency(m, haProxyService, testAppName+".local")
	require.NoError(t, err)
	log.Info().Msgf("Baseline latency: %v", baselineLatency)

	// Define delay parameters
	delayMs := 500
	tests := []struct {
		name                 string
		responseDelay        int
		conditionPathPattern string
		conditionHttpMethod  string
		conditionHttpHeader  []any
		requestPath          string
		requestHeaders       map[string]string
		requestMethod        string
		wantedDelay          bool
	}{
		{
			name:                 "should delay traffic for the specified path",
			requestPath:          "/",
			conditionPathPattern: "/",
			responseDelay:        delayMs,
			wantedDelay:          true,
		},
		{
			name:                 "should not delay traffic for mismatched path",
			requestPath:          "/",
			conditionPathPattern: "/api",
			responseDelay:        delayMs,
			wantedDelay:          false,
		},
		{
			name:                "should delay traffic for specified HTTP method",
			requestPath:         "/",
			responseDelay:       delayMs,
			conditionHttpMethod: "GET",
			wantedDelay:         true,
		},
		{
			name:                "should not delay traffic for mismatched HTTP method",
			requestPath:         "/",
			conditionHttpMethod: "POST",
			wantedDelay:         false,
		},
		{
			name:        "should delay traffic for specified HTTP header",
			requestPath: "/",
			requestHeaders: map[string]string{
				"User-Agent": "Mozilla/5.0",
			},
			conditionHttpHeader: []any{
				map[string]any{"key": "User-Agent", "value": "Mozilla.*"},
			},
			responseDelay: delayMs,
			wantedDelay:   true,
		},
		{
			name:        "should not delay traffic for mismatched HTTP header",
			requestPath: "/",
			requestHeaders: map[string]string{
				"User-Agent": "Chrome/90.0",
			},
			responseDelay: delayMs,
			conditionHttpHeader: []any{
				map[string]any{"key": "User-Agent", "value": "Mozilla.*"},
			},
			wantedDelay: false,
		},
		{
			name:          "should delay traffic for combined conditions (all match)",
			requestPath:   "/",
			requestMethod: "GET",
			requestHeaders: map[string]string{
				"Content-Type": "application/json",
			},
			responseDelay:        delayMs,
			conditionPathPattern: "/",
			conditionHttpMethod:  "GET",
			conditionHttpHeader: []any{
				map[string]any{"key": "Content-Type", "value": "application/json"},
			},
			wantedDelay: true,
		},
		{
			name:          "should not delay traffic for combined conditions (one mismatch)",
			requestPath:   "/",
			requestMethod: "GET", // Mismatch - config requires POST
			requestHeaders: map[string]string{
				"Content-Type": "application/json",
			},
			responseDelay:        delayMs,
			conditionPathPattern: ".*",
			conditionHttpMethod:  "POST",
			conditionHttpHeader: []any{
				map[string]any{"key": "Content-Type", "value": "application/json"},
			},
			wantedDelay: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Apply delay traffic action
			config := struct {
				Duration             int    `json:"duration"`
				ResponseDelay        int    `json:"responseDelay"`
				ConditionPathPattern string `json:"conditionPathPattern,omitempty"`
				ConditionHttpMethod  string `json:"conditionHttpMethod,omitempty"`
				ConditionHttpHeader  []any  `json:"conditionHttpHeader,omitempty"`
			}{
				Duration:             30000,
				ResponseDelay:        tt.responseDelay,
				ConditionPathPattern: tt.conditionPathPattern,
				ConditionHttpMethod:  tt.conditionHttpMethod,
				ConditionHttpHeader:  tt.conditionHttpHeader,
			}

			log.Info().Msgf("Applying delay of %dms to path %s", tt.responseDelay, tt.conditionPathPattern)
			action, err := e.RunAction(extingress.HAProxyDelayTrafficActionId, ingressTarget, config, nil)
			require.NoError(t, err)
			defer func() { _ = action.Cancel() }()

			// Poll for expected latency instead of fixed sleep
			var delayedLatency time.Duration
			if tt.wantedDelay {
				minExpectedLatency := baselineLatency + time.Duration(delayMs-50)*time.Millisecond // -50ms tolerance
				delayedLatency, err = pollForLatencyCondition(m, haProxyService, testAppName+".local",
					tt.requestPath, tt.requestMethod, tt.requestHeaders,
					func(d time.Duration) bool { return d >= minExpectedLatency },
					10*time.Second)
				require.NoError(t, err)
				log.Info().Msgf("Latency during delay test: %v", delayedLatency)
				maxExpectedLatency := baselineLatency + time.Duration(delayMs+200)*time.Millisecond // +200ms tolerance for overhead
				assert.GreaterOrEqual(t, delayedLatency, minExpectedLatency, "Latency should increase by approximately the configured delay")
				assert.LessOrEqual(t, delayedLatency, maxExpectedLatency, "Latency should not be much higher than expected")
			} else {
				maxExpectedLatency := baselineLatency + 100*time.Millisecond
				delayedLatency, err = pollForLatencyCondition(m, haProxyService, testAppName+".local",
					tt.requestPath, tt.requestMethod, tt.requestHeaders,
					func(d time.Duration) bool { return d <= maxExpectedLatency },
					10*time.Second)
				require.NoError(t, err)
				log.Info().Msgf("Latency during delay test: %v", delayedLatency)
				assert.LessOrEqual(t, delayedLatency, maxExpectedLatency, "Latency should not increase significantly")
			}

			// Cancel the action
			require.NoError(t, action.Cancel())

			// Poll for latency to return to normal after cancellation
			maxExpectedAfterLatency := baselineLatency + 100*time.Millisecond
			afterLatency, err := pollForLatencyCondition(m, haProxyService, testAppName+".local",
				tt.requestPath, tt.requestMethod, tt.requestHeaders,
				func(d time.Duration) bool { return d <= maxExpectedAfterLatency },
				10*time.Second)
			require.NoError(t, err)
			log.Info().Msgf("Latency after cancellation: %v", afterLatency)
			assert.LessOrEqual(t, afterLatency, maxExpectedAfterLatency, "Latency should return to normal after cancellation")
		})
	}
}

func cleanupHAProxyIngress(m *e2e.Minikube, haProxyControllerNamespace string) {
	_ = exec.Command("helm", "uninstall", "haproxy-ingress", "--namespace", "--kube-context", m.Profile, haProxyControllerNamespace).Run() //NOSONAR go:S4036
}

func testHAProxyBlockTraffic(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testHAProxyBlockTraffic because it is using role binding, and is therefore not supported")
		return
	}
	log.Info().Msg("Starting testHAProxyBlockTraffic")
	const haProxyControllerNamespace = "haproxy-controller"
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	// Initialize HAProxy and test resources
	haProxyService, _, ingressTarget, nginxDeployment, appService, appIngress := initHAProxyIngress(t, m, e, ctx, haProxyControllerNamespace)
	defer func() {
		_ = m.DeleteDeployment(nginxDeployment)
		_ = m.DeleteService(appService)
		_ = m.DeleteIngress(appIngress)

		cleanupHAProxyIngress(m, haProxyControllerNamespace)
	}()

	// Service should be reachable via haproxy service
	err := checkStatusCode(t, m, haProxyService, "/", 200)
	require.NoError(t, err)
	log.Info().Msgf("App is available")

	// Define delay parameters
	tests := []struct {
		name                 string
		testPath             string
		responseStatusCode   int
		conditionPathPattern string
		conditionHttpMethod  string
		conditionHttpHeader  []any
		requestHeaders       map[string]string
		wantedBlock          bool
	}{
		{
			name:                 "should block traffic for the specified path",
			testPath:             "/",
			conditionPathPattern: "/",
			responseStatusCode:   503,
			wantedBlock:          true,
		},
		{
			name:                 "should block traffic for a specific endpoint",
			testPath:             "/",
			conditionPathPattern: "/api",
			responseStatusCode:   200,
			wantedBlock:          false, // We're requesting /, so /api block shouldn't affect us
		},
		{
			name:                "should block traffic for a http method",
			testPath:            "/",
			conditionHttpMethod: "GET",
			responseStatusCode:  503,
			wantedBlock:         true,
		},
		{
			name:                "should not block traffic for a http method",
			testPath:            "/",
			conditionHttpMethod: "DELETE",
			responseStatusCode:  200,
			wantedBlock:         false, // We're requesting DELETE, so / block shouldn't affect us
		},
		{
			name:                 "should block traffic for a http method and path",
			testPath:             "/",
			conditionHttpMethod:  "GET",
			conditionPathPattern: "/",
			responseStatusCode:   501,
			wantedBlock:          true,
		},
		{
			name:                 "should not block traffic for a http method and path",
			testPath:             "/",
			conditionHttpMethod:  "DELETE",
			conditionPathPattern: "/",
			responseStatusCode:   200,
			wantedBlock:          false, // We're requesting DELETE, so / block shouldn't affect us
		},
		{
			name:     "should block traffic for a specific header",
			testPath: "/",
			conditionHttpHeader: []any{
				map[string]any{"key": "User-Agent", "value": "Mozilla.*"},
			},
			requestHeaders:     map[string]string{"User-Agent": "Mozilla/5.0"},
			responseStatusCode: 501,
			wantedBlock:        true,
		},
		{
			name:                 "should block traffic with combined header and path conditions",
			testPath:             "/",
			conditionPathPattern: "/",
			conditionHttpHeader: []any{
				map[string]any{"key": "Content-Type", "value": "application/json"},
			},
			requestHeaders:     map[string]string{"Content-Type": "application/json"},
			responseStatusCode: 451,
			wantedBlock:        true,
		},
		{
			name:     "should not block traffic when header doesn't match",
			testPath: "/",
			conditionHttpHeader: []any{
				map[string]any{"key": "X-Test-Header", "value": "specific-value"},
			},
			requestHeaders:     map[string]string{"X-Test-Header": "other-value"},
			responseStatusCode: 200,
			wantedBlock:        false, // We're not sending X-Test-Header
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Apply delay traffic action
			config := struct {
				Duration             int    `json:"duration"`
				ResponseStatusCode   int    `json:"responseStatusCode"`
				ConditionPathPattern string `json:"conditionPathPattern"`
				ConditionHttpMethod  string `json:"conditionHttpMethod"`
				ConditionHttpHeader  []any  `json:"conditionHttpHeader"`
			}{
				Duration:             30000,
				ResponseStatusCode:   tt.responseStatusCode,
				ConditionPathPattern: tt.conditionPathPattern,
				ConditionHttpMethod:  tt.conditionHttpMethod,
				ConditionHttpHeader:  tt.conditionHttpHeader,
			}

			log.Info().Msgf("Applying block to path %s", tt.conditionPathPattern)
			action, err := e.RunAction(extingress.HAProxyBlockTrafficActionId, ingressTarget, config, nil)
			require.NoError(t, err)
			defer func() { _ = action.Cancel() }()

			// Verify block
			expectedStatusCode := tt.responseStatusCode
			if expectedStatusCode == 0 {
				if tt.wantedBlock {
					log.Error().Msgf("Expected status code not found for path %s", tt.testPath)
					t.Fail()
				} else {
					expectedStatusCode = 200
				}
			}

			// Use the combined checkStatusCode function with optional headers
			if tt.conditionHttpHeader != nil {
				err = checkStatusCode(t, m, haProxyService, tt.testPath, expectedStatusCode, tt.requestHeaders)
			} else {
				err = checkStatusCode(t, m, haProxyService, tt.testPath, expectedStatusCode)
			}

			require.NoError(t, err)
			if tt.wantedBlock {
				log.Info().Msgf("Path %s is blocked with status %d as expected", tt.testPath, expectedStatusCode)
			} else {
				log.Info().Msgf("Path %s is not blocked, received status 200 as expected", tt.testPath)
			}

			// Cancel the action
			require.NoError(t, action.Cancel())

			// Verify service is not blocked anymore
			err = checkStatusCode(t, m, haProxyService, "/", 200)
			require.NoError(t, err, "Service should not be blocked anymore")
		})
	}
}

func initHAProxyIngress(t *testing.T, m *e2e.Minikube, e *e2e.Extension, ctx context.Context, namespace string) (*corev1.Service, string, *action_kit_api.Target, metav1.Object, metav1.Object, metav1.Object) {
	// Step 1: Deploy HAProxy Ingress Controller
	log.Info().Msg("Deploying HAProxy Ingress Controller")
	out, err := exec.Command("helm", "repo", "add", "haproxytech", "https://haproxytech.github.io/helm-charts").CombinedOutput() //NOSONAR go:S4036
	require.NoError(t, err, "Failed to add HAProxy Helm repo: %s", out)
	out, err = exec.Command("helm", "repo", "update").CombinedOutput() //NOSONAR go:S4036
	require.NoError(t, err, "Failed to update Helm repos: %s", out)
	// Pinned to chart 1.54.4 (controller 3.2.19): controller 3.4.0 dropped support for config snippets, which the HAProxy actions rely on
	out, err = exec.Command("helm", "upgrade", "--install", "haproxy-ingress", "haproxytech/kubernetes-ingress", "--version", "1.54.4", "--create-namespace", "--namespace", namespace, "--kube-context", m.Profile, "--set", "controller.service.type=NodePort").CombinedOutput() //NOSONAR go:S4036
	require.NoError(t, err, "Failed to deploy HAProxy Ingress Controller: %s", out)

	// Wait for HAProxy ingress controller to be ready
	log.Info().Msg("Waiting for HAProxy Ingress Controller to be ready")
	err = waitForHAProxyIngressController(m, ctx, namespace)
	require.NoError(t, err)

	// Step 2: Create a test deployment with service
	log.Info().Msg("Creating test deployment")
	testAppName := "haproxy-delay-test"

	// Create deployment
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testAppName,
			Namespace: "default",
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: new(int32(1)),
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app": testAppName,
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": testAppName,
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "nginx",
							Image: "nginx:stable-alpine",
							Ports: []corev1.ContainerPort{
								{
									ContainerPort: 80,
								},
							},
						},
					},
				},
			},
		},
	}
	nginxDeployment, _, err := m.CreateDeployment(deployment)
	require.NoError(t, err)

	service := acorev1.Service(testAppName, "default").
		WithLabels(map[string]string{
			"app": testAppName,
		}).
		WithSpec(acorev1.ServiceSpec().
			WithSelector(map[string]string{
				"app": testAppName,
			}).
			WithPorts(acorev1.ServicePort().
				WithPort(80).
				WithTargetPort(intstr.FromInt32(80)),
			),
		)

	appService, err := m.CreateService(service)
	require.NoError(t, err)

	// Step 3: Create ingress resource
	log.Info().Msg("Creating ingress resource")
	ingress := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testAppName,
			Namespace: "default",
		},
		Spec: networkingv1.IngressSpec{
			IngressClassName: new("haproxy"),
			Rules: []networkingv1.IngressRule{
				{
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: &networkingv1.HTTPIngressRuleValue{
							Paths: []networkingv1.HTTPIngressPath{
								{
									Path:     "/",
									PathType: new(networkingv1.PathTypePrefix),
									Backend: networkingv1.IngressBackend{
										Service: &networkingv1.IngressServiceBackend{
											Name: testAppName,
											Port: networkingv1.ServiceBackendPort{
												Number: 80,
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	appIngress, err := m.CreateIngress(ingress)
	require.NoError(t, err)

	// Get HAProxy Ingress target
	log.Info().Msg("Finding HAProxy Ingress target")
	var ingressTarget *action_kit_api.Target
	discoveryTarget, err := e2e.PollForTarget(ctx, e, extingress.HAProxyIngressTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.ingress", testAppName)
	})
	require.NoError(t, err, "Failed to find HAProxy ingress target")
	ingressTarget = &action_kit_api.Target{
		Attributes: discoveryTarget.Attributes,
	}

	// Find HAProxy Service
	log.Info().Msg("Finding HAProxy Service")
	haProxyServiceName, err := findServiceNameInNamespace(m, namespace)
	require.NoError(t, err, "Failed to find HAProxy service")
	// Measure baseline latency
	log.Info().Msg("Measuring baseline latency")
	haProxyService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      haProxyServiceName,
			Namespace: namespace,
		},
	}

	return haProxyService, testAppName, ingressTarget, nginxDeployment, appService, appIngress
}

func waitForHAProxyIngressController(m *e2e.Minikube, ctx context.Context, namespace string) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			pods, err := m.GetClient().CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
			if err != nil {
				log.Error().Err(err).Msgf("Failed to check HAProxy controller status in namespace %s", namespace)
				continue
			}

			for _, pod := range pods.Items {
				for _, containerStatus := range pod.Status.ContainerStatuses {
					if containerStatus.Ready && pod.Status.Phase == corev1.PodRunning {
						log.Info().Msgf("HAProxy controller is ready in namespace %s", namespace)
						return nil
					}
				}
			}
			log.Info().Msgf("Waiting for HAProxy controller in namespace %s to be ready...", namespace)
		}
	}
}

func findServiceNameInNamespace(m *e2e.Minikube, namespace string) (string, error) {
	services, err := m.GetClient().CoreV1().Services(namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		log.Error().Err(err).Msg("Failed to get service name")
		return "", err
	}
	if len(services.Items) == 0 {
		return "", fmt.Errorf("no services found in namespace %s", namespace)
	}
	return services.Items[0].Name, nil
}

// Helper function to measure request latency with optional HTTP method and headers
// If path is empty, "/" will be used
// If method is empty, "GET" will be used
func measureRequestLatency(m *e2e.Minikube, service metav1.Object, hostname string, path ...string) (time.Duration, error) {
	requestPath := "/"
	if len(path) > 0 && path[0] != "" {
		requestPath = path[0]
	}

	return measureRequestLatencyWithOptions(m, service, hostname, requestPath, "", nil)
}

// Helper function to measure request latency with custom HTTP method and headers
func measureRequestLatencyWithOptions(m *e2e.Minikube, service metav1.Object, hostname, path, method string, headers map[string]string) (time.Duration, error) {
	var (
		maxRetries = 8
		baseDelay  = 500 * time.Millisecond
	)

	if method == "" {
		method = "GET" // Default to GET if not specified
	}

	if path == "" {
		path = "/" // Default to root path if not specified
	}

	var diff time.Duration
	for attempt := 1; attempt <= maxRetries; attempt++ {
		client, err2 := m.NewRestClientForService(service)
		if err2 != nil {
			log.Error().Err(err2).Msg("Failed to create REST client")
			if attempt == maxRetries {
				return 0, err2
			}
			time.Sleep(baseDelay * (1 << (attempt - 1)))
			continue
		}
		defer client.Close()

		// Set host header
		client.SetHeader("Host", hostname)

		// Set custom headers if provided
		for k, v := range headers {
			client.SetHeader(k, v)
		}

		// Prepare request
		request := client.R()

		// Make request with specified method
		startTime := time.Now()
		var resp *resty.Response
		var err error

		switch strings.ToUpper(method) {
		case "GET":
			resp, err = request.Get(path)
		case "POST":
			resp, err = request.Post(path)
		case "PUT":
			resp, err = request.Put(path)
		case "DELETE":
			resp, err = request.Delete(path)
		case "PATCH":
			resp, err = request.Patch(path)
		default:
			resp, err = request.Execute(method, path)
		}

		endTime := time.Now()
		if err != nil {
			log.Error().Err(err).Msgf("Failed to make %s request", method)
			if attempt == maxRetries {
				return 0, err
			}
			time.Sleep(baseDelay * (1 << (attempt - 1)))
			continue
		}
		diff = endTime.Sub(startTime)
		log.Info().Msgf("%s request to %s took %v (status: %d)", method, path, diff, resp.StatusCode())
		return diff, nil
	}
	return 0, fmt.Errorf("failed to measure request latency after %d attempts", maxRetries)
}

func checkStatusCode(t *testing.T, m *e2e.Minikube, service metav1.Object, path string, expectedStatusCode int, headers ...map[string]string) error {
	var (
		maxRetries = 8
		baseDelay  = 500 * time.Millisecond
	)

	// Check if headers are provided
	var requestHeaders map[string]string
	if len(headers) > 0 {
		requestHeaders = headers[0]
	}

	hasHeaders := len(requestHeaders) > 0

	for attempt := 1; attempt <= maxRetries; attempt++ {
		client, err := m.NewRestClientForService(service)
		if err != nil {
			log.Error().Err(err).Msg("Failed to create REST client")
			if attempt == maxRetries {
				return err
			}
			time.Sleep(baseDelay * (1 << (attempt - 1)))
			continue
		}
		defer client.Close()

		// Create request and add headers if provided
		request := client.R()
		if hasHeaders {
			for name, value := range requestHeaders {
				request.SetHeader(name, value)
			}
		}

		response, err := request.Get(path)
		if err != nil {
			log.Error().Err(err).Msg("Failed to make request")
			if attempt == maxRetries {
				return err
			}
			time.Sleep(baseDelay * (1 << (attempt - 1)))
			continue
		}

		if response.StatusCode() != expectedStatusCode {
			if hasHeaders {
				log.Error().Msgf("Expected status code %d, got %d with headers %v",
					expectedStatusCode, response.StatusCode(), requestHeaders)
			} else {
				log.Error().Msgf("Expected status code %d, got %d",
					expectedStatusCode, response.StatusCode())
			}

			if attempt == maxRetries {
				return fmt.Errorf("expected status code %d, got %d", expectedStatusCode, response.StatusCode())
			}
			time.Sleep(baseDelay * (1 << (attempt - 1)))
			continue
		}

		// Customize assertion message based on whether headers are used
		if hasHeaders {
			assert.Equal(t, expectedStatusCode, response.StatusCode(),
				"Expected status code %d, got %d with headers %v", expectedStatusCode, response.StatusCode(), requestHeaders)
			log.Info().Msgf("Request with headers %v returned status code %d as expected", requestHeaders, response.StatusCode())
		} else {
			assert.Equal(t, expectedStatusCode, response.StatusCode(),
				"Expected status code %d, got %d", expectedStatusCode, response.StatusCode())
			log.Info().Msgf("Request returned status code %d", response.StatusCode())
		}

		return nil
	}

	return fmt.Errorf("failed to get expected status code after %d attempts", maxRetries)
}

// pollForLatencyCondition polls until the measured latency satisfies the given condition or timeout.
// Returns the last measured latency (even if condition was not met, so callers can assert).
func pollForLatencyCondition(m *e2e.Minikube, service metav1.Object, hostname, path, method string, headers map[string]string, condition func(time.Duration) bool, timeout time.Duration) (time.Duration, error) {
	deadline := time.Now().Add(timeout)
	var lastLatency time.Duration
	var lastErr error
	for {
		lastLatency, lastErr = measureRequestLatencyWithOptions(m, service, hostname, path, method, headers)
		if lastErr == nil && condition(lastLatency) {
			return lastLatency, nil
		}
		if time.Now().After(deadline) {
			if lastErr != nil {
				return 0, fmt.Errorf("timed out waiting for latency condition: %w", lastErr)
			}
			return lastLatency, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
}

//go:fix inline
func int32Ptr(i int32) *int32 {
	return new(i)
}

//go:fix inline
func pathTypePtr(pathType networkingv1.PathType) *networkingv1.PathType {
	return new(pathType)
}

func testNginxIngressDiscovery(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testNginxIngressDiscovery because it is using role binding, and is therefore not supported")
		return
	}
	log.Info().Msg("Starting testNginxIngressDiscovery")
	const nginxControllerNamespace = "nginx-controller"
	ctx, cancel := context.WithTimeout(context.Background(), 1800*time.Second)
	defer cancel()

	// Initialize NGINX Ingress Controller and test resources
	nginxService, testAppName, _, appDeployment, appService, appIngress := initNginxIngress(t, m, e, ctx, nginxControllerNamespace, "", "")
	defer func() {
		_ = m.DeleteDeployment(appDeployment)
		_ = m.DeleteService(appService)
		_ = m.DeleteIngress(appIngress)
		cleanupNginxIngress(m, nginxControllerNamespace)
	}()

	// Test that we can find the NGINX Ingress target
	nginx, err := e2e.PollForTarget(ctx, e, extingress.NginxIngressTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.ingress", testAppName)
	})
	require.NoError(t, err)
	assert.Equal(t, nginx.TargetType, extingress.NginxIngressTargetType)
	assert.Equal(t, nginx.Attributes["k8s.ingress"][0], testAppName)
	assert.Contains(t, nginx.Attributes["k8s.ingress.controller"][0], "ingress-nginx")
	assert.Equal(t, nginx.Attributes["k8s.ingress.class"][0], "nginx-steadybit")

	// Verify the application is accessible through NGINX Ingress
	err = checkStatusCode(t, m, nginxService, "/", 200)
	require.NoError(t, err)
	log.Info().Msg("Application is accessible through NGINX Ingress")
}

func testNginxBlockTraffic(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testNginxBlockTraffic because it is using role binding, and is therefore not supported")
		return
	}
	log.Info().Msg("Starting testNginxBlockTraffic")
	const nginxControllerNamespace = "nginx-controller"
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	// Initialize NGINX Ingress Controller and test resources
	nginxService, _, ingressTarget, appDeployment, appService, appIngress := initNginxIngress(t, m, e, ctx, nginxControllerNamespace, "", "")
	defer func() {
		_ = m.DeleteDeployment(appDeployment)
		_ = m.DeleteService(appService)
		_ = m.DeleteIngress(appIngress)
		cleanupNginxIngress(m, nginxControllerNamespace)
	}()
	// Verify the application is accessible before starting tests
	err := checkStatusCode(t, m, nginxService, "/", 200)
	require.NoError(t, err)
	log.Info().Msg("Application is accessible through NGINX Ingress before tests")

	// Define test cases
	tests := []struct {
		name                 string
		testPath             string
		responseStatusCode   int
		conditionPathPattern string
		conditionHttpMethod  string
		conditionHttpHeader  []any
		requestHeaders       map[string]string
		isEnterpriseNginx    bool
		wantedBlock          bool
	}{
		{
			name:                 "should block traffic for the specified path",
			testPath:             "/",
			conditionPathPattern: "/",
			responseStatusCode:   503,
			wantedBlock:          true,
		},
		{
			name:                 "should block traffic for a specific endpoint",
			testPath:             "/",
			conditionPathPattern: "/api",
			responseStatusCode:   200,
			wantedBlock:          false, // We're requesting /, so /api block shouldn't affect us
		},
		{
			name:                "should block traffic for a http method",
			testPath:            "/",
			conditionHttpMethod: "GET",
			responseStatusCode:  503,
			wantedBlock:         true,
		},
		{
			name:                "should not block traffic for a http method",
			testPath:            "/",
			conditionHttpMethod: "DELETE",
			responseStatusCode:  200,
			wantedBlock:         false, // We're requesting DELETE, so / block shouldn't affect us
		},
		{
			name:                 "should block traffic for a http method and path",
			testPath:             "/",
			conditionHttpMethod:  "GET",
			conditionPathPattern: "/",
			responseStatusCode:   501,
			wantedBlock:          true,
		},
		{
			name:                 "should not block traffic for a http method and path",
			testPath:             "/",
			conditionHttpMethod:  "DELETE",
			conditionPathPattern: "/",
			responseStatusCode:   200,
			wantedBlock:          false, // We're requesting DELETE, so / block shouldn't affect us
		},
		{
			name:     "should block traffic for a specific header",
			testPath: "/",
			conditionHttpHeader: []any{
				map[string]any{"key": "User-Agent", "value": "Mozilla.*"},
			},
			requestHeaders:     map[string]string{"User-Agent": "Mozilla/5.0"},
			responseStatusCode: 501,
			wantedBlock:        true,
		},
		{
			name:                 "should block traffic with combined header and path conditions",
			testPath:             "/",
			conditionPathPattern: "/",
			conditionHttpHeader: []any{
				map[string]any{"key": "Content-Type", "value": "application/json"},
			},
			requestHeaders:     map[string]string{"Content-Type": "application/json"},
			responseStatusCode: 451,
			wantedBlock:        true,
		},
		{
			name:     "should not block traffic when header doesn't match",
			testPath: "/",
			conditionHttpHeader: []any{
				map[string]any{"key": "X-Test-Header", "value": "specific-value"},
			},
			requestHeaders:     map[string]string{"X-Test-Header": "other-value"},
			responseStatusCode: 200,
			wantedBlock:        false, // We're not sending X-Test-Header
		},
		{
			name:                 "should block traffic with combined conditions",
			testPath:             "/",
			conditionPathPattern: "/",
			conditionHttpHeader: []any{
				map[string]any{"key": "Content-Type", "value": "application/json"},
			},
			requestHeaders:     map[string]string{"Content-Type": "application/json"},
			responseStatusCode: 451,
			wantedBlock:        true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Apply block traffic action
			config := struct {
				Duration             int    `json:"duration"`
				ResponseStatusCode   int    `json:"responseStatusCode"`
				ConditionPathPattern string `json:"conditionPathPattern"`
				ConditionHttpMethod  string `json:"conditionHttpMethod"`
				ConditionHttpHeader  []any  `json:"conditionHttpHeader"`
				IsEnterpriseNginx    bool   `json:"isEnterpriseNginx"`
			}{
				Duration:             30000,
				ResponseStatusCode:   tt.responseStatusCode,
				ConditionPathPattern: tt.conditionPathPattern,
				ConditionHttpMethod:  tt.conditionHttpMethod,
				ConditionHttpHeader:  tt.conditionHttpHeader,
				IsEnterpriseNginx:    tt.isEnterpriseNginx,
			}

			//log.Info().Msgf("Applying NGINX block traffic action for path %s", tt.conditionPathtern)
			action, err := e.RunAction(extingress.NginxBlockTrafficActionId, ingressTarget, config, nil)
			require.NoError(t, err)
			defer func() { _ = action.Cancel() }()

			// Verify block
			expectedStatusCode := tt.responseStatusCode
			if !tt.wantedBlock {
				expectedStatusCode = 200
			}

			// Check status code with headers if needed
			if len(tt.requestHeaders) > 0 {
				err = checkStatusCode(t, m, nginxService, tt.testPath, expectedStatusCode, tt.requestHeaders)
			} else {
				err = checkStatusCode(t, m, nginxService, tt.testPath, expectedStatusCode)
			}

			require.NoError(t, err)
			if tt.wantedBlock {
				log.Info().Msgf("Path %s is blocked with status %d as expected", tt.testPath, expectedStatusCode)
			} else {
				log.Info().Msgf("Path %s is not blocked, received status 200 as expected", tt.testPath)
			}

			// Cancel the action
			require.NoError(t, action.Cancel())

			// Verify service is not blocked anymore
			err = checkStatusCode(t, m, nginxService, "/", 200)
			require.NoError(t, err, "Service should not be blocked anymore")
		})
	}
}

func initNginxIngress(t *testing.T, m *e2e.Minikube, e *e2e.Extension, ctx context.Context, nginxControllerNamespace string, imageName string, imageTag string) (*corev1.Service, string, *action_kit_api.Target, metav1.Object, metav1.Object, metav1.Object) {
	// Step 1: Deploy NGINX Ingress Controller
	log.Info().Msg("Deploying NGINX Ingress Controller")
	out, err := exec.Command("helm", "repo", "add", "ingress-nginx", "https://kubernetes.github.io/ingress-nginx").CombinedOutput() //NOSONAR go:S4036
	require.NoError(t, err, "Failed to add NGINX Helm repo: %s", out)
	out, err = exec.Command("helm", "repo", "update").CombinedOutput() //NOSONAR go:S4036
	require.NoError(t, err, "Failed to update Helm repos: %s", out)
	args := []string{
		"upgrade", "--install", "nginx-ingress", "ingress-nginx/ingress-nginx",
		"--create-namespace",
		"--namespace", nginxControllerNamespace,
		"--kube-context", m.Profile,
		"--set", "controller.service.type=NodePort",
		"--set", "controller.ingressClassResource.name=nginx-steadybit",
		"--set", "controller.ingressClass=nginx-steadybit",
		"--set", "controller.ingressClassResource.default=true",
		"--set", "controller.config.allow-snippet-annotations=true",
		"--set", "controller.config.annotations-risk-level=Critical",
		"--set", "controller.config.custom-http-snippet=\"load_module /etc/nginx/modules/ngx_steadybit_sleep_module.so;\"",
	}

	if imageName != "" {
		args = append(args, "--set", "controller.image.repository="+imageName)
		// Clear the digest to prevent SHA256 conflicts
		args = append(args, "--set", "controller.image.digest=")
	}
	if imageTag != "" {
		args = append(args, "--set", "controller.image.tag="+imageTag)
	}

	out, err = exec.Command("helm", args...).CombinedOutput() //NOSONAR go:S4036
	require.NoError(t, err, "Failed to deploy NGINX Ingress Controller: %s", out)

	// Wait for NGINX ingress controller to be ready
	log.Info().Msg("Waiting for NGINX Ingress Controller to be ready")
	err = waitForNginxIngressController(m, ctx, nginxControllerNamespace)
	require.NoError(t, err)

	// Step 2: Create a test deployment with service
	log.Info().Msg("Creating test deployment")
	testAppName := "nginx-ingress-test"

	// Create deployment
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testAppName,
			Namespace: "default",
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: new(int32(1)),
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app": testAppName,
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": testAppName,
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "nginx",
							Image: "nginx:stable-alpine",
							Ports: []corev1.ContainerPort{
								{
									ContainerPort: 80,
								},
							},
						},
					},
				},
			},
		},
	}
	appDeployment, _, err := m.CreateDeployment(deployment)
	require.NoError(t, err)

	service := acorev1.Service(testAppName, "default").
		WithLabels(map[string]string{
			"app": testAppName,
		}).
		WithSpec(acorev1.ServiceSpec().
			WithSelector(map[string]string{
				"app": testAppName,
			}).
			WithPorts(acorev1.ServicePort().
				WithPort(80).
				WithTargetPort(intstr.FromInt32(80)),
			),
		)

	appService, err := m.CreateService(service)
	require.NoError(t, err)

	// Step 3: Create ingress resource
	log.Info().Msg("Creating ingress resource")
	ingress := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testAppName,
			Namespace: "default",
		},
		Spec: networkingv1.IngressSpec{
			IngressClassName: new("nginx-steadybit"),
			Rules: []networkingv1.IngressRule{
				{
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: &networkingv1.HTTPIngressRuleValue{
							Paths: []networkingv1.HTTPIngressPath{
								{
									Path:     "/",
									PathType: new(networkingv1.PathTypePrefix),
									Backend: networkingv1.IngressBackend{
										Service: &networkingv1.IngressServiceBackend{
											Name: testAppName,
											Port: networkingv1.ServiceBackendPort{
												Number: 80,
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	appIngress, err := m.CreateIngress(ingress)
	require.NoError(t, err)

	// Get NGINX Ingress target
	log.Info().Msg("Finding NGINX Ingress target")
	var ingressTarget *action_kit_api.Target
	discoveryTarget, err := e2e.PollForTarget(ctx, e, extingress.NginxIngressTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.ingress", testAppName)
	})
	require.NoError(t, err, "Failed to find NGINX ingress target")
	ingressTarget = &action_kit_api.Target{
		Attributes: discoveryTarget.Attributes,
	}

	// Find NGINX Service
	log.Info().Msg("Finding NGINX Service")
	nginxServiceName, err := findServiceNameInNamespace(m, nginxControllerNamespace)
	require.NoError(t, err, "Failed to find NGINX service")

	nginxService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      nginxServiceName,
			Namespace: nginxControllerNamespace,
		},
	}

	return nginxService, testAppName, ingressTarget, appDeployment, appService, appIngress
}

func waitForNginxIngressController(m *e2e.Minikube, ctx context.Context, namespace string) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			pods, err := m.GetClient().CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
			if err != nil {
				log.Error().Err(err).Msgf("Failed to check NGINX controller status in namespace %s", namespace)
				continue
			}

			allReady := false
			for _, pod := range pods.Items {
				if strings.Contains(pod.Name, "controller") {
					for _, containerStatus := range pod.Status.ContainerStatuses {
						if containerStatus.Ready && pod.Status.Phase == corev1.PodRunning {
							allReady = true
							break
						}
					}
					if allReady {
						break
					}
				}
			}

			if allReady {
				log.Info().Msgf("NGINX controller is ready in namespace %s", namespace)
				return nil
			}
			log.Info().Msgf("Waiting for NGINX controller in namespace %s to be ready...", namespace)
		}
	}
}

func cleanupNginxIngress(m *e2e.Minikube, nginxControllerNamespace string) {
	_ = exec.Command("helm", "uninstall", "nginx-ingress", "--namespace", nginxControllerNamespace, "--kube-context", m.Profile).Run() //NOSONAR go:S4036
	_ = exec.Command("kubectl", "--context", m.Profile, "delete", "namespace", nginxControllerNamespace, "--ignore-not-found").Run()   //NOSONAR go:S4036
}

func initArgoRollouts(t *testing.T, m *e2e.Minikube, ctx context.Context) {
	log.Info().Msg("Installing Argo Rollouts")
	const argoRolloutsNamespace = "argo-rollouts"

	// Create namespace
	out, err := exec.Command("kubectl", "--context", m.Profile, "create", "namespace", argoRolloutsNamespace).CombinedOutput() //NOSONAR go:S4036
	if err != nil && !strings.Contains(string(out), "AlreadyExists") {
		// Only log if it's not an "already exists" error
		log.Warn().Msgf("Namespace creation output: %s", out)
	}

	// Install Argo Rollouts
	log.Info().Msg("Applying Argo Rollouts manifests")
	cmdCtx, cmdCancel := context.WithTimeout(ctx, 120*time.Second)
	defer cmdCancel()
	out, err = exec.CommandContext(cmdCtx, "kubectl", "--context", m.Profile, "apply", "-n", argoRolloutsNamespace, "-f", "https://github.com/argoproj/argo-rollouts/releases/download/v1.8.3/install.yaml").CombinedOutput() //NOSONAR go:S4036
	require.NoError(t, err, "Failed to install Argo Rollouts: %s", out)

	// Wait for Argo Rollouts controller to be ready
	log.Info().Msg("Waiting for Argo Rollouts controller to be ready")
	err = waitForArgoRolloutsController(m, ctx, argoRolloutsNamespace)
	require.NoError(t, err)
}

func waitForArgoRolloutsController(m *e2e.Minikube, ctx context.Context, namespace string) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			pods, err := m.GetClient().CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
				LabelSelector: "app.kubernetes.io/name=argo-rollouts",
			})
			if err != nil {
				log.Error().Err(err).Msgf("Failed to check Argo Rollouts controller status in namespace %s", namespace)
				continue
			}

			for _, pod := range pods.Items {
				if strings.Contains(pod.Name, "argo-rollouts") {
					allReady := true
					for _, containerStatus := range pod.Status.ContainerStatuses {
						if !containerStatus.Ready || pod.Status.Phase != corev1.PodRunning {
							allReady = false
							break
						}
					}
					if allReady {
						log.Info().Msgf("Argo Rollouts controller is ready in namespace %s", namespace)
						return nil
					}
				}
			}
			log.Info().Msgf("Waiting for Argo Rollouts controller in namespace %s to be ready...", namespace)
		}
	}
}

func createRolloutResource(t *testing.T, m *e2e.Minikube, rolloutName string) {
	log.Info().Msgf("Creating Rollout resource: %s", rolloutName)

	rolloutYAML := fmt.Sprintf(`apiVersion: argoproj.io/v1alpha1
kind: Rollout
metadata:
  name: %s
  namespace: default
spec:
  replicas: 2
  selector:
    matchLabels:
      app: %s
  template:
    metadata:
      labels:
        app: %s
    spec:
      containers:
      - name: nginx
        image: nginx:stable-alpine
        ports:
        - containerPort: 80
        readinessProbe:
          httpGet:
            path: /
            port: 80
          initialDelaySeconds: 5
          periodSeconds: 3
  strategy:
    canary:
      steps:
      - setWeight: 50
      - pause: {}
      - setWeight: 100
`, rolloutName, rolloutName, rolloutName)

	// Apply the Rollout using kubectl
	cmd := exec.Command("kubectl", "--context", m.Profile, "apply", "-f", "-") //NOSONAR go:S4036
	cmd.Stdin = strings.NewReader(rolloutYAML)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "Failed to create Rollout: %s", out)

	log.Info().Msgf("Rollout %s created successfully", rolloutName)
}

func cleanupArgoRollouts(m *e2e.Minikube, rolloutName string) {
	// Delete the Rollout
	_ = exec.Command("kubectl", "--context", m.Profile, "delete", "rollout", rolloutName, "-n", "default", "--ignore-not-found").Run() //NOSONAR go:S4036
	log.Info().Msgf("Cleaned up Rollout: %s", rolloutName)
	// Note: We leave the argo-rollouts namespace for potential reuse
}

func testArgoRolloutDiscovery(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testArgoRolloutDiscovery because it is using role binding, and is therefore not supported")
		return
	}

	log.Info().Msg("Starting testArgoRolloutDiscovery")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	// Install Argo Rollouts
	initArgoRollouts(t, m, ctx)

	// Create a Rollout resource
	rolloutName := "nginx-rollout-test"
	createRolloutResource(t, m, rolloutName)
	defer func() { cleanupArgoRollouts(m, rolloutName) }()

	// Wait for Rollout to be discovered
	target, err := e2e.PollForTarget(ctx, e, extargorollout.ArgoRolloutTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.argo-rollout", rolloutName)
	})
	require.NoError(t, err, "Failed to discover Argo Rollout")
	assert.Equal(t, target.TargetType, extargorollout.ArgoRolloutTargetType)
	assert.Equal(t, target.Attributes["k8s.namespace"][0], "default")
	assert.Equal(t, target.Attributes["k8s.argo-rollout"][0], rolloutName)
	assert.Equal(t, target.Attributes["k8s.workload-type"][0], "argo-rollout")
	assert.Equal(t, target.Attributes["k8s.workload-owner"][0], rolloutName)
	assert.Equal(t, target.Attributes["k8s.cluster-name"][0], "e2e-cluster")
	assert.Equal(t, target.Attributes["k8s.distribution"][0], "kubernetes")
}

func testScaleArgoRollout(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testScaleArgoRollout because it is using role binding, and is therefore not supported")
		return
	}

	log.Info().Msg("Starting testScaleArgoRollout")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	// Install Argo Rollouts
	initArgoRollouts(t, m, ctx)

	// Create a Rollout resource with 2 replicas
	rolloutName := "nginx-rollout-scale"
	createRolloutResource(t, m, rolloutName)
	defer func() { cleanupArgoRollouts(m, rolloutName) }()

	// Wait for the Rollout to be discovered
	target, err := e2e.PollForTarget(ctx, e, extargorollout.ArgoRolloutTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.argo-rollout", rolloutName)
	})
	require.NoError(t, err, "Failed to discover Argo Rollout")

	// Wait for the Rollout's 2 pods to come up
	distinctPodNames := make(map[string]string)
	_, err = e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, rolloutName+"-") {
				distinctPodNames[pod] = pod
			}
		}
		return len(distinctPodNames) == 2
	})
	require.NoError(t, err)
	log.Info().Msgf("rollout is running with 2 pods")

	// scale rollout to 3
	config := struct {
		Duration     int `json:"duration"`
		ReplicaCount int `json:"replicaCount"`
	}{
		Duration:     10000,
		ReplicaCount: 3,
	}
	_, err = e.RunAction(extargorollout.ArgoRolloutScaleActionId, &action_kit_api.Target{
		Name: target.Id,
		Attributes: map[string][]string{
			"k8s.namespace":    {"default"},
			"k8s.argo-rollout": {rolloutName},
		},
	}, config, nil)
	require.NoError(t, err)

	// pods are upscaled to 3
	distinctPodNames = make(map[string]string)
	_, err = e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, rolloutName+"-") {
				distinctPodNames[pod] = pod
			}
		}
		return len(distinctPodNames) == 3
	})
	require.NoError(t, err)
	log.Info().Msgf("rollout is scaled to 3")

	// replica count is reverted to 2 after the attack
	distinctPodNames = make(map[string]string)
	_, err = e2e.PollForTarget(ctx, e, extpod.PodTargetType, func(target discovery_kit_api.Target) bool {
		for _, pod := range target.Attributes["k8s.pod.name"] {
			if strings.HasPrefix(pod, rolloutName+"-") {
				distinctPodNames[pod] = pod
			}
		}
		return len(distinctPodNames) == 2
	})
	require.NoError(t, err)
	log.Info().Msgf("rollout replica count is back to 2")
}

const (
	envoyGatewayNamespace = "envoy-gateway-system"
	envoyGatewayVersion   = "v1.3.0"
	envoyGatewayClassName = "eg-e2e"
)

func installEnvoyGateway(t *testing.T, m *e2e.Minikube, ctx context.Context) {
	log.Info().Msg("Installing Envoy Gateway")
	cmdCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()

	// helm upgrade --install is idempotent, so this is safe when both Envoy Gateway tests run.
	// The gateway-helm chart bundles the Gateway API CRDs.
	out, err := exec.CommandContext(cmdCtx, "helm", "upgrade", "--install", "eg", //NOSONAR go:S4036
		"oci://docker.io/envoyproxy/gateway-helm", "--version", envoyGatewayVersion,
		"--kube-context", m.Profile, "-n", envoyGatewayNamespace, "--create-namespace").CombinedOutput()
	require.NoError(t, err, "Failed to install Envoy Gateway: %s", out)

	log.Info().Msg("Waiting for Envoy Gateway controller to be ready")
	out, err = exec.CommandContext(cmdCtx, "kubectl", "--context", m.Profile, "-n", envoyGatewayNamespace, //NOSONAR go:S4036
		"wait", "--for=condition=Available", "deployment/envoy-gateway", "--timeout=180s").CombinedOutput()
	require.NoError(t, err, "Envoy Gateway controller not ready: %s", out)
}

func createEnvoyGatewayResources(t *testing.T, m *e2e.Minikube, routeName string) {
	log.Info().Msgf("Creating Envoy Gateway resources for route %s", routeName)

	manifest := fmt.Sprintf(`apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: %[2]s
spec:
  controllerName: gateway.envoyproxy.io/gatewayclass-controller
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: %[2]s
  namespace: default
spec:
  gatewayClassName: %[2]s
  listeners:
    - name: http
      protocol: HTTP
      port: 80
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: %[1]s-backend
  namespace: default
  labels:
    app: %[1]s-backend
spec:
  replicas: 1
  selector:
    matchLabels:
      app: %[1]s-backend
  template:
    metadata:
      labels:
        app: %[1]s-backend
    spec:
      containers:
        - name: backend
          image: nginx:stable-alpine
          ports:
            - containerPort: 80
---
apiVersion: v1
kind: Service
metadata:
  name: %[1]s-backend
  namespace: default
spec:
  selector:
    app: %[1]s-backend
  ports:
    - port: 80
      targetPort: 80
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: %[1]s
  namespace: default
  labels:
    team: checkout
spec:
  parentRefs:
    - name: %[2]s
  hostnames:
    - "%[1]s.example.com"
  rules:
    - name: root
      matches:
        - path:
            type: PathPrefix
            value: /
      backendRefs:
        - name: %[1]s-backend
          port: 80
`, routeName, envoyGatewayClassName)

	cmd := exec.Command("kubectl", "--context", m.Profile, "apply", "-f", "-") //NOSONAR go:S4036
	cmd.Stdin = strings.NewReader(manifest)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "Failed to create Envoy Gateway resources: %s", out)
}

func cleanupEnvoyGateway(m *e2e.Minikube, routeName string) {
	run := func(args ...string) {
		_ = exec.Command("kubectl", append([]string{"--context", m.Profile}, args...)...).Run() //NOSONAR go:S4036
	}
	run("delete", "httproute", routeName, "-n", "default", "--ignore-not-found")
	run("delete", "service", routeName+"-backend", "-n", "default", "--ignore-not-found")
	run("delete", "deployment", routeName+"-backend", "-n", "default", "--ignore-not-found")
	run("delete", "gateway", envoyGatewayClassName, "-n", "default", "--ignore-not-found")
	run("delete", "gatewayclass", envoyGatewayClassName, "--ignore-not-found")
	// Attack policies are removed on stop; clean up any leftovers so tests stay independent.
	run("delete", "backendtrafficpolicies", "--all", "-n", "default")
	log.Info().Msgf("Cleaned up Envoy Gateway resources for route %s", routeName)
}

// backendTrafficPolicyNames lists the BackendTrafficPolicy object names in the namespace. It returns
// nil (rather than failing) on transient kubectl errors so it is safe to call inside a poll loop.
func backendTrafficPolicyNames(m *e2e.Minikube, namespace string) []string {
	out, err := exec.Command("kubectl", "--context", m.Profile, "get", "backendtrafficpolicies", "-n", namespace, "-o", "name").CombinedOutput() //NOSONAR go:S4036
	if err != nil {
		log.Warn().Err(err).Msgf("failed to list backendtrafficpolicies: %s", out)
		return nil
	}
	var names []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) != "" {
			names = append(names, strings.TrimSpace(line))
		}
	}
	return names
}

func testEnvoyGatewayHttpRouteDiscovery(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testEnvoyGatewayHttpRouteDiscovery because it is using role binding (namespace-scoped), which does not support cluster-scoped GatewayClass discovery")
		return
	}

	log.Info().Msg("Starting testEnvoyGatewayHttpRouteDiscovery")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	installEnvoyGateway(t, m, ctx)
	routeName := "shop-discovery"
	createEnvoyGatewayResources(t, m, routeName)
	defer func() { cleanupEnvoyGateway(m, routeName) }()

	target, err := e2e.PollForTarget(ctx, e, extenvoygateway.EnvoyGatewayHttpRouteTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.envoy-gateway.http-route", routeName)
	})
	require.NoError(t, err, "Failed to discover Envoy Gateway HTTP route")
	assert.Equal(t, extenvoygateway.EnvoyGatewayHttpRouteTargetType, target.TargetType)
	assert.Equal(t, "default", target.Attributes["k8s.namespace"][0])
	assert.Equal(t, routeName, target.Attributes["k8s.envoy-gateway.http-route"][0])
	assert.Equal(t, envoyGatewayClassName, target.Attributes["k8s.envoy-gateway.gateway"][0])
	assert.Equal(t, envoyGatewayClassName, target.Attributes["k8s.envoy-gateway.gatewayclass"][0])
	assert.Equal(t, "e2e-cluster", target.Attributes["k8s.cluster-name"][0])
	assert.Contains(t, target.Attributes["k8s.envoy-gateway.http-route.hostname"], routeName+".example.com")
}

func testEnvoyGatewayAbortAttack(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testEnvoyGatewayAbortAttack because it is using role binding (namespace-scoped), which does not support cluster-scoped GatewayClass discovery")
		return
	}

	log.Info().Msg("Starting testEnvoyGatewayAbortAttack")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	installEnvoyGateway(t, m, ctx)
	routeName := "shop-attack"
	createEnvoyGatewayResources(t, m, routeName)
	defer func() { cleanupEnvoyGateway(m, routeName) }()

	target, err := e2e.PollForTarget(ctx, e, extenvoygateway.EnvoyGatewayHttpRouteTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.envoy-gateway.http-route", routeName)
	})
	require.NoError(t, err, "Failed to discover Envoy Gateway HTTP route")

	require.Empty(t, backendTrafficPolicyNames(m, "default"), "expected no BackendTrafficPolicy before the attack")

	config := struct {
		Duration   int `json:"duration"`
		Percentage int `json:"percentage"`
		StatusCode int `json:"statusCode"`
	}{
		Duration:   60000,
		Percentage: 100,
		StatusCode: 503,
	}
	execution, err := e.RunAction(extenvoygateway.AbortActionId, &action_kit_api.Target{
		Name: target.Id,
		Attributes: map[string][]string{
			"k8s.namespace":                {"default"},
			"k8s.envoy-gateway.http-route": {routeName},
		},
	}, config, nil)
	require.NoError(t, err)

	// Start creates a BackendTrafficPolicy targeting the route.
	require.Eventually(t, func() bool {
		for _, name := range backendTrafficPolicyNames(m, "default") {
			if strings.Contains(name, "steadybit-abort-") {
				return true
			}
		}
		return false
	}, 30*time.Second, 1*time.Second, "attack did not create a BackendTrafficPolicy")
	log.Info().Msg("BackendTrafficPolicy created by attack")

	// Stopping the attack removes the BackendTrafficPolicy.
	require.NoError(t, execution.Cancel())
	require.Eventually(t, func() bool {
		return len(backendTrafficPolicyNames(m, "default")) == 0
	}, 30*time.Second, 1*time.Second, "attack did not remove the BackendTrafficPolicy on stop")
	log.Info().Msg("BackendTrafficPolicy removed after attack stop")
}

func testNginxDelayTraffic(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testNginxDelayTraffic because it is using role binding, and is therefore not supported")
		return
	}
	log.Info().Msg("Starting testNginxDelayTraffic")
	const nginxNamespace = "nginx-ingress-steadybit"
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	// Initialize Ingress NGINX  Controller and test resources
	nginxService, testAppName, ingressTarget, appDeployment, appService, appIngress := initNginxIngress(t, m, e, ctx, nginxNamespace, "ghcr.io/steadybit/ingress-nginx-controller-with-steadybit-module", "main-community-v1.13.0")
	defer func() {
		_ = m.DeleteDeployment(appDeployment)
		_ = m.DeleteService(appService)
		_ = m.DeleteIngress(appIngress)
		cleanupNginxIngress(m, nginxNamespace)
	}()

	// Measure baseline latency
	baselineLatency, err := measureRequestLatency(m, nginxService, testAppName+".local")
	require.NoError(t, err)
	log.Info().Msgf("Baseline latency: %v", baselineLatency)

	// Define delay parameters
	delayMs := 500
	tests := []struct {
		name                 string
		responseDelay        int
		conditionPathPattern string
		conditionHttpMethod  string
		conditionHttpHeader  []any
		requestPath          string
		requestHeaders       map[string]string
		requestMethod        string
		wantedDelay          bool
	}{
		{
			name:                 "should delay traffic for the specified path",
			requestPath:          "/",
			conditionPathPattern: "/",
			responseDelay:        delayMs,
			wantedDelay:          true,
		},
		{
			name:                 "should not delay traffic for mismatched path",
			requestPath:          "/",
			conditionPathPattern: "/api",
			responseDelay:        delayMs,
			wantedDelay:          false,
		},
		{
			name:                "should delay traffic for specified HTTP method",
			requestPath:         "/",
			responseDelay:       delayMs,
			conditionHttpMethod: "GET",
			wantedDelay:         true,
		},
		{
			name:                "should not delay traffic for mismatched HTTP method",
			requestPath:         "/",
			conditionHttpMethod: "POST",
			wantedDelay:         false,
		},
		{
			name:        "should delay traffic for specified HTTP header",
			requestPath: "/",
			requestHeaders: map[string]string{
				"User-Agent": "Mozilla/5.0",
			},
			conditionHttpHeader: []any{
				map[string]any{"key": "User-Agent", "value": "Mozilla.*"},
			},
			responseDelay: delayMs,
			wantedDelay:   true,
		},
		{
			name:        "should not delay traffic for mismatched HTTP header",
			requestPath: "/",
			requestHeaders: map[string]string{
				"User-Agent": "Chrome/90.0",
			},
			responseDelay: delayMs,
			conditionHttpHeader: []any{
				map[string]any{"key": "User-Agent", "value": "Mozilla.*"},
			},
			wantedDelay: false,
		},
		{
			name:          "should delay traffic for combined conditions (all match)",
			requestPath:   "/",
			requestMethod: "GET",
			requestHeaders: map[string]string{
				"Content-Type": "application/json",
			},
			responseDelay:        delayMs,
			conditionPathPattern: "/",
			conditionHttpMethod:  "GET",
			conditionHttpHeader: []any{
				map[string]any{"key": "Content-Type", "value": "application/json"},
			},
			wantedDelay: true,
		},
		{
			name:          "should not delay traffic for combined conditions (one mismatch)",
			requestPath:   "/",
			requestMethod: "GET", // Mismatch - config requires POST
			requestHeaders: map[string]string{
				"Content-Type": "application/json",
			},
			responseDelay:        delayMs,
			conditionPathPattern: ".*",
			conditionHttpMethod:  "POST",
			conditionHttpHeader: []any{
				map[string]any{"key": "Content-Type", "value": "application/json"},
			},
			wantedDelay: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Apply delay traffic action
			config := struct {
				Duration             int    `json:"duration"`
				ResponseDelay        int    `json:"responseDelay"`
				ConditionPathPattern string `json:"conditionPathPattern,omitempty"`
				ConditionHttpMethod  string `json:"conditionHttpMethod,omitempty"`
				ConditionHttpHeader  []any  `json:"conditionHttpHeader,omitempty"`
			}{
				Duration:             30000,
				ResponseDelay:        tt.responseDelay,
				ConditionPathPattern: tt.conditionPathPattern,
				ConditionHttpMethod:  tt.conditionHttpMethod,
				ConditionHttpHeader:  tt.conditionHttpHeader,
			}

			log.Info().Msgf("Applying delay of %dms to path %s", tt.responseDelay, tt.conditionPathPattern)
			action, err := e.RunAction(extingress.NginxDelayTrafficActionId, ingressTarget, config, nil)
			require.NoError(t, err)
			defer func() { _ = action.Cancel() }()

			// Poll for expected latency
			var delayedLatency time.Duration
			if tt.wantedDelay {
				minExpectedLatency := baselineLatency + time.Duration(delayMs-50)*time.Millisecond // -50ms tolerance
				delayedLatency, err = pollForLatencyCondition(m, nginxService, testAppName+".local",
					tt.requestPath, tt.requestMethod, tt.requestHeaders,
					func(d time.Duration) bool { return d >= minExpectedLatency },
					10*time.Second)
				require.NoError(t, err)
				log.Info().Msgf("Latency during delay test: %v", delayedLatency)
				maxExpectedLatency := baselineLatency + time.Duration(delayMs+200)*time.Millisecond // +200ms tolerance for overhead
				assert.GreaterOrEqual(t, delayedLatency, minExpectedLatency, "Latency should increase by approximately the configured delay")
				assert.LessOrEqual(t, delayedLatency, maxExpectedLatency, "Latency should not be much higher than expected")
			} else {
				maxExpectedLatency := baselineLatency + 100*time.Millisecond
				delayedLatency, err = pollForLatencyCondition(m, nginxService, testAppName+".local",
					tt.requestPath, tt.requestMethod, tt.requestHeaders,
					func(d time.Duration) bool { return d <= maxExpectedLatency },
					10*time.Second)
				require.NoError(t, err)
				log.Info().Msgf("Latency during delay test: %v", delayedLatency)
				assert.LessOrEqual(t, delayedLatency, maxExpectedLatency, "Latency should not increase significantly")
			}

			// Cancel the action
			require.NoError(t, action.Cancel())

			// Poll for latency to return to normal after cancellation
			maxExpectedAfterLatency := baselineLatency + 100*time.Millisecond
			afterLatency, err := pollForLatencyCondition(m, nginxService, testAppName+".local",
				tt.requestPath, tt.requestMethod, tt.requestHeaders,
				func(d time.Duration) bool { return d <= maxExpectedAfterLatency },
				10*time.Second)
			require.NoError(t, err)
			log.Info().Msgf("Latency after cancellation: %v", afterLatency)
			assert.LessOrEqual(t, afterLatency, maxExpectedAfterLatency, "Latency should return to normal after cancellation")
		})
	}
}

// testNginxMultipleControllers tests the nginx delay functionality and module validation.
// This test validates that the improved ValidateNginxSteadybitModule function works correctly.
func testNginxMultipleControllers(t *testing.T, m *e2e.Minikube, e *e2e.Extension) {
	if isUsingRoleBinding() {
		log.Info().Msg("Skipping testNginxMultipleControllers because it is using role binding, and is therefore not supported")
		return
	}
	log.Info().Msg("Starting testNginxMultipleControllers")

	const nginxNamespace = "nginx-multi-test"
	ctx, cancel := context.WithTimeout(context.Background(), 60*6*time.Second)
	defer cancel()

	// Deploy nginx controller WITH steadybit module
	log.Info().Msg("Deploying NGINX Ingress Controller with steadybit module")
	out, err := exec.Command("helm", "repo", "add", "ingress-nginx", "https://kubernetes.github.io/ingress-nginx").CombinedOutput() //NOSONAR go:S4036
	require.NoError(t, err, "Failed to add NGINX Helm repo: %s", out)
	out, err = exec.Command("helm", "repo", "update").CombinedOutput() //NOSONAR go:S4036
	require.NoError(t, err, "Failed to update Helm repos: %s", out)

	args := []string{
		"upgrade", "--install", "nginx-steadybit", "ingress-nginx/ingress-nginx",
		"--create-namespace",
		"--namespace", nginxNamespace,
		"--kube-context", m.Profile,
		"--set", "controller.service.type=NodePort",
		"--set", "controller.ingressClassResource.name=nginx-steadybit",
		"--set", "controller.ingressClass=nginx-steadybit",
		"--set", "controller.config.allow-snippet-annotations=true",
		"--set", "controller.config.annotations-risk-level=Critical",
		"--set", "controller.config.custom-http-snippet=\"load_module /etc/nginx/modules/ngx_steadybit_sleep_module.so;\"",
		"--set", "controller.image.repository=ghcr.io/steadybit/ingress-nginx-controller-with-steadybit-module",
		"--set", "controller.image.tag=main-community-v1.13.0",
		"--set", "controller.image.digest=",
		"--wait",
		"--timeout=180s",
	}
	log.Info().Msgf("Running helm command: helm %s", strings.Join(args, " "))
	out, err = exec.Command("helm", args...).CombinedOutput() //NOSONAR go:S4036
	if err != nil {
		log.Error().Msgf("Helm output: %s", string(out))
	}
	require.NoError(t, err, "Failed to deploy NGINX Ingress Controller: %s", out)
	defer func() {
		_ = exec.Command("helm", "uninstall", "nginx-steadybit", "--namespace", nginxNamespace, "--kube-context", m.Profile).Run() //NOSONAR go:S4036
		_ = exec.Command("kubectl", "--context", m.Profile, "delete", "namespace", nginxNamespace, "--ignore-not-found").Run()     //NOSONAR go:S4036
	}()

	// Helm --wait should have ensured the controller is ready, but let's double-check
	log.Info().Msg("Verifying NGINX controller is ready")
	err = waitForNginxIngressController(m, ctx, nginxNamespace)
	require.NoError(t, err)

	// Create test deployment and service
	log.Info().Msg("Creating test deployment")
	testAppName := "nginx-multi-controller-test"

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testAppName,
			Namespace: "default",
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: new(int32(1)),
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app": testAppName,
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": testAppName,
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "nginx",
							Image: "nginx:stable-alpine",
							Ports: []corev1.ContainerPort{
								{
									ContainerPort: 80,
								},
							},
						},
					},
				},
			},
		},
	}
	appDeployment, _, err := m.CreateDeployment(deployment)
	require.NoError(t, err)
	defer func() { _ = m.DeleteDeployment(appDeployment) }()

	service := acorev1.Service(testAppName, "default").
		WithLabels(map[string]string{
			"app": testAppName,
		}).
		WithSpec(acorev1.ServiceSpec().
			WithSelector(map[string]string{
				"app": testAppName,
			}).
			WithPorts(acorev1.ServicePort().
				WithPort(80).
				WithTargetPort(intstr.FromInt32(80)),
			),
		)

	appService, err := m.CreateService(service)
	require.NoError(t, err)
	defer func() { _ = m.DeleteService(appService) }()

	// Create ingress with steadybit class
	log.Info().Msg("Creating ingress resource targeting nginx-steadybit class")
	ingress := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testAppName,
			Namespace: "default",
		},
		Spec: networkingv1.IngressSpec{
			IngressClassName: new("nginx-steadybit"),
			Rules: []networkingv1.IngressRule{
				{
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: &networkingv1.HTTPIngressRuleValue{
							Paths: []networkingv1.HTTPIngressPath{
								{
									Path:     "/",
									PathType: new(networkingv1.PathTypePrefix),
									Backend: networkingv1.IngressBackend{
										Service: &networkingv1.IngressServiceBackend{
											Name: testAppName,
											Port: networkingv1.ServiceBackendPort{
												Number: 80,
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	appIngress, err := m.CreateIngress(ingress)
	require.NoError(t, err)
	defer func() { _ = m.DeleteIngress(appIngress) }()

	// Wait for ingress target to be discovered
	log.Info().Msg("Finding NGINX Ingress target for steadybit class")
	var ingressTarget *action_kit_api.Target
	discoveryTarget, err := e2e.PollForTarget(ctx, e, extingress.NginxIngressTargetType, func(target discovery_kit_api.Target) bool {
		return e2e.HasAttribute(target, "k8s.ingress", testAppName) &&
			e2e.HasAttribute(target, "k8s.ingress.class", "nginx-steadybit")
	})
	require.NoError(t, err, "Failed to find NGINX ingress target with nginx-steadybit class")
	ingressTarget = &action_kit_api.Target{
		Attributes: discoveryTarget.Attributes,
	}

	// Find NGINX Service for delay measurement
	log.Info().Msg("Finding NGINX Service for delay measurement")
	nginxServiceName, err := findServiceNameInNamespace(m, nginxNamespace)
	require.NoError(t, err, "Failed to find NGINX service")
	nginxService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      nginxServiceName,
			Namespace: nginxNamespace,
		},
	}

	// Measure baseline latency
	log.Info().Msg("Measuring baseline latency")
	baselineLatency, err := measureRequestLatency(m, nginxService, testAppName+".local")
	require.NoError(t, err)
	log.Info().Msgf("Baseline latency: %v", baselineLatency)

	// Test delay traffic with module validation
	log.Info().Msg("Testing nginx delay traffic with module validation on multiple replicas")
	delayMs := 1000 // 1 second delay
	config := struct {
		Duration             int    `json:"duration"`
		ResponseDelay        int    `json:"responseDelay"`
		ConditionPathPattern string `json:"conditionPathPattern"`
	}{
		Duration:             15000, // 15 seconds
		ResponseDelay:        delayMs,
		ConditionPathPattern: "/", // Match all paths - required condition
	}

	// This tests that validation works correctly
	action, err := e.RunAction(extingress.NginxDelayTrafficActionId, ingressTarget, config, nil)
	require.NoError(t, err, "Action should succeed when nginx controller has steadybit module")
	defer func() {
		if action != nil {
			_ = action.Cancel()
		}
	}()

	log.Info().Msg("Successfully validated nginx controller with steadybit module")

	// Poll for expected delay
	minExpectedLatency := baselineLatency + time.Duration(delayMs-50)*time.Millisecond // -50ms tolerance
	delayedLatency, err := pollForLatencyCondition(m, nginxService, testAppName+".local",
		"/", "", nil,
		func(d time.Duration) bool { return d >= minExpectedLatency },
		10*time.Second)
	require.NoError(t, err)
	log.Info().Msgf("Latency during delay test: %v", delayedLatency)
	maxExpectedLatency := baselineLatency + time.Duration(delayMs+200)*time.Millisecond // +200ms tolerance for overhead
	assert.GreaterOrEqual(t, delayedLatency, minExpectedLatency, "Latency should increase by approximately the configured delay")
	assert.LessOrEqual(t, delayedLatency, maxExpectedLatency, "Latency should not be much higher than expected")

	// Cancel the action
	require.NoError(t, action.Cancel())

	// Poll for latency to return to normal after cancellation
	maxExpectedAfterLatency := baselineLatency + 100*time.Millisecond
	afterLatency, err := pollForLatencyCondition(m, nginxService, testAppName+".local",
		"/", "", nil,
		func(d time.Duration) bool { return d <= maxExpectedAfterLatency },
		10*time.Second)
	require.NoError(t, err)
	log.Info().Msgf("Latency after cancellation: %v", afterLatency)
	assert.LessOrEqual(t, afterLatency, maxExpectedAfterLatency, "Latency should return to normal after cancellation")
}
