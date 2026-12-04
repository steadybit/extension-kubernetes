// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025 Steadybit GmbH

package extcommon

import (
	"runtime/debug"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/steadybit/extension-kubernetes/v2/extconfig"
	"github.com/zegl/kube-score/config"
	ks "github.com/zegl/kube-score/domain"
	"github.com/zegl/kube-score/score"
	"github.com/zegl/kube-score/score/checks"
	"github.com/zegl/kube-score/scorecard"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
)

type kubeScoreInput interface {
	runtime.Object
	GetName() string
	GetNamespace() string
}

func GetKubeScoreForDeployment(deployment *appsv1.Deployment, services []*corev1.Service, hpa *autoscalingv2.HorizontalPodAutoscaler) map[string][]string {
	deployment.APIVersion = "apps/v1"
	deployment.Kind = "Deployment"
	inputs := make([]kubeScoreInput, 0)
	inputs = append(inputs, deployment)
	for _, service := range services {
		service.APIVersion = "v1"
		service.Kind = "Service"
		inputs = append(inputs, service)
	}
	if hpa != nil {
		hpa.APIVersion = "autoscaling/v2"
		hpa.Kind = "HorizontalPodAutoscaler"
		inputs = append(inputs, hpa)
	}

	attributes := map[string][]string{}

	scores := getScores(inputs)
	addContainerResourceScores(scores, attributes)
	addContainerEphemeralStorageScores(scores, attributes)
	addProbesScores(scores, attributes)
	addContainerBasedScore(scores, attributes, "container-image-tag", "k8s.container.image.with-latest-tag")
	addContainerBasedScore(scores, attributes, "container-image-pull-policy", "k8s.container.image.without-image-pull-policy-always")
	addSimpleScore(scores, attributes, "deployment-has-host-podantiaffinity", "k8s.specification.has-host-podantiaffinity")
	addSimpleScore(scores, attributes, "deployment-strategy", "k8s.specification.has-rolling-update-strategy")
	addSimpleScore(scores, attributes, "deployment-replicas", "k8s.specification.is-redundant")
	isDeploymentRedundant, hasDeplyomentScore := attributes["k8s.specification.is-redundant"]
	if hasDeplyomentScore {
		// if kube-score considers the deployment redundant, we temporarily check with our configurable threshold
		if isDeploymentRedundant[0] == "true" {
			if !(ptr.Deref(deployment.Spec.Replicas, 1) >= int32(extconfig.Config.AdviceSingleReplicaMinReplicas)) {
				attributes["k8s.specification.is-redundant"] = []string{"false"}
			}
		}
	} else {
		addSimpleScore(scores, attributes, "horizontalpodautoscaler-replicas", "k8s.specification.is-redundant")
		isHpaRedundant, hasHpaScore := attributes["k8s.specification.is-redundant"]
		// if kube-score considers the hpa redundant, we temporarily check with our configurable threshold
		if hasHpaScore && isHpaRedundant[0] == "true" && hpa != nil && !(ptr.Deref(hpa.Spec.MinReplicas, 1) >= int32(extconfig.Config.AdviceSingleReplicaMinReplicas)) {
			attributes["k8s.specification.is-redundant"] = []string{"false"}
		}
	}

	return attributes
}

func GetKubeScoreForDaemonSet(daemonSet *appsv1.DaemonSet, services []*corev1.Service) map[string][]string {
	daemonSet.APIVersion = "apps/v1"
	daemonSet.Kind = "DaemonSet"
	inputs := make([]kubeScoreInput, 0)
	inputs = append(inputs, daemonSet)
	for _, service := range services {
		service.APIVersion = "v1"
		service.Kind = "Service"
		inputs = append(inputs, service)
	}

	attributes := map[string][]string{}

	scores := getScores(inputs)
	addContainerResourceScores(scores, attributes)
	addContainerEphemeralStorageScores(scores, attributes)
	addProbesScores(scores, attributes)
	addContainerBasedScore(scores, attributes, "container-image-tag", "k8s.container.image.with-latest-tag")
	addContainerBasedScore(scores, attributes, "container-image-pull-policy", "k8s.container.image.without-image-pull-policy-always")

	return attributes
}

func GetKubeScoreForStatefulSet(statefulSet *appsv1.StatefulSet, services []*corev1.Service) map[string][]string {
	statefulSet.APIVersion = "apps/v1"
	statefulSet.Kind = "StatefulSet"
	inputs := make([]kubeScoreInput, 0)
	inputs = append(inputs, statefulSet)
	for _, service := range services {
		service.APIVersion = "v1"
		service.Kind = "Service"
		inputs = append(inputs, service)
	}
	attributes := map[string][]string{}

	scores := getScores(inputs)
	addContainerResourceScores(scores, attributes)
	addContainerEphemeralStorageScores(scores, attributes)
	addProbesScores(scores, attributes)
	addContainerBasedScore(scores, attributes, "container-image-tag", "k8s.container.image.with-latest-tag")
	addContainerBasedScore(scores, attributes, "container-image-pull-policy", "k8s.container.image.without-image-pull-policy-always")
	addSimpleScore(scores, attributes, "statefulset-has-host-podantiaffinity", "k8s.specification.has-host-podantiaffinity")

	return attributes
}

func addContainerResourceScores(scores []scorecard.TestScore, attributes map[string][]string) {
	check := getTestScore(scores, "container-resources")
	if check != nil {
		var containerNamesWithoutRequestCPU []string
		var containerNamesWithoutLimitCPU []string
		var containerNamesWithoutRequestMemory []string
		var containerNamesWithoutLimitMemory []string
		for _, comment := range check.Comments {
			if comment.Summary == "CPU request is not set" {
				containerNamesWithoutRequestCPU = append(containerNamesWithoutRequestCPU, comment.Path)
			} else if comment.Summary == "CPU limit is not set" {
				containerNamesWithoutLimitCPU = append(containerNamesWithoutLimitCPU, comment.Path)
			} else if comment.Summary == "Memory request is not set" {
				containerNamesWithoutRequestMemory = append(containerNamesWithoutRequestMemory, comment.Path)
			} else if comment.Summary == "Memory limit is not set" {
				containerNamesWithoutLimitMemory = append(containerNamesWithoutLimitMemory, comment.Path)
			}
		}
		if len(containerNamesWithoutRequestCPU) > 0 {
			attributes["k8s.container.spec.request.cpu.not-set"] = containerNamesWithoutRequestCPU
		}
		if len(containerNamesWithoutLimitCPU) > 0 {
			attributes["k8s.container.spec.limit.cpu.not-set"] = containerNamesWithoutLimitCPU
		}
		if len(containerNamesWithoutRequestMemory) > 0 {
			attributes["k8s.container.spec.request.memory.not-set"] = containerNamesWithoutRequestMemory
		}
		if len(containerNamesWithoutLimitMemory) > 0 {
			attributes["k8s.container.spec.limit.memory.not-set"] = containerNamesWithoutLimitMemory
		}
	}
}

func addContainerEphemeralStorageScores(scores []scorecard.TestScore, attributes map[string][]string) {
	check := getTestScore(scores, "container-ephemeral-storage-request-and-limit")
	if check != nil {
		var containerNamesWithoutRequestEphemeralStorage []string
		var containerNamesWithoutLimitEphemeralStorage []string
		for _, comment := range check.Comments {
			if comment.Summary == "Ephemeral Storage request is not set" {
				containerNamesWithoutRequestEphemeralStorage = append(containerNamesWithoutRequestEphemeralStorage, comment.Path)
			} else if comment.Summary == "Ephemeral Storage limit is not set" {
				containerNamesWithoutLimitEphemeralStorage = append(containerNamesWithoutLimitEphemeralStorage, comment.Path)
			}
		}
		if len(containerNamesWithoutRequestEphemeralStorage) > 0 {
			attributes["k8s.container.spec.request.ephemeral-storage.not-set"] = containerNamesWithoutRequestEphemeralStorage
		}
		if len(containerNamesWithoutLimitEphemeralStorage) > 0 {
			attributes["k8s.container.spec.limit.ephemeral-storage.not-set"] = containerNamesWithoutLimitEphemeralStorage
		}
	}
}

func addProbesScores(scores []scorecard.TestScore, attributes map[string][]string) {
	checkProbesIdentical := getTestScore(scores, "pod-probes-identical")
	check := getTestScore(scores, "pod-probes")
	if checkProbesIdentical != nil {
		for _, comment := range checkProbesIdentical.Comments {
			if comment.Summary == "Container has the same readiness and liveness probe" {
				attributes["k8s.specification.probes.summary"] = []string{"*Same readiness and liveness probe*\n\nMake sure to not use the same probes for readiness and liveness."}
				return
			}
		}
	}
	if check != nil {
		for _, comment := range check.Comments {
			if comment.Summary == "Container is missing a readinessProbe" {
				attributes["k8s.specification.probes.summary"] = []string{"*Missing readinessProbe*\n\nWhen Kubernetes redeploys, it can't determine when the pod is ready to accept incoming requests. They may receive requests before being able to handle them properly."}
				return
			} else if comment.Summary == "Container is missing a livenessProbe" {
				attributes["k8s.specification.probes.summary"] = []string{"*Missing livenessProbe*\n\nKubernetes cannot detect unresponsive pods/container and thus will never restart them automatically."}
				return
			} else if check.Grade == scorecard.GradeAllOK && comment.Summary != "The pod is not targeted by a service, skipping probe checks." {
				//don't add anything if there is no service
				attributes["k8s.specification.probes.summary"] = []string{"OK"}
				return
			}
		}
		if (len(check.Comments) == 0) && check.Grade == scorecard.GradeAllOK {
			attributes["k8s.specification.probes.summary"] = []string{"OK"}
		}
	}
}

func addContainerBasedScore(scores []scorecard.TestScore, attributes map[string][]string, checkId string, attribute string) {
	check := getTestScore(scores, checkId)
	if check != nil {
		var containerNames []string
		for _, comment := range check.Comments {
			containerNames = append(containerNames, comment.Path)
		}
		if len(containerNames) > 0 {
			attributes[attribute] = containerNames
		}
	}
}

func addSimpleScore(scores []scorecard.TestScore, attributes map[string][]string, checkId string, attribute string) {
	check := getTestScore(scores, checkId)
	if check != nil {
		attributes[attribute] = []string{strconv.FormatBool(isCheckOk(check))}
	}
}

var lastPanicLog = time.Now().Add(-100 * time.Minute)

// lastScoreErrorLog holds the UnixNano time the kube-score error was last logged at error level.
var lastScoreErrorLog atomic.Int64

func getScores(inputs []kubeScoreInput) []scorecard.TestScore {
	defer func() {
		if err := recover(); err != nil {
			if (lastPanicLog.Add(5 * time.Minute)).Before(time.Now()) {
				lastPanicLog = time.Now()
				log.Error().Msgf("Error calling kube-score: %v. This message will be skipped for the next 5 minutes.\n %s", err, string(debug.Stack()))
			}
		}
	}()

	kubeObjects := NewScoreObjects(inputs)
	scoreCard := getKubeScoreCardForObjects(&kubeObjects)

	if scoreCard == nil {
		return []scorecard.TestScore{}
	}
	var scores []scorecard.TestScore
	for _, scoredObject := range *scoreCard {
		scores = append(scores, scoredObject.Checks...)
	}
	return scores
}

func getKubeScoreCardForObjects(kubeObjects ks.AllTypes) *scorecard.Scorecard {
	runCnf := &config.RunConfiguration{
		IgnoreContainerCpuLimitRequirement:    false,
		IgnoreContainerMemoryLimitRequirement: false,
		EnabledOptionalTests:                  nil,
		UseIgnoreChecksAnnotation:             false,
		UseOptionalChecksAnnotation:           false,
	}
	checksConfig := &checks.Config{}

	allChecks := score.RegisterAllChecks(kubeObjects, checksConfig, runCnf)

	scoreCard, err := score.Score(kubeObjects, allChecks, runCnf)
	if err != nil {
		// Runs on every discovery cycle: log the error at most every 5 minutes, otherwise at debug level.
		event := log.Debug()
		now := time.Now().UnixNano()
		if last := lastScoreErrorLog.Load(); now-last >= int64(5*time.Minute) && lastScoreErrorLog.CompareAndSwap(last, now) {
			event = log.Error()
		}
		event.Err(err).Msg("failed to run kubescore. This message is logged at most every 5 minutes.")
		return nil
	}
	return scoreCard
}

func getTestScore(scores []scorecard.TestScore, checkId string) *scorecard.TestScore {
	for _, check := range scores {
		if check.Check.ID == checkId && !check.Skipped {
			return &check
		}
	}
	return nil
}

func isCheckOk(score *scorecard.TestScore) bool {
	switch score.Grade {
	case scorecard.GradeCritical, scorecard.GradeWarning:
		return false
	case scorecard.GradeAlmostOK, scorecard.GradeAllOK:
		return true
	default:
		return false
	}
}
