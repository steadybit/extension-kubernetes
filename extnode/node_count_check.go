// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2022 Steadybit GmbH

package extnode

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
	"github.com/steadybit/extension-kubernetes/v2/extcluster"
)

const (
	nodeCountAtLeast     = "nodeCountAtLeast"
	nodeCountDecreasedBy = "nodeCountDecreasedBy"
	nodeCountIncreasedBy = "nodeCountIncreasedBy"
)

type NodeCountCheckAction struct {
}

type NodeCountCheckState struct {
	Timeout            time.Time
	NodeCountCheckMode string
	Cluster            string
	NodeCount          int
	InitialNodeCount   int
}

type NodeCountCheckConfig struct {
	Duration           int
	NodeCountCheckMode string
	NodeCount          int
}

func NewNodeCountCheckAction() action_kit_sdk.Action[NodeCountCheckState] {
	return NodeCountCheckAction{}
}

var _ action_kit_sdk.Action[NodeCountCheckState] = (*NodeCountCheckAction)(nil)
var _ action_kit_sdk.ActionWithStatus[NodeCountCheckState] = (*NodeCountCheckAction)(nil)

func (f NodeCountCheckAction) NewEmptyState() NodeCountCheckState {
	return NodeCountCheckState{}
}

func (f NodeCountCheckAction) Describe() action_kit_api.ActionDescription {
	return action_kit_api.ActionDescription{
		Id:          NodeCountCheckActionId,
		Label:       "Node count",
		Description: "Verify node counts.",
		Version:     extbuild.GetSemverVersionStringOrUnknown(),
		Icon:        new("data:image/svg+xml;base64,PHN2ZyB3aWR0aD0iMjQiIGhlaWdodD0iMjQiIHZpZXdCb3g9IjAgMCAyNCAyNCIgZmlsbD0ibm9uZSIgeG1sbnM9Imh0dHA6Ly93d3cudzMub3JnLzIwMDAvc3ZnIj4KPHBhdGggZmlsbC1ydWxlPSJldmVub2RkIiBjbGlwLXJ1bGU9ImV2ZW5vZGQiIGQ9Ik02LjQ5IDkuNjNMMi41OSA4LjE2QzIuMjMgOC4wMyAyIDcuNjkgMiA3LjMxQzIgNi45MyAyLjIzIDYuNTkgMi41OSA2LjQ2TDExLjYgMy4wNkMxMS44IDIuOTggMTIuMDMgMi45OCAxMi4yMyAzLjA2TDIxLjI0IDYuNDZDMjEuNiA2LjU5IDIxLjgzIDYuOTMgMjEuODMgNy4zMUMyMS44MyA3LjY5IDIxLjU5IDguMDMgMjEuMjQgOC4xNkwxNy40OSA5LjU4QzE2LjU1IDcuNDcgMTQuNDcgNiAxMiA2QzkuNTMgNiA3LjQxIDcuNDkgNi40OSA5LjYzWk0xNCAxMC4wMUwxMS4xNyAxMi45OEwxMC4wMSAxMS43NUM5Ljc0IDExLjQ3IDkuMyAxMS40NyA5LjAyIDExLjczQzguNzQgMTIgOC43NCAxMi40NCA5IDEyLjcyTDEwLjY2IDE0LjQ3QzEwLjc5IDE0LjYxIDEwLjk3IDE0LjY4IDExLjE2IDE0LjY4QzExLjM1IDE0LjY4IDExLjUzIDE0LjYgMTEuNjYgMTQuNDdMMTUgMTAuOTdDMTUuMjcgMTAuNjkgMTUuMjYgMTAuMjUgMTQuOTggOS45OEMxNC43IDkuNzEgMTQuMjYgOS43MiAxMy45OSAxMEwxNCAxMC4wMVpNMy4yMTk5OCAxMS4yM0MyLjc0OTk4IDExLjA1IDIuMjI5OTggMTEuMjkgMi4wNTk5OCAxMS43NkMxLjg4OTk4IDEyLjIzIDIuMTE5OTggMTIuNzUgMi41ODk5OCAxMi45M0w2LjUxOTk4IDE0LjQxQzYuMjI5OTggMTMuNzUgNi4wNTk5OCAxMy4wNCA2LjAxOTk4IDEyLjI4TDMuMjE5OTggMTEuMjJWMTEuMjNaTTIwLjYgMTYuMDFMMTEuOTEgMTkuMjlMMy4yMTk5OCAxNi4wMUMyLjc0OTk4IDE1LjgzIDIuMjI5OTggMTYuMDcgMi4wNTk5OCAxNi41NEMxLjg4OTk4IDE3LjAxIDIuMTE5OTggMTcuNTMgMi41ODk5OCAxNy43MUwxMS42IDIxLjExQzExLjggMjEuMTkgMTIuMDMgMjEuMTkgMTIuMjMgMjEuMTFMMjEuMjQgMTcuNzFDMjEuNzEgMTcuNTMgMjEuOTQgMTcuMDEgMjEuNzcgMTYuNTRDMjEuNiAxNi4wNyAyMS4wOCAxNS44MyAyMC42MSAxNi4wMUgyMC42Wk0xNy45OCAxMi4yMkwyMC42IDExLjIzQzIxLjA3IDExLjA1IDIxLjU5IDExLjI5IDIxLjc2IDExLjc2QzIxLjkzIDEyLjIzIDIxLjcgMTIuNzUgMjEuMjMgMTIuOTNMMTcuNTIgMTQuMzNDMTcuOCAxMy42OCAxNy45NSAxMi45NyAxNy45OCAxMi4yMloiIGZpbGw9IiMxRDI2MzIiLz4KPC9zdmc+Cg=="),
		Technology:  new("Kubernetes"),
		Category:    new("Monitoring"),

		Kind:        action_kit_api.Check,
		TimeControl: action_kit_api.TimeControlInternal,
		TargetSelection: new(action_kit_api.TargetSelection{
			TargetType:          extcluster.ClusterTargetType,
			QuantityRestriction: extutil.Ptr(action_kit_api.QuantityRestrictionExactlyOne),
			SelectionTemplates: new([]action_kit_api.TargetSelectionTemplate{
				{
					Label:       "Cluster name",
					Description: new("Find cluster by name"),
					Query:       "k8s.cluster-name=\"\"",
				},
			}),
		}),
		Parameters: []action_kit_api.ActionParameter{
			{
				Name:         "duration",
				Label:        "Timeout",
				Description:  new("How long should the check wait for the specified node count?"),
				Type:         action_kit_api.ActionParameterTypeDuration,
				DefaultValue: new("10s"),
				Order:        new(1),
				Required:     new(true),
			},
			{
				Name:         "nodeCount",
				Label:        "Node count",
				Description:  new("How many nodes are required or should change to let the check pass?"),
				Type:         action_kit_api.ActionParameterTypeInteger,
				DefaultValue: new("1"),
				Order:        new(2),
				Required:     new(true),
			},
			{
				Name:         "nodeCountCheckMode",
				Label:        "Check type",
				Description:  new("How should the node count change?"),
				Type:         action_kit_api.ActionParameterTypeString,
				DefaultValue: new(nodeCountAtLeast),
				Order:        new(2),
				Required:     new(true),
				Options: new([]action_kit_api.ParameterOption{
					action_kit_api.ExplicitParameterOption{
						Label: "Actual count >= node count",
						Value: nodeCountAtLeast,
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Actual count increases by node count",
						Value: nodeCountIncreasedBy,
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Actual count decreases by node count",
						Value: nodeCountDecreasedBy,
					},
				}),
			},
		},
		Prepare: action_kit_api.MutatingEndpointReference{},
		Start:   action_kit_api.MutatingEndpointReference{},
		Status: new(action_kit_api.MutatingEndpointReferenceWithCallInterval{
			CallInterval: new("1s"),
		}),
	}
}

func (f NodeCountCheckAction) Prepare(_ context.Context, state *NodeCountCheckState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	return prepareNodeCountCheckInternal(client.K8S, state, request)
}

func prepareNodeCountCheckInternal(k8s *client.Client, state *NodeCountCheckState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	var config NodeCountCheckConfig
	if err := extconversion.Convert(request.Config, &config); err != nil {
		return nil, extension_kit.ToError("Failed to unmarshal the config", err)
	}
	state.Timeout = time.Now().Add(time.Millisecond * time.Duration(config.Duration))
	state.Cluster = request.Target.Attributes["k8s.cluster-name"][0]
	state.NodeCountCheckMode = config.NodeCountCheckMode
	state.NodeCount = config.NodeCount
	state.InitialNodeCount = k8s.NodesReadyCount()
	return nil, nil
}

func (f NodeCountCheckAction) Start(_ context.Context, _ *NodeCountCheckState) (*action_kit_api.StartResult, error) {
	return nil, nil
}

func (f NodeCountCheckAction) Status(_ context.Context, state *NodeCountCheckState) (*action_kit_api.StatusResult, error) {
	return statusNodeCountCheckInternal(client.K8S, state), nil
}

func statusNodeCountCheckInternal(k8s *client.Client, state *NodeCountCheckState) *action_kit_api.StatusResult {
	now := time.Now()
	readyCount := k8s.NodesReadyCount()

	var checkError *action_kit_api.ActionKitError
	if state.NodeCountCheckMode == nodeCountAtLeast && readyCount < state.NodeCount {
		checkError = new(action_kit_api.ActionKitError{
			Title:  fmt.Sprintf("Cluster \"%s\" has %d ready nodes, expected at least %d", state.Cluster, readyCount, state.NodeCount),
			Status: extutil.Ptr(action_kit_api.Failed),
		})
	} else if state.NodeCountCheckMode == nodeCountIncreasedBy && (state.NodeCount+state.InitialNodeCount) != readyCount {
		checkError = new(action_kit_api.ActionKitError{
			Title:  fmt.Sprintf("Cluster \"%s\" has %d ready nodes, expected %d", state.Cluster, readyCount, state.NodeCount+state.InitialNodeCount),
			Status: extutil.Ptr(action_kit_api.Failed),
		})
	} else if state.NodeCountCheckMode == nodeCountDecreasedBy && (state.InitialNodeCount-state.NodeCount) != readyCount {
		checkError = new(action_kit_api.ActionKitError{
			Title:  fmt.Sprintf("Cluster \"%s\" has %d ready nodes, expected %d", state.Cluster, readyCount, state.InitialNodeCount-state.NodeCount),
			Status: extutil.Ptr(action_kit_api.Failed),
		})
	}

	if now.After(state.Timeout) {
		return &action_kit_api.StatusResult{
			Completed: true,
			Error:     checkError,
		}
	} else {
		return &action_kit_api.StatusResult{
			Completed: checkError == nil,
		}
	}

}
