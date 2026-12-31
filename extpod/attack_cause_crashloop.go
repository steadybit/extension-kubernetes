// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2022 Steadybit GmbH

package extpod

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_sdk"
	"github.com/steadybit/action-kit/go/action_kit_sdk/execlog"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kit/extbuild"
	"github.com/steadybit/extension-kit/extconversion"
	"github.com/steadybit/extension-kubernetes/v2/client"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/wait"
)

// validSignal matches a signal given as a number (e.g. "15") or a name (e.g. "SIGTERM", "TERM").
// The signal reaches a "kill" invocation, so it is validated here to reject shell metacharacters
// and give a clean error. The ParameterOption list is only a UI hint and is not enforced by the
// platform, so this server-side check is what actually constrains the value.
var validSignal = regexp.MustCompile(`^[A-Za-z0-9]+$`)

type CrashLoopAction struct {
}

type CrashLoopState struct {
	Namespace string `json:"namespace"`
	Pod       string `json:"pod"`
	Container string `json:"container,omitempty"`
	Signal    string `json:"signal"`
	// SignalledContainers holds when each running container instance last received the signal.
	SignalledContainers map[string]time.Time `json:"signalledContainers,omitempty"`
}

type CrashLoopConfig struct {
	Container string `json:"container,omitempty"`
	Signal    string `json:"signal,omitempty"`
}

func NewCrashLoopAction() action_kit_sdk.Action[CrashLoopState] {
	return CrashLoopAction{}
}

var _ action_kit_sdk.Action[CrashLoopState] = (*CrashLoopAction)(nil)
var _ action_kit_sdk.ActionWithStatus[CrashLoopState] = (*CrashLoopAction)(nil)

func (f CrashLoopAction) NewEmptyState() CrashLoopState {
	return CrashLoopState{}
}

func (f CrashLoopAction) Describe() action_kit_api.ActionDescription {
	return action_kit_api.ActionDescription{
		Id:              CrashLoopActionId,
		Label:           "Cause crash loop",
		Description:     "Cause the containers of a pod to crash in a loop.",
		Version:         extbuild.GetSemverVersionStringOrUnknown(),
		Icon:            new("data:image/svg+xml;base64,PHN2ZyB3aWR0aD0iMjQiIGhlaWdodD0iMjQiIHZpZXdCb3g9IjAgMCAyNCAyNCIgZmlsbD0ibm9uZSIgeG1sbnM9Imh0dHA6Ly93d3cudzMub3JnLzIwMDAvc3ZnIj4KPHBhdGggZmlsbC1ydWxlPSJldmVub2RkIiBjbGlwLXJ1bGU9ImV2ZW5vZGQiIGQ9Ik0xNy44NDk2IDYuNzgwMDJDMTguMTE1NyA2Ljk0MTU4IDE4LjI0ODcgNy4yNDU2OCAxOC4yMTA3IDcuNTMwNzlMMTguMjIwMiA3LjU0MDI5QzE4LjI0ODcgNy44NDQ0IDE4LjEwNjEgOC4xNDg1MSAxNy44MjEgOC4zMDA1NkwxNC4xMTQ3IDEwLjI0ODhDMTQuMDAwNyAxMC4zMDU4IDEzLjg4NjYgMTAuMzM0MyAxMy43NjMxIDEwLjMzNDNDMTMuNDg3NSAxMC4zMzQzIDEzLjIyMTQgMTAuMTgyMiAxMy4wODgzIDkuOTI1NjVDMTIuODg4OCA5LjU1NTAxIDEzLjAzMTMgOS4wOTg4NSAxMy40MDIgOC44OTkyOEwxNS45OTY0IDcuNTMwNzlMMTAuMTcwOCA0LjY4OTI3QzkuODQ3NjggNC40NzA2OSA5LjM4MjAxIDQuNDgwMTkgOC45NzMzNyA0LjcxNzc4TDMuMzg1MzYgNy41NTkzQzQuNjM5ODEgOC4yMzQwNCA3Ljg4MDQ3IDkuOTczMTYgOS4xNjM0MyAxMC40NzY4QzkuNDg2NTUgMTAuNjA5OSA5Ljc2MjE1IDEwLjYxOTQgOS43NjIxNSAxMC42MTk0QzEwLjE3MDggMTAuNjI4OSAxMC41MDM0IDEwLjk4MDUgMTAuNDkzOSAxMS4zOTg3VjExLjQzNjdWMjEuMzQ4OEMxMC40OTM5IDIxLjY4MTQgMTAuMjc1MyAyMS45NTcgOS45NzEyMiAyMi4wNTJDOS44NjY2OSAyMi4wOTk1IDkuNzYyMTUgMjIuMTM3NSA5LjYzODYgMjIuMTM3NUM5LjE5MTk0IDIyLjEzNzUgOC43MjYyOCAyMi4wNDI1IDguMzA4MTMgMjEuODYxOUwyLjY1MzU5IDE4Ljk5MTlDMS42NjUyNCAxOC40OTc3IDEgMTcuMzg1OCAxIDE2LjIyNjRWOS4wMDM4MkMxIDcuNzg3MzggMS42MTc3MiA2Ljc1MTUxIDIuNjUzNTkgNi4yMjg4Mkw4LjI1MTExIDMuMzY4MjlDOS4xMTU5MiAyLjg3NDExIDEwLjE2MTMgMi44NzQxMSAxMC45NjkxIDMuMzg3M0wxNi44NDIyIDYuMjQ3ODNDMTcuMDQxOCA2LjM1MjM2IDE3LjE3NDggNi40MTg4OSAxNy4yODg5IDYuNDc1OTFMMTcuMjg4OSA2LjQ3NTkyQzE3LjQ3ODkgNi41NzA5NSAxNy42MzEgNi42NDY5OCAxNy44NDk2IDYuNzgwMDJaTTguOTkyMzcgMjAuNTAyOVYxMi4wMTY0SDguOTgyODdDOC44Njg4MyAxMS45ODc5IDguNzM1NzggMTEuOTQ5OSA4LjYwMjczIDExLjg5MjlDNy4xNzcyMiAxMS4zNDE3IDMuNjg5NDcgOS40NTk5OCAyLjUzMDA1IDguODMyNzVDMi41MzAwNSA4Ljg2MTI2IDIuNTI1MyA4Ljg4OTc4IDIuNTIwNTUgOC45MTgyOUMyLjUxNTc5IDguOTQ2OCAyLjUxMTA0IDguOTc1MzEgMi41MTEwNCA5LjAwMzgyVjE2LjIyNjRDMi41MTEwNCAxNi44MTU2IDIuODUzMTcgMTcuMzk1MyAzLjMyODM0IDE3LjYzMjlMOC45NDQ4NSAyMC40ODM5QzguOTU0MzYgMjAuNTAyOSA4Ljk5MjM3IDIwLjUwMjkgOC45OTIzNyAyMC41MDI5Wk0xOC41MjQzIDEwLjM2MjhDMTguNTI0MyAxMC4wMjA3IDE4LjI0ODcgOS43NTQ1OSAxNy45MTYxIDkuNzU0NTlDMTcuNTc0IDkuNzU0NTkgMTcuMzA3OSAxMC4wMzAyIDE3LjMwNzkgMTAuMzYyOFYxMS41Njk3QzE3LjMwNzkgMTEuOTExOSAxNy41NzQgMTIuMTc4IDE3LjkxNjEgMTIuMTc4QzE4LjI1ODIgMTIuMTc4IDE4LjUyNDMgMTEuOTAyNCAxOC41MjQzIDExLjU2OTdWMTAuMzYyOFpNMTEuNTY3OCAxMC40NDgzQzExLjg0MzQgMTAuMjc3MyAxMi4yMjM1IDEwLjM2MjggMTIuMzk0NiAxMC42NDc5TDEyLjM4NTEgMTAuNjM4NEwxNy4zMDc5IDE4LjYxMThWMTQuNTcyOEMxNy4zMDc5IDE0LjIzMDcgMTcuNTc0IDEzLjk2NDYgMTcuOTE2MSAxMy45NjQ2QzE4LjI1ODIgMTMuOTY0NiAxOC41MjQzIDE0LjI0MDIgMTguNTI0MyAxNC41NzI4VjE4LjY0OThMMjEuNjYwNCAxNC4zMzUyQzIxLjg2IDE0LjA2OTEgMjIuMjQwMSAxNC4wMDI2IDIyLjUwNjIgMTQuMjAyMkMyMi43NzIzIDE0LjQwMTggMjIuODM4OCAxNC43ODE5IDIyLjYzOTMgMTUuMDQ4TDE5LjkyMTMgMTguNzkyM0wyMS44NiAxNy43Mzc1QzIyLjE1NDYgMTcuNTg1NCAyMi41MTU3IDE3LjY4OTkgMjIuNjc3MyAxNy45ODQ2QzIyLjgyOTMgMTguMjc5MiAyMi43MjQ4IDE4LjY0MDMgMjIuNDMwMiAxOC44MDE4TDE5LjEyMyAyMC41OThDMTkuMTEzNSAxOS45NDIzIDE4LjU4MTMgMTkuNDEwMSAxNy45MTYxIDE5LjQxMDFDMTcuMjUwOCAxOS40MTAxIDE2LjcwOTEgMTkuOTUxOCAxNi43MDkxIDIwLjYxN0gxOS4xMjNIMjIuNzQzOEMyMy4wODU5IDIwLjYxNyAyMy4zNTIgMjAuODgzMSAyMy4zNTIgMjEuMjI1MkMyMy4zNTIgMjEuNTY3MyAyMy4wNzY0IDIxLjgzMzQgMjIuNzQzOCAyMS44MzM0SDExLjg4MTRDMTEuNTM5MyAyMS44MzM0IDExLjI3MzIgMjEuNTY3MyAxMS4yNzMyIDIxLjIyNTJDMTEuMjczMiAyMC44ODMxIDExLjU0ODggMjAuNjE3IDExLjg4MTQgMjAuNjE3SDE2LjU4NTZMMTIuMTg1NSAxOC4xMjcxQzExLjg5MDkgMTcuOTU2IDExLjc5NTkgMTcuNTk0OSAxMS45NTc0IDE3LjMwMDNDMTIuMTI4NSAxNy4wMDU3IDEyLjQ4OTYgMTYuOTEwNyAxMi43ODQyIDE3LjA3MjJMMTYuMTEwNCAxOC45NTM5TDExLjM2ODIgMTEuMjc1MUMxMS4xOTcyIDEwLjk5OTUgMTEuMjgyNyAxMC42MTk0IDExLjU2NzggMTAuNDQ4M1oiIGZpbGw9IiMxRDI2MzIiLz4KPC9zdmc+Cg=="),
		Technology:      new("Kubernetes"),
		Category:        new("State"),
		TargetSelection: new(targetSelectionTemplates),
		TimeControl:     action_kit_api.TimeControlExternal,
		Kind:            action_kit_api.Attack,
		ParameterGroups: new([]action_kit_api.ParameterGroup{crashBehaviorGroup}),
		Parameters: []action_kit_api.ActionParameter{
			{
				Name:         "duration",
				Label:        "Duration",
				Description:  new("How long should we cause the crash loop?"),
				Type:         action_kit_api.ActionParameterTypeDuration,
				DefaultValue: new("30s"),
				Required:     new(true),
			},
			{
				Label:       "Container",
				Description: new("By default all containers of the selected pods are killed. If you specify a container, only the selected container will be killed."),
				Name:        "container",
				Type:        action_kit_api.ActionParameterTypeString,
				Advanced:    new(true),
				Group:       new(groupCrashBehavior),
			},
			{
				Label:        "Signal",
				Description:  new("By default, the container will be killed by `kill -SIGTERM 1`. You can specify a different signal here."),
				Name:         "signal",
				Type:         action_kit_api.ActionParameterTypeString,
				DefaultValue: new("15"),
				Required:     new(true),
				Advanced:     new(true),
				Group:        new(groupCrashBehavior),
				Options: new([]action_kit_api.ParameterOption{
					action_kit_api.ExplicitParameterOption{
						Label: "SIGHUP (1)",
						Value: "1",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGINT (2)",
						Value: "2",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGQUIT (3)",
						Value: "3",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGILL (4)",
						Value: "4",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGABRT (6)",
						Value: "6",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGBUS (7)",
						Value: "7",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGFPE (8)",
						Value: "8",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGUSR1 (10)",
						Value: "10",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGSEGV (11)",
						Value: "11",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGUSR2 (12)",
						Value: "12",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGPIPE (13)",
						Value: "13",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGALRM (14)",
						Value: "14",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGTERM (15)",
						Value: "15",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "SIGTSTP (20)",
						Value: "20",
					},
				}),
			},
		},
		Prepare: action_kit_api.MutatingEndpointReference{},
		Start:   action_kit_api.MutatingEndpointReference{},
		Status: new(action_kit_api.MutatingEndpointReferenceWithCallInterval{
			CallInterval: new("2s"), //Containers are killed in the status endpoint
		}),
	}
}

func (f CrashLoopAction) Prepare(_ context.Context, state *CrashLoopState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	var config CrashLoopConfig
	if err := extconversion.Convert(request.Config, &config); err != nil {
		return nil, extension_kit.ToError("Failed to unmarshal the config", err)
	}

	namespace := request.Target.Attributes["k8s.namespace"][0]
	podName := request.Target.Attributes["k8s.pod.name"][0]
	pod := client.K8S.PodByNamespaceAndName(namespace, podName)
	if pod == nil {
		return nil, extension_kit.ToError(fmt.Sprintf("Pod \"%s/%s\" not found", namespace, podName), nil)
	}
	if pod.Spec.HostPID {
		return nil, &extension_kit.ExtensionError{
			Title:  "Pods with hostPID aren't supported",
			Detail: new(fmt.Sprintf("Pod %s in namespace %s has hostPID enabled.", podName, namespace)),
		}
	}

	if config.Container != "" && !slices.ContainsFunc(pod.Spec.Containers, func(c corev1.Container) bool { return c.Name == config.Container }) {
		return nil, extension_kit.ToError(fmt.Sprintf("Container \"%s\" not found in pod \"%s/%s\"", config.Container, namespace, podName), nil)
	}

	if config.Signal != "" {
		if !validSignal.MatchString(config.Signal) {
			return nil, &extension_kit.ExtensionError{
				Title:  fmt.Sprintf("Invalid signal %q", config.Signal),
				Detail: new("Expected a signal number (e.g. 15) or name (e.g. SIGTERM)."),
			}
		}
		// PID 1 ignores SIGKILL and SIGSTOP sent from within its PID namespace.
		if slices.Contains([]string{"9", "KILL", "19", "STOP"}, strings.TrimPrefix(strings.ToUpper(config.Signal), "SIG")) {
			return nil, &extension_kit.ExtensionError{
				Title:  fmt.Sprintf("Signal %q is not allowed", config.Signal),
				Detail: new("SIGKILL and SIGSTOP cannot be used for this attack."),
			}
		}
	}

	state.Namespace = namespace
	state.Pod = podName
	state.Container = config.Container
	state.Signal = config.Signal
	return nil, nil
}

func (f CrashLoopAction) Start(ctx context.Context, state *CrashLoopState) (*action_kit_api.StartResult, error) {
	return nil, statusInternal(ctx, state)
}

func (f CrashLoopAction) Status(ctx context.Context, state *CrashLoopState) (*action_kit_api.StatusResult, error) {
	return nil, statusInternal(ctx, state)
}

func statusInternal(ctx context.Context, state *CrashLoopState) error {
	pod := client.K8S.PodByNamespaceAndName(state.Namespace, state.Pod)
	if pod == nil {
		return extension_kit.ToError(fmt.Sprintf("Pod \"%s/%s\" no longer exists", state.Namespace, state.Pod), nil)
	}

	signal := state.Signal
	if signal == "" {
		signal = "15"
	}
	gracePeriod := terminationGracePeriod(pod)

	lastSignalled := state.SignalledContainers
	state.SignalledContainers = make(map[string]time.Time)
	for _, cs := range pod.Status.ContainerStatuses {
		if (state.Container != "" && state.Container != cs.Name) || cs.State.Running == nil {
			continue
		}

		// The signal is sent again on every status call, as PID 1 drops it until it has installed a handler.
		err := killContainer(ctx, state.Namespace, state.Pod, cs.Name, signal)
		if err == nil {
			// Logged once per container: a restarted container has a new id.
			if lastSignalled[cs.ContainerID].IsZero() {
				execlog.Info(ctx, "Sent signal %s to container \"%s\" in pod \"%s/%s\" (restart count %d)", signal, cs.Name, state.Namespace, state.Pod, cs.RestartCount)
			}
			state.SignalledContainers[cs.ContainerID] = time.Now()
			continue
		}
		if errors.Is(err, errContainerGone) {
			continue
		}

		// A container that already received the signal may take up to its termination grace period to exit, which is
		// longer than containerStoppedRunning waits, while the runtime fails every exec into it.
		signalledAt := lastSignalled[cs.ContainerID]
		if !signalledAt.IsZero() && time.Since(signalledAt) < gracePeriod {
			log.Warn().Err(err).Msgf("Container %s in pod %s was signalled at %s and is likely shutting down. Skipping.", cs.Name, state.Pod, signalledAt.UTC().Format(time.RFC3339))
			state.SignalledContainers[cs.ContainerID] = signalledAt
			continue
		}

		// The pod may still report a container as running while it is already shutting down from the
		// previous kill. The runtime then fails the exec with errors that are not covered by containerGone.
		if containerStoppedRunning(ctx, state.Namespace, state.Pod, cs.ContainerID) {
			log.Info().Err(err).Msgf("Container %s in pod %s stopped while being killed. Skipping.", cs.Name, state.Pod)
			continue
		}
		return extension_kit.ToError(
			fmt.Sprintf("Failed to send signal %s to container \"%s\" in pod \"%s/%s\"", signal, cs.Name, state.Namespace, state.Pod),
			fmt.Errorf("%w (%s)", err, describeContainer(cs, signalledAt)))
	}

	return nil
}

func killContainer(ctx context.Context, namespace, podName, containerName, signal string) error {
	err := runKubectlExec(ctx, namespace, podName, containerName, []string{"kill", "-" + signal, "1"})
	if err == nil || errors.Is(err, errContainerGone) {
		return err
	}
	log.Info().Err(err).Msgf("Direct kill failed for container %s in pod %s, retrying via /bin/sh", containerName, podName)

	// Pass the signal as a shell positional argument ($1) rather than interpolating it
	// into the script, so it is never re-parsed by the shell and cannot inject commands.
	return runKubectlExec(ctx, namespace, podName, containerName, []string{"/bin/sh", "-c", `kill -"$1" 1`, "sh", signal})
}

var (
	containerSettleTimeout  = 3 * time.Second
	containerSettleInterval = 500 * time.Millisecond
)

func terminationGracePeriod(pod *corev1.Pod) time.Duration {
	if seconds := pod.Spec.TerminationGracePeriodSeconds; seconds != nil {
		return time.Duration(*seconds) * time.Second
	}
	return corev1.DefaultTerminationGracePeriodSeconds * time.Second
}

// containerStoppedRunning polls the pod, as the kubelet reports a stopped container with a short delay.
func containerStoppedRunning(ctx context.Context, namespace, podName, containerID string) bool {
	err := wait.PollUntilContextTimeout(ctx, containerSettleInterval, containerSettleTimeout, true, func(context.Context) (bool, error) {
		pod := client.K8S.PodByNamespaceAndName(namespace, podName)
		return pod == nil || !isContainerRunning(pod, containerID), nil
	})
	return err == nil
}

func describeContainer(cs corev1.ContainerStatus, signalledAt time.Time) string {
	description := fmt.Sprintf("container %s running since %s, restart count %d", cs.ContainerID, cs.State.Running.StartedAt.UTC().Format(time.RFC3339), cs.RestartCount)
	if t := cs.LastTerminationState.Terminated; t != nil {
		description += fmt.Sprintf(", last terminated at %s with exit code %d, reason %s", t.FinishedAt.UTC().Format(time.RFC3339), t.ExitCode, t.Reason)
	}
	if signalledAt.IsZero() {
		return description + ", not signalled before"
	}
	return description + ", last signalled at " + signalledAt.UTC().Format(time.RFC3339)
}

func isContainerRunning(pod *corev1.Pod, containerID string) bool {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.ContainerID == containerID {
			return cs.State.Running != nil
		}
	}
	return false
}

// containerGone matches what kubelet and the container runtimes (containerd, docker, cri-o) report only when an exec
// hits a container that is already gone. Ambiguous errors (e.g. "error executing setns process") are verified via
// containerStoppedRunning instead.
var containerGone = regexp.MustCompile(strings.Join([]string{
	`container not found`,
	`container not created`,
	`failed to load task`,
	`cannot exec in a stopped (state|container)`,
	`cannot exec in a deleted state`,
	`container is in CONTAINER_EXITED state`,
	`container is not created or running`,
	`init process is not running`,
	`container not running \(`,
	`task \S+ not found`,
	`container \S+ is not running`,
	`failed to open /proc/\d+/ns/\w+: No such file or directory`,
}, "|"))

var errContainerGone = errors.New("container is stopping or gone")

var runCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func runKubectlExec(ctx context.Context, namespace, podName, containerName string, kubeExecCmd []string) error {
	cmd := append([]string{"kubectl", "exec", podName, "-c", containerName, "-n", namespace, "--"}, kubeExecCmd...)

	log.Debug().Msgf("Killing container %s in pod %s with command '%s'", containerName, podName, strings.Join(cmd, " "))

	if out, err := runCommand(ctx, cmd[0], cmd[1:]...); err != nil {
		if containerGone.Match(out) {
			log.Debug().Str("container", containerName).Str("pod", podName).Str("output", string(out)).Msg("Container is stopping or gone. Skipping.")
			return errContainerGone
		}

		return fmt.Errorf("kubectl exec failed for container %s in pod %s/%s (the signal may not have been delivered; this can happen if the container is restarting, the node is under memory/PID pressure, or host security policies block the runtime): %w: %s", containerName, namespace, podName, err, bytes.TrimSpace(out))
	}
	return nil
}
