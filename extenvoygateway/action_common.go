// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package extenvoygateway

import (
	"context"
	"fmt"

	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_sdk/execlog"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kit/extbuild"
	"github.com/steadybit/extension-kit/extutil"
	"github.com/steadybit/extension-kubernetes/v2/client"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ActionState is shared by all three Envoy Gateway HTTPRoute attacks.
type ActionState struct {
	Namespace   string         `json:"namespace"`
	RouteName   string         `json:"routeName"`
	SectionName string         `json:"sectionName"`
	PolicyName  string         `json:"policyName"`
	ExecutionId string         `json:"executionId"`
	FaultSpec   map[string]any `json:"faultSpec"`
}

// backendTrafficPolicyAction is the common attack implementation. Each attack supplies a description
// and a buildFaultSpecFn that produces the faultInjection/responseOverride portion of the BTP spec.
type backendTrafficPolicyAction struct {
	k8s              *client.Client
	description      action_kit_api.ActionDescription
	subtype          string
	buildFaultSpecFn func(config map[string]any) (map[string]any, error)
}

func (a *backendTrafficPolicyAction) NewEmptyState() ActionState {
	return ActionState{}
}

func (a *backendTrafficPolicyAction) Describe() action_kit_api.ActionDescription {
	return a.description
}

func (a *backendTrafficPolicyAction) Prepare(ctx context.Context, state *ActionState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	namespace := request.Target.Attributes["k8s.namespace"]
	routeName := request.Target.Attributes[attrHttpRoute]
	if len(namespace) == 0 || len(routeName) == 0 {
		return nil, extension_kit.ToError("Missing required target attributes k8s.namespace and/or k8s.envoy-gateway.http-route", nil)
	}

	state.Namespace = namespace[0]
	state.RouteName = routeName[0]
	state.SectionName = extutil.ToString(request.Config["sectionName"])
	state.ExecutionId = request.ExecutionId.String()
	state.PolicyName = fmt.Sprintf("steadybit-%s-%s", a.subtype, request.ExecutionId.String())

	faultSpec, err := a.buildFaultSpecFn(request.Config)
	if err != nil {
		return nil, extension_kit.ToError("Failed to build the fault configuration", err)
	}
	state.FaultSpec = faultSpec

	if err := a.checkConflict(ctx, state); err != nil {
		return nil, err
	}

	return nil, nil
}

func (a *backendTrafficPolicyAction) Start(ctx context.Context, state *ActionState) (*action_kit_api.StartResult, error) {
	// Re-check immediately before create to narrow the Prepare→Start window and catch a concurrent
	// attack that already created a policy on the same route. This is best-effort: List→Create is not
	// atomic, so two executions started at the same instant can still both create a policy, in which
	// case Envoy Gateway resolves the conflict oldest-wins. Fully closing the window would require
	// server-side admission control, which is out of scope.
	if err := a.checkConflict(ctx, state); err != nil {
		return nil, err
	}

	policy := buildBackendTrafficPolicy(state.Namespace, state.PolicyName, state.ExecutionId, state.RouteName, state.SectionName, state.FaultSpec)
	_, err := a.k8s.DynamicClient().Resource(client.BackendTrafficPolicyGVR).Namespace(state.Namespace).Create(ctx, policy, metav1.CreateOptions{})
	if err != nil {
		return nil, extension_kit.ToError(fmt.Sprintf("Failed to create BackendTrafficPolicy \"%s/%s\"", state.Namespace, state.PolicyName), err)
	}

	execlog.Info(ctx, "Applied BackendTrafficPolicy \"%s/%s\" to %s", state.Namespace, state.PolicyName, routeDescription(state))
	return &action_kit_api.StartResult{}, nil
}

// routeDescription names the HTTPRoute and, if set, its section, as the run log shows them.
func routeDescription(state *ActionState) string {
	if state.SectionName != "" {
		return fmt.Sprintf("section \"%s\" of HTTPRoute \"%s/%s\"", state.SectionName, state.Namespace, state.RouteName)
	}
	return fmt.Sprintf("HTTPRoute \"%s/%s\"", state.Namespace, state.RouteName)
}

func (a *backendTrafficPolicyAction) Stop(ctx context.Context, state *ActionState) (*action_kit_api.StopResult, error) {
	err := a.k8s.DynamicClient().Resource(client.BackendTrafficPolicyGVR).Namespace(state.Namespace).Delete(ctx, state.PolicyName, metav1.DeleteOptions{})
	if k8sErrors.IsNotFound(err) {
		execlog.Info(ctx, "BackendTrafficPolicy \"%s/%s\" was already gone, nothing to remove", state.Namespace, state.PolicyName)
		return nil, nil
	}
	if err != nil {
		return nil, extension_kit.ToError(fmt.Sprintf("Failed to delete BackendTrafficPolicy \"%s/%s\"", state.Namespace, state.PolicyName), err)
	}

	execlog.Info(ctx, "Removed BackendTrafficPolicy \"%s/%s\" from %s", state.Namespace, state.PolicyName, routeDescription(state))
	return nil, nil
}

func (a *backendTrafficPolicyAction) checkConflict(ctx context.Context, state *ActionState) error {
	list, err := a.k8s.DynamicClient().Resource(client.BackendTrafficPolicyGVR).Namespace(state.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return extension_kit.ToError(fmt.Sprintf("Failed to list the BackendTrafficPolicies in namespace \"%s\"", state.Namespace), err)
	}
	if conflict := findConflictingPolicy(list.Items, state.RouteName, state.SectionName, state.PolicyName); conflict != "" {
		return &extension_kit.ExtensionError{
			Title:  fmt.Sprintf("BackendTrafficPolicy \"%s/%s\" already targets HTTPRoute \"%s/%s\"", state.Namespace, conflict, state.Namespace, state.RouteName),
			Detail: new("Envoy Gateway resolves conflicts oldest-wins, so this attack would have no effect. Remove the existing policy or target a different route."),
		}
	}
	return nil
}

// percentageFromConfig extracts the traffic percentage as a float (Envoy Gateway's percentage field
// is a float32 with 0.0001% accuracy). Defaults to 100 when unset.
func percentageFromConfig(config map[string]any) float64 {
	switch v := config["percentage"].(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case nil:
		return 100
	default:
		return float64(extutil.ToInt64(v))
	}
}

// getCommonActionDescription returns the base action description with duration, percentage and the
// advanced sectionName parameter, plus the HTTPRoute target selection.
func getCommonActionDescription(id, label, description string) action_kit_api.ActionDescription {
	return action_kit_api.ActionDescription{
		Id:          id,
		Label:       label,
		Version:     extbuild.GetSemverVersionStringOrUnknown(),
		Description: description,
		Technology:  new("Kubernetes"),
		Category:    new("Network"),
		Icon:        new(EnvoyGatewayIcon),
		TargetSelection: new(action_kit_api.TargetSelection{
			TargetType: EnvoyGatewayHttpRouteTargetType,
			SelectionTemplates: new([]action_kit_api.TargetSelectionTemplate{
				{
					Label:       "HTTP route",
					Description: new("Find HTTP route by cluster, namespace and route name"),
					Query:       "k8s.cluster-name=\"\" AND k8s.namespace=\"\" AND k8s.envoy-gateway.http-route=\"\"",
				},
			}),
		}),
		TimeControl: action_kit_api.TimeControlExternal,
		Kind:        action_kit_api.Attack,
		Parameters: []action_kit_api.ActionParameter{
			{
				Name:         "duration",
				Label:        "Duration",
				Description:  new("The duration of the attack. The HTTP route will be affected for the specified duration."),
				Type:         action_kit_api.ActionParameterTypeDuration,
				DefaultValue: new("30s"),
				Required:     new(true),
			},
			{
				Name:         "percentage",
				Label:        "Traffic percentage",
				Description:  new("The percentage of requests the fault is applied to."),
				Type:         action_kit_api.ActionParameterTypePercentage,
				DefaultValue: new("50"),
				Required:     new(true),
			},
		},
		Prepare: action_kit_api.MutatingEndpointReference{},
		Start:   action_kit_api.MutatingEndpointReference{},
		Stop:    new(action_kit_api.MutatingEndpointReference{}),
	}
}

// withSectionNameParameter appends the advanced sectionName parameter in the "Traffic filter" group. Call it after
// the attack's own parameters so it renders last.
func withSectionNameParameter(desc action_kit_api.ActionDescription) action_kit_api.ActionDescription {
	desc.Parameters = append(desc.Parameters, action_kit_api.ActionParameter{
		Name:        "sectionName",
		Label:       "Route rule name",
		Description: new("Optional: restrict the attack to a single named route rule (spec.rules[].name) instead of the whole route."),
		Type:        action_kit_api.ActionParameterTypeString,
		Required:    new(false),
		Advanced:    new(true),
		Group:       new(groupTrafficFilter),
	})
	var groups []action_kit_api.ParameterGroup
	if desc.ParameterGroups != nil {
		groups = *desc.ParameterGroups
	}
	desc.ParameterGroups = new(append(groups, trafficFilterGroup))
	return desc
}
