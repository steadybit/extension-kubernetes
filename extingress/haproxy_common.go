// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package extingress

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_sdk/execlog"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kubernetes/v2/client"
)

// Action IDs for HAProxy actions
const (
	HAProxyIngressTargetType    = "com.steadybit.extension_kubernetes.kubernetes-haproxy-ingress"
	HAProxyBlockTrafficActionId = "com.steadybit.extension_kubernetes.haproxy-block-traffic"
	HAProxyDelayTrafficActionId = "com.steadybit.extension_kubernetes.haproxy-delay-traffic"
	haProxyAnnotationKey        = "haproxy.org/backend-config-snippet"
)

// haProxyDeprecationHint is shown on both HAProxy actions. HAProxy Kubernetes Ingress Controller 3.4 removed the config
// snippets these actions rely on, and support for 3.4+ is not planned.
func haProxyDeprecationHint() *action_kit_api.ActionHint {
	return &action_kit_api.ActionHint{
		Content: "Deprecated: this action will be removed in a future release. It supports the HAProxy Kubernetes Ingress Controller (haproxytech/kubernetes-ingress) up to 3.2.x. Version 3.4.0 and later removed the config snippets this action relies on and are not supported.",
		Type:    action_kit_api.HintWarning,
	}
}

// HAProxyState contains common state for HAProxy-related actions
type HAProxyState struct {
	ExecutionId      uuid.UUID
	Namespace        string
	IngressName      string
	AnnotationKey    string
	Matcher          RequestMatcher
	AnnotationConfig string
}

type haProxyAction struct {
	description        action_kit_api.ActionDescription
	annotationConfigFn func(state *HAProxyState, config map[string]any) string
	checkExistingFn    func(lines []string) error
}

// NewEmptyState creates an empty state object
func (a *haProxyAction) NewEmptyState() HAProxyState {
	return HAProxyState{}
}

func (a *haProxyAction) Describe() action_kit_api.ActionDescription {
	return a.description
}

// Prepare validates input parameters and prepares the state for execution
func (a *haProxyAction) Prepare(_ context.Context, state *HAProxyState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	var err error
	state.ExecutionId = request.ExecutionId
	state.Namespace = request.Target.Attributes["k8s.namespace"][0]
	state.IngressName = request.Target.Attributes["k8s.ingress"][0]

	state.AnnotationKey = haProxyAnnotationKey

	var ingressClassName string
	if ingressClass := request.Target.Attributes["k8s.ingress.class"]; len(ingressClass) > 0 {
		ingressClassName = ingressClass[0]
	}
	if err = checkHAProxyControllerSupportsConfigSnippets(ingressClassName); err != nil {
		return nil, extension_kit.AsExtensionError(err, "The HAProxy ingress controller doesn't support this action")
	}

	state.Matcher, err = parseRequestMatcher(request.Config)
	if err != nil {
		return nil, extension_kit.AsExtensionError(err, "Invalid request conditions")
	}

	ingress, err := client.K8S.IngressByNamespaceAndName(state.Namespace, state.IngressName, true)
	if err != nil {
		return nil, extension_kit.AsExtensionError(err, fmt.Sprintf("Failed to read ingress \"%s/%s\"", state.Namespace, state.IngressName))
	}

	existingSnippet := strings.Split(ingress.Annotations[state.AnnotationKey], "\n")
	if err = checkHAProxyRuleConflicts(existingSnippet, state.Matcher); err != nil {
		return nil, extension_kit.AsExtensionError(err, fmt.Sprintf("Ingress \"%s/%s\" already has a conflicting rule", state.Namespace, state.IngressName))
	}

	if a.checkExistingFn != nil {
		if err = a.checkExistingFn(existingSnippet); err != nil {
			return nil, extension_kit.AsExtensionError(err, fmt.Sprintf("Ingress \"%s/%s\" already has a conflicting rule", state.Namespace, state.IngressName))
		}
	}

	state.AnnotationConfig = a.annotationConfigFn(state, request.Config)
	return nil, nil
}

// Start applies the HAProxy configuration to begin blocking traffic
func (a *haProxyAction) Start(ctx context.Context, state *HAProxyState) (*action_kit_api.StartResult, error) {
	log.Debug().Msgf("Adding new %s configuration: %s", a.description.Label, state.AnnotationConfig)

	_, err := client.K8S.UpdateIngressAnnotation(context.Background(), state.Namespace, state.IngressName, state.AnnotationKey, state.AnnotationConfig)
	if err != nil {
		return nil, extension_kit.AsExtensionError(err, fmt.Sprintf("Failed to add the \"%s\" rule to ingress \"%s/%s\"", a.description.Label, state.Namespace, state.IngressName))
	}
	execlog.Info(ctx, "Added the \"%s\" rule to annotation %s of ingress \"%s/%s\"", a.description.Label, state.AnnotationKey, state.Namespace, state.IngressName)
	return nil, nil
}

// Stop removes the HAProxy configuration to stop blocking traffic
func (a *haProxyAction) Stop(ctx context.Context, state *HAProxyState) (*action_kit_api.StopResult, error) {
	removed, err := client.K8S.RemoveIngressAnnotationBlock(
		context.Background(),
		state.Namespace,
		state.IngressName,
		state.AnnotationKey,
		state.ExecutionId,
		getHAProxyStartMarker(state.ExecutionId),
		getHAProxyEndMarker(state.ExecutionId),
	)
	if err != nil {
		return nil, extension_kit.AsExtensionError(err, fmt.Sprintf("Failed to remove the \"%s\" rule from ingress \"%s/%s\"", a.description.Label, state.Namespace, state.IngressName))
	}
	logRuleRemoved(ctx, removed, a.description.Label, state.Namespace, state.IngressName)
	return nil, nil
}

func getConditionsParameters() []action_kit_api.ActionParameter {
	return []action_kit_api.ActionParameter{
		{
			Name:  "-conditions-separator-",
			Label: "-",
			Type:  action_kit_api.ActionParameterTypeSeparator,
		},
		{
			Name:  "-conditions-header-",
			Type:  action_kit_api.ActionParameterTypeHeader,
			Label: "Conditions",
		},
		{
			Name:        "conditionPathPattern",
			Label:       "Path pattern",
			Description: new("The path patterns to compare against the request URL."),
			Type:        action_kit_api.ActionParameterTypeRegex,
			Required:    new(false),
		},
		{
			Name:         "conditionHttpMethod",
			Label:        "HTTP method",
			Description:  new("The name of the request method."),
			Type:         action_kit_api.ActionParameterTypeString,
			DefaultValue: new("*"),
			Required:     new(false),
			Options: new([]action_kit_api.ParameterOption{
				action_kit_api.ExplicitParameterOption{
					Label: "*",
					Value: "*",
				},
				action_kit_api.ExplicitParameterOption{
					Label: "GET",
					Value: "GET",
				},
				action_kit_api.ExplicitParameterOption{
					Label: "POST",
					Value: "POST",
				},
				action_kit_api.ExplicitParameterOption{
					Label: "PUT",
					Value: "PUT",
				},
				action_kit_api.ExplicitParameterOption{
					Label: "PATCH",
					Value: "PATCH",
				},
				action_kit_api.ExplicitParameterOption{
					Label: "HEAD",
					Value: "HEAD",
				},
				action_kit_api.ExplicitParameterOption{
					Label: "DELETE",
					Value: "DELETE",
				},
			}),
		},
		{
			Name:        "conditionHttpHeader",
			Label:       "HTTP header",
			Type:        action_kit_api.ActionParameterTypeKeyValue,
			Description: new("The name of the HTTP header field and a regular expression its value must match."),
			Required:    new(false),
		},
	}
}

func getHAProxyStartMarker(executionId uuid.UUID) string {
	return fmt.Sprintf("# BEGIN STEADYBIT - %s\n", executionId)
}

func getHAProxyEndMarker(executionId uuid.UUID) string {
	return fmt.Sprintf("# END STEADYBIT - %s\n", executionId)
}

// checkHAProxyRuleConflicts checks if the new rules would conflict with existing ones
func checkHAProxyRuleConflicts(lines []string, matcher RequestMatcher) error {
	if matcher.PathPattern == "" {
		return nil
	}

	for _, line := range lines {
		if strings.Contains(line, fmt.Sprintf("path_reg %s", matcher.PathPattern)) {
			return fmt.Errorf("a rule for path %s already exists", matcher.PathPattern)
		}
	}
	return nil
}
