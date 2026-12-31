// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2024 Steadybit GmbH

package extcommon

import (
	"context"
	"fmt"
	"time"

	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_sdk"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kit/extbuild"
	"github.com/steadybit/extension-kit/extconversion"
	"github.com/steadybit/extension-kit/extutil"
	"github.com/steadybit/extension-kubernetes/v2/client"
)

const (
	PodCountMin1                      CheckMode = "podCountMin1"
	PodCountEquals0                   CheckMode = "podCountEquals0"
	PodCountEqualsDesiredCount        CheckMode = "podCountEqualsDesiredCount"
	PodCountGreaterEqualsDesiredCount CheckMode = "podCountGreaterEqualsDesiredCount"
	PodCountLessThanDesiredCount      CheckMode = "podCountLessThanDesiredCount"
	PodCountDecreased                 CheckMode = "podCountDecreased"
	PodCountIncreased                 CheckMode = "podCountIncreased"
)

const (
	// StatusCheckModeAtLeastOnce requires the condition to be fulfilled at least once within the duration.
	StatusCheckModeAtLeastOnce StatusCheckMode = "atLeastOnce"
	// StatusCheckModeAllTheTime requires the condition to be fulfilled during the complete duration.
	StatusCheckModeAllTheTime StatusCheckMode = "allTheTime"
)

type PodCountCheckAction struct {
	Client                       *client.Client
	ActionId                     string
	TargetType                   string
	TargetTypeLabel              string
	SelectionTemplates           *action_kit_api.TargetSelectionTemplates
	GetTarget                    func(request action_kit_api.PrepareActionRequestBody) string
	GetDesiredAndCurrentPodCount func(k8s *client.Client, namespace string, target string) (*int32, int32, error)
	// GetPodCountMetrics is optional. When set, Status() emits pod-count metric
	// series each tick so the widget can render alongside the check.
	GetPodCountMetrics func(k8s *client.Client, namespace string, target string) (*PodCountMetrics, error)
	// MetricLabelKey is the k8s label key used to identify the resource in emitted
	// metrics (e.g. "k8s.deployment" or "k8s.statefulset"). Required when
	// GetPodCountMetrics is set.
	MetricLabelKey string
	// Widget is optional. When set it is included in Describe() so the platform
	// renders it next to the check timeline. Pass an action_kit_api.PredefinedWidget
	// or any other concrete widget type.
	Widget any
}

type CheckMode string

type StatusCheckMode string

type PodCountCheckState struct {
	Timeout           time.Time
	PodCountCheckMode CheckMode
	StatusCheckMode   StatusCheckMode
	FailEarly         bool
	Namespace         string
	Target            string
	MetricLabelKey    string
	InitialCount      int
	LastMetrics       map[string]int32
	// DeviationError is set in 'All the time' + fail-at-end mode (FailEarly = false) to remember the
	// first observed violation during the step (preserving its original status) so it can be reported
	// once the step ends.
	DeviationError *action_kit_api.ActionKitError
}

type PodCountCheckConfig struct {
	Duration          int
	PodCountCheckMode CheckMode
	StatusCheckMode   StatusCheckMode
}

var _ action_kit_sdk.Action[PodCountCheckState] = (*PodCountCheckAction)(nil)
var _ action_kit_sdk.ActionWithStatus[PodCountCheckState] = (*PodCountCheckAction)(nil)

func (f PodCountCheckAction) NewEmptyState() PodCountCheckState {
	return PodCountCheckState{}
}

func (f PodCountCheckAction) Describe() action_kit_api.ActionDescription {
	return action_kit_api.ActionDescription{
		Id:          f.ActionId,
		Label:       f.TargetTypeLabel + " pod count",
		Description: "Verify " + labelInText(f.TargetTypeLabel) + " pod counts.",
		Version:     extbuild.GetSemverVersionStringOrUnknown(),
		Icon:        new("data:image/svg+xml;base64,PHN2ZyB3aWR0aD0iMjQiIGhlaWdodD0iMjQiIHZpZXdCb3g9IjAgMCAyNCAyNCIgZmlsbD0ibm9uZSIgeG1sbnM9Imh0dHA6Ly93d3cudzMub3JnLzIwMDAvc3ZnIj4KPHBhdGggZmlsbC1ydWxlPSJldmVub2RkIiBjbGlwLXJ1bGU9ImV2ZW5vZGQiIGQ9Ik0xMiA1LjY2MjY4QzEzLjU3IDUuNjYyNjggMTUgNi4yNjI2OCAxNi4wNyA3LjI1MjY4TDE5LjUgNS4zNTI2OEwxOS41IDUuMzUyNjZDMTkuNDMgNS4zMTI2NyAxOS4zNiA1LjI3MjY4IDE5LjI5IDUuMjQyNjhMMTMuMDggMi4yOTI2OEMxMi4yNSAxLjg5MjY4IDExLjI3IDEuOTAyNjggMTAuNDUgMi4zMjI2OEw0LjY2MDAyIDUuMjIyNjhDNC42MDkwMyA1LjI0NDU0IDQuNTYzMzUgNS4yNzE2OSA0LjUxNTI0IDUuMzAwMjlMNC41MTUyMiA1LjMwMDNDNC40OTcyOSA1LjMxMDk2IDQuNDc5MDMgNS4zMjE4MiA0LjQ2MDAyIDUuMzMyNjhMNy45MzAwMiA3LjI2MjY4QzkuMDAwMDIgNi4yNzI2OCAxMC40MyA1LjY3MjY4IDEyIDUuNjcyNjhWNS42NjI2OFpNNi42OSA4Ljg2MjY4QzYuMjUwNzIgOS42OTEzMiA2LjAwMDgyIDEwLjY0OTUgNiAxMS42NTc3TDYgMTEuNjUyN1YxMS42NjI3TDYgMTEuNjU3N0M2LjAwMjQyIDE0LjYzNTQgOC4xNjE1OSAxNy4wOTMgMTEgMTcuNTcyN1YyMS4yMTI3QzEwLjgxIDIxLjE2MjcgMTAuNjMgMjEuMDkyNyAxMC40NSAyMS4wMDI3TDQuNjYgMTguMTAyN0MzLjY0IDE3LjU5MjcgMyAxNi41NjI3IDMgMTUuNDIyN1Y3LjkwMjY4QzMgNy41NjI2OCAzLjA2IDcuMjIyNjggMy4xNyA2LjkwMjY4TDYuNjkgOC44NjI2OFpNMjAuODA1IDYuOTE1NDZMMjAuODEgNi45MTI2OEwyMC44IDYuOTAyNjhMMjAuODA1IDYuOTE1NDZaTTIwLjgwNSA2LjkxNTQ2TDE3LjMgOC44NjI2OEMxNy43NCA5LjcwMjY4IDE3Ljk5IDEwLjY1MjcgMTcuOTkgMTEuNjYyN0MxNy45OSAxNC42MzI3IDE1LjgzIDE3LjEwMjcgMTIuOTkgMTcuNTgyN1YyMS4wNzI3QzEyLjk5IDIxLjA3MjcgMTMuMDQgMjEuMDUyNyAxMy4wNyAyMS4wMzI3TDE5LjI4IDE4LjA4MjdDMjAuMzMgMTcuNTgyNyAyMC45OSAxNi41MzI3IDIwLjk5IDE1LjM3MjdWNy45NDI2OEMyMC45OSA3LjU4NzMzIDIwLjkzMTUgNy4yNDE3MSAyMC44MDUgNi45MTU0NlpNMTQgOS42ODI2OEMxNC4yNyA5LjQwMjY4IDE0LjcxIDkuMzkyNjggMTQuOTkgOS42NjI2OEwxNC45OCA5LjY1MjY4QzE1LjI2IDkuOTIyNjggMTUuMjcgMTAuMzYyNyAxNSAxMC42NDI3TDExLjY2IDE0LjE0MjdDMTEuNTMgMTQuMjcyNyAxMS4zNSAxNC4zNTI3IDExLjE2IDE0LjM1MjdDMTAuOTcgMTQuMzUyNyAxMC43OSAxNC4yODI3IDEwLjY2IDE0LjE0MjdMOSAxMi4zOTI3QzguNzQgMTIuMTEyNyA4Ljc0IDExLjY3MjcgOS4wMiAxMS40MDI3QzkuMyAxMS4xNDI3IDkuNzQgMTEuMTQyNyAxMC4wMSAxMS40MjI3TDExLjE3IDEyLjY1MjdMMTQgOS42ODI2OFoiIGZpbGw9IiMxRDI2MzIiLz4KPC9zdmc+Cg=="),
		Technology:  new("Kubernetes"),
		Category:    new("Monitoring"),

		Kind:        action_kit_api.Check,
		TimeControl: action_kit_api.TimeControlInternal,
		TargetSelection: new(action_kit_api.TargetSelection{
			TargetType:          f.TargetType,
			QuantityRestriction: extutil.Ptr(action_kit_api.QuantityRestrictionAll),
			SelectionTemplates:  f.SelectionTemplates,
		}),
		Parameters: []action_kit_api.ActionParameter{
			{
				Name:         "duration",
				Label:        "Duration",
				Description:  new("How long should the check run for the specified pod count?"),
				Type:         action_kit_api.ActionParameterTypeDuration,
				DefaultValue: new("10s"),
				Order:        new(1),
				Required:     new(true),
			},
			{
				Name:         "podCountCheckMode",
				Label:        "Pod count",
				Description:  new("How many pods are required to let the check pass?"),
				Type:         action_kit_api.ActionParameterTypeString,
				DefaultValue: new("podCountEqualsDesiredCount"),
				Order:        new(2),
				Required:     new(true),
				Options: new([]action_kit_api.ParameterOption{
					action_kit_api.ExplicitParameterOption{
						Label: "Ready count > 0",
						Value: string(PodCountMin1),
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Ready count = 0",
						Value: string(PodCountEquals0),
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Ready count = desired count",
						Value: string(PodCountEqualsDesiredCount),
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Ready count >= desired count",
						Value: string(PodCountGreaterEqualsDesiredCount),
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Ready count < desired count",
						Value: string(PodCountLessThanDesiredCount),
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Actual count increases",
						Value: string(PodCountIncreased),
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Actual count decreases",
						Value: string(PodCountDecreased),
					},
				}),
			},
			{
				Name:         "statusCheckMode",
				Label:        "Check mode",
				Description:  new("How often should the status be expected? \"At least once\": the condition has to be fulfilled at least once within the given duration. \"All the time\": the condition has to be fulfilled during the complete duration."),
				Type:         action_kit_api.ActionParameterTypeString,
				DefaultValue: new(string(StatusCheckModeAtLeastOnce)),
				Order:        new(3),
				Required:     new(true),
				Options: new([]action_kit_api.ParameterOption{
					action_kit_api.ExplicitParameterOption{
						Label: "All the time",
						Value: string(StatusCheckModeAllTheTime),
					},
					action_kit_api.ExplicitParameterOption{
						Label: "At least once",
						Value: string(StatusCheckModeAtLeastOnce),
					},
				}),
			},
			{
				Name:         "failEarly",
				Label:        "Fail early",
				Description:  new("If enabled, the check fails as soon as the condition is violated. If disabled, the check keeps collecting events for the whole duration and only fails at the end of the step. Only affects the \"All the time\" mode; \"At least once\" can only be evaluated at the end of the step."),
				Type:         action_kit_api.ActionParameterTypeBoolean,
				DefaultValue: new("true"),
				Required:     new(false),
				Order:        new(4),
			},
		},
		Widgets: func() *[]action_kit_api.Widget {
			if f.Widget == nil {
				return nil
			}
			return &[]action_kit_api.Widget{f.Widget}
		}(),
		Prepare: action_kit_api.MutatingEndpointReference{},
		Start:   action_kit_api.MutatingEndpointReference{},
		Status: new(action_kit_api.MutatingEndpointReferenceWithCallInterval{
			CallInterval: new("1s"),
		}),
	}
}

func (f PodCountCheckAction) Prepare(_ context.Context, state *PodCountCheckState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	var config PodCountCheckConfig
	if err := extconversion.Convert(request.Config, &config); err != nil {
		return nil, extension_kit.ToError("Failed to unmarshal the config", err)
	}

	namespace := request.Target.Attributes["k8s.namespace"][0]
	target := f.GetTarget(request)
	desired, current, err := f.GetDesiredAndCurrentPodCount(f.Client, namespace, target)
	if err != nil {
		return nil, err
	}
	if desired == nil && (config.PodCountCheckMode == PodCountEqualsDesiredCount || config.PodCountCheckMode == PodCountGreaterEqualsDesiredCount || config.PodCountCheckMode == PodCountLessThanDesiredCount) {
		return nil, extension_kit.ToError(fmt.Sprintf("%s/%s has no desired count", namespace, target), nil)
	}

	statusCheckMode := config.StatusCheckMode
	if statusCheckMode == "" {
		statusCheckMode = StatusCheckModeAtLeastOnce
	}

	// Default to failing early to preserve the previous behavior for experiments that don't set this parameter.
	failEarly := true
	if request.Config["failEarly"] != nil {
		failEarly = extutil.ToBool(request.Config["failEarly"])
	}

	state.Timeout = time.Now().Add(time.Millisecond * time.Duration(config.Duration))
	state.PodCountCheckMode = config.PodCountCheckMode
	state.StatusCheckMode = statusCheckMode
	state.FailEarly = failEarly
	state.Namespace = namespace
	state.Target = target
	state.MetricLabelKey = f.MetricLabelKey
	state.InitialCount = int(current)
	state.LastMetrics = make(map[string]int32)
	return nil, nil
}

func (f PodCountCheckAction) Start(ctx context.Context, state *PodCountCheckState) (*action_kit_api.StartResult, error) {
	statusResult, err := f.Status(ctx, state)
	if statusResult == nil {
		return nil, err
	}
	return &action_kit_api.StartResult{
		Artifacts: statusResult.Artifacts,
		Error:     statusResult.Error,
		Messages:  statusResult.Messages,
		Metrics:   statusResult.Metrics,
	}, err
}

func (f PodCountCheckAction) Status(_ context.Context, state *PodCountCheckState) (*action_kit_api.StatusResult, error) {
	now := time.Now()

	desired, current, err := f.GetDesiredAndCurrentPodCount(f.Client, state.Namespace, state.Target)
	if err != nil {
		return nil, err
	}

	readyCount := int(current)
	desiredCount := 0
	if desired != nil {
		desiredCount = int(*desired)
	}

	var checkError *action_kit_api.ActionKitError
	switch state.PodCountCheckMode {
	case PodCountMin1:
		if !(readyCount >= 1) {
			checkError = new(action_kit_api.ActionKitError{
				Title:  fmt.Sprintf("%s/%s has no ready pods", state.Namespace, state.Target),
				Status: extutil.Ptr(action_kit_api.Failed),
			})
		}
	case PodCountEquals0:
		if !(readyCount == 0) {
			checkError = new(action_kit_api.ActionKitError{
				Title:  fmt.Sprintf("%s/%s has %d ready pods, expected 0", state.Namespace, state.Target, readyCount),
				Status: extutil.Ptr(action_kit_api.Failed),
			})
		}
	case PodCountEqualsDesiredCount:
		if !(readyCount == desiredCount) {
			checkError = new(action_kit_api.ActionKitError{
				Title:  fmt.Sprintf("%s/%s has %d of desired %d pods ready", state.Namespace, state.Target, readyCount, desiredCount),
				Status: extutil.Ptr(action_kit_api.Failed),
			})
		}
	case PodCountGreaterEqualsDesiredCount:
		if !(readyCount >= desiredCount) {
			checkError = new(action_kit_api.ActionKitError{
				Title:  fmt.Sprintf("%s/%s has %d of desired %d pods ready", state.Namespace, state.Target, readyCount, desiredCount),
				Status: extutil.Ptr(action_kit_api.Failed),
			})
		}
	case PodCountLessThanDesiredCount:
		if !(readyCount < desiredCount) {
			checkError = new(action_kit_api.ActionKitError{
				Title:  fmt.Sprintf("%s/%s has all %d desired pods ready", state.Namespace, state.Target, desiredCount),
				Status: extutil.Ptr(action_kit_api.Failed),
			})
		}
	case PodCountDecreased:
		if !(readyCount < state.InitialCount) {
			checkError = new(action_kit_api.ActionKitError{
				Title:  fmt.Sprintf("%s/%s's pod count didn't decrease", state.Namespace, state.Target),
				Detail: new(fmt.Sprintf("Initial count: %d, current count: %d.", state.InitialCount, readyCount)),
				Status: extutil.Ptr(action_kit_api.Failed),
			})
		}
	case PodCountIncreased:
		if !(readyCount > state.InitialCount) {
			checkError = new(action_kit_api.ActionKitError{
				Title:  fmt.Sprintf("%s/%s's pod count didn't increase", state.Namespace, state.Target),
				Detail: new(fmt.Sprintf("Initial count: %d, current count: %d.", state.InitialCount, readyCount)),
				Status: extutil.Ptr(action_kit_api.Failed),
			})
		}
	default:
		checkError = new(action_kit_api.ActionKitError{
			Title:  fmt.Sprintf("Unknown check mode \"%s\"", state.PodCountCheckMode),
			Status: extutil.Ptr(action_kit_api.Errored),
		})
	}

	// Determine whether this is the completing tick before deciding on metric emission.
	completing := false
	if state.StatusCheckMode == StatusCheckModeAllTheTime {
		completing = (checkError != nil && state.FailEarly) || now.After(state.Timeout)
	} else {
		completing = checkError == nil || now.After(state.Timeout)
	}

	var metrics []action_kit_api.Metric
	if f.GetPodCountMetrics != nil {
		counts, metricsErr := f.GetPodCountMetrics(f.Client, state.Namespace, state.Target)
		if metricsErr == nil && counts != nil {
			// Always emit on the completing tick so the widget has a final data point.
			if completing || podCountMetricsChanged(state, counts) {
				metrics = BuildPodCountMetrics(state.MetricLabelKey, state.Namespace, state.Target, *counts, now)
				state.LastMetrics["desired"] = counts.Desired
				state.LastMetrics["current"] = counts.Current
				state.LastMetrics["ready"] = counts.Ready
				state.LastMetrics["available"] = counts.Available
			}
		}
	}

	metricsPtr := func() *[]action_kit_api.Metric {
		if len(metrics) == 0 {
			return nil
		}
		return &metrics
	}()

	if state.StatusCheckMode == StatusCheckModeAllTheTime {
		// The condition must hold for the complete duration. With fail early (default) the check fails
		// fast on the first violation; otherwise it keeps collecting events and reports a violation
		// only once the duration has elapsed.
		if checkError != nil {
			if state.FailEarly {
				return &action_kit_api.StatusResult{
					Completed: true,
					Error:     checkError,
					Metrics:   metricsPtr,
				}, nil
			}
			// Remember the first violation (with its original status) to report at the end of the step.
			if state.DeviationError == nil {
				state.DeviationError = checkError
			}
		}
		if now.After(state.Timeout) {
			return &action_kit_api.StatusResult{
				Completed: true,
				Error:     state.DeviationError,
				Metrics:   metricsPtr,
			}, nil
		}
		return &action_kit_api.StatusResult{
			Completed: false,
			Metrics:   metricsPtr,
		}, nil
	}

	// StatusCheckModeAtLeastOnce (default): succeed as soon as the condition is fulfilled,
	// otherwise report the last error once the duration has elapsed.
	if now.After(state.Timeout) {
		return &action_kit_api.StatusResult{
			Completed: true,
			Error:     checkError,
			Metrics:   metricsPtr,
		}, nil
	}
	return &action_kit_api.StatusResult{
		Completed: checkError == nil,
		Metrics:   metricsPtr,
	}, nil
}

func podCountMetricsChanged(state *PodCountCheckState, counts *PodCountMetrics) bool {
	if _, firstEmission := state.LastMetrics["desired"]; !firstEmission {
		return true
	}
	return state.LastMetrics["desired"] != counts.Desired ||
		state.LastMetrics["current"] != counts.Current ||
		state.LastMetrics["ready"] != counts.Ready ||
		state.LastMetrics["available"] != counts.Available
}
