// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package extcommon

import (
	"context"
	"fmt"
	"os/exec"
	"testing"

	"github.com/google/uuid"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_sdk/execlog"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kit/extcmd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runLog(ctx context.Context) []string {
	var lines []string
	for _, m := range execlog.Collected(ctx) {
		lines = append(lines, fmt.Sprintf("%s: %s", *m.Level, m.Message))
	}
	return lines
}

// runKubectlAction runs Start, then Status and Stop for a command that already finished. Status reads the command's
// ProcessState, which the goroutine started by Start writes without synchronisation, so the test doesn't let them overlap.
func runKubectlAction(t *testing.T, opts KubectlOpts) (started, completed, stopped []string) {
	t.Helper()
	action := KubectlAction{Description: action_kit_api.ActionDescription{Id: "test.kubectl"}}
	ctx := execlog.WithCollector(context.Background(), uuid.New(), "test.kubectl")

	startState := KubectlActionState{Opts: opts}
	_, err := action.Start(ctx, &startState)
	require.NoError(t, err)
	t.Cleanup(func() { extcmd.RemoveCmdState(startState.CmdStateID) })
	started = runLog(ctx)

	cmd := exec.Command(opts.Command[0], opts.Command[1:]...)
	cmdState := extcmd.NewCmdState(cmd)
	require.NoError(t, cmd.Run())
	state := KubectlActionState{Opts: opts, CmdStateID: cmdState.Id, Pid: cmd.Process.Pid}

	result, err := action.Status(ctx, &state)
	require.NoError(t, err)
	require.Nil(t, result.Error)
	require.True(t, state.CommandCompleted)
	completed = runLog(ctx)

	_, err = action.Stop(ctx, &state)
	require.NoError(t, err)
	stopped = runLog(ctx)
	return
}

func TestKubectlAction_logs_the_change_and_the_rollback_to_the_run(t *testing.T) {
	started, completed, stopped := runKubectlAction(t, KubectlOpts{
		Command:         []string{"true", "--replicas=0", "deployment/checkout"},
		RollbackCommand: []string{"true", "--replicas=3", "deployment/checkout"},
		LogTargetType:   "deployment",
		LogTargetName:   "shop/checkout",
		LogActionName:   "scale deployment",
	})

	assert.Equal(t, []string{`info: Scale deployment "shop/checkout" with command 'true --replicas=0 deployment/checkout'`}, started)
	assert.Equal(t, []string{`info: Scale deployment "shop/checkout" completed successfully`}, completed)
	assert.Equal(t, []string{
		`info: Rolling back scale deployment "shop/checkout" with command 'true --replicas=3 deployment/checkout'`,
		`info: Rollback of scale deployment "shop/checkout" completed`,
	}, stopped)
}

func TestKubectlAction_without_a_rollback_adds_nothing_when_stopped(t *testing.T) {
	_, completed, stopped := runKubectlAction(t, KubectlOpts{
		Command:       []string{"true", "pod", "inventory-1"},
		LogTargetType: "pod",
		LogTargetName: "inventory-1",
		LogActionName: "delete pod",
	})

	assert.Equal(t, []string{`info: Delete pod "inventory-1" completed successfully`}, completed)
	assert.Empty(t, stopped, "the run log ends with the line that the pod was deleted")
}

func TestKubectlAction_logs_why_the_rollback_is_skipped(t *testing.T) {
	_, _, stopped := runKubectlAction(t, KubectlOpts{
		Command:                     []string{"true"},
		RollbackPreconditionCommand: []string{"sh", "-c", `echo 'Error from server (NotFound): nodes "n1" not found'; exit 1`},
		RollbackCommand:             []string{"false"},
		LogTargetType:               "node",
		LogTargetName:               "n1",
		LogActionName:               "drain node",
	})

	assert.Equal(t, []string{
		`warn: Skipped the rollback of drain node "n1", because 'sh -c echo 'Error from server (NotFound): nodes "n1" not found'; exit 1' failed: nodes "n1" not found. If "n1" still exists, the change is still in place.`,
	}, stopped)
}

func TestKubectlAction_logs_kubectls_output_instead_of_a_generic_line(t *testing.T) {
	_, completed, stopped := runKubectlAction(t, KubectlOpts{
		Command:         []string{"echo", "deployment.apps/checkout scaled"},
		RollbackCommand: []string{"echo", "deployment.apps/checkout scaled"},
		LogTargetType:   "deployment",
		LogTargetName:   "shop/checkout",
		LogActionName:   "scale deployment",
	})

	assert.Equal(t, []string{`info: kubectl: deployment.apps/checkout scaled`}, completed)
	assert.Equal(t, []string{
		`info: Rolling back scale deployment "shop/checkout" with command 'echo deployment.apps/checkout scaled'`,
		`info: kubectl: deployment.apps/checkout scaled`,
	}, stopped)
}

func TestKubectlAction_names_the_action_and_target_when_kubectl_fails(t *testing.T) {
	opts := KubectlOpts{
		Command:       []string{"sh", "-c", `echo 'Error from server (NotFound): deployments.apps "checkout" not found'; exit 1`},
		LogTargetType: "deployment",
		LogTargetName: "shop/checkout",
		LogActionName: "scale deployment",
	}
	action := KubectlAction{Description: action_kit_api.ActionDescription{Id: "test.kubectl"}}
	ctx := execlog.WithCollector(context.Background(), uuid.New(), "test.kubectl")
	cmd := exec.Command(opts.Command[0], opts.Command[1:]...)
	cmdState := extcmd.NewCmdState(cmd)
	t.Cleanup(func() { extcmd.RemoveCmdState(cmdState.Id) })
	require.Error(t, cmd.Run())

	result, err := action.Status(ctx, &KubectlActionState{Opts: opts, CmdStateID: cmdState.Id, Pid: cmd.Process.Pid})

	require.NoError(t, err)
	require.NotNil(t, result.Error)
	assert.Equal(t, `Failed to scale deployment "shop/checkout": deployments.apps "checkout" not found`, result.Error.Title)
	assert.Empty(t, runLog(ctx), "kubectl's output is the error's detail, not repeated in the run log")
}

func TestKubectlAction_names_the_target_when_the_rollback_fails(t *testing.T) {
	action := KubectlAction{Description: action_kit_api.ActionDescription{Id: "test.kubectl"}}
	ctx := execlog.WithCollector(context.Background(), uuid.New(), "test.kubectl")
	state := KubectlActionState{CmdStateID: "gone", CommandCompleted: true, Opts: KubectlOpts{
		RollbackCommand: []string{"sh", "-c", `echo 'error: taint "k" not found'; exit 1`},
		LogTargetType:   "node",
		LogTargetName:   "n1",
		LogActionName:   "taint node",
	}}

	_, err := action.Stop(ctx, &state)

	var extErr extension_kit.ExtensionError
	require.ErrorAs(t, err, &extErr)
	assert.Equal(t, `Failed to roll back taint node "n1"`, extErr.Title)
	assert.Equal(t, `error: taint "k" not found`, *extErr.Detail, "kubectl's output is the detail")
}

func TestKubectlAction_logs_an_error_kubectl_prints_while_running_as_a_warning(t *testing.T) {
	ctx := execlog.WithCollector(context.Background(), uuid.New(), "test.kubectl")
	state := KubectlActionState{}

	logOutput(ctx, &state, []string{"evicting pod shop/checkout-1", "error: cannot delete Pods with local storage (use --delete-emptydir-data to override): shop/cart-1"})

	assert.Equal(t, []string{
		"info: kubectl: evicting pod shop/checkout-1",
		"warn: kubectl: error: cannot delete Pods with local storage (use --delete-emptydir-data to override): shop/cart-1",
	}, runLog(ctx))
	assert.Equal(t, "cannot delete Pods with local storage (use --delete-emptydir-data to override): shop/cart-1", state.LastError)
}

func TestKubectlAction_names_an_error_printed_in_an_earlier_poll_when_kubectl_fails(t *testing.T) {
	opts := KubectlOpts{
		Command:       []string{"sh", "-c", "exit 1"},
		LogTargetType: "node",
		LogTargetName: "n1",
		LogActionName: "drain node",
	}
	action := KubectlAction{Description: action_kit_api.ActionDescription{Id: "test.kubectl"}}
	ctx := execlog.WithCollector(context.Background(), uuid.New(), "test.kubectl")
	cmd := exec.Command(opts.Command[0], opts.Command[1:]...)
	cmdState := extcmd.NewCmdState(cmd)
	t.Cleanup(func() { extcmd.RemoveCmdState(cmdState.Id) })
	require.Error(t, cmd.Run())
	state := KubectlActionState{Opts: opts, CmdStateID: cmdState.Id, Pid: cmd.Process.Pid, OutputLogged: true, LastError: "cannot delete Pods with local storage"}

	result, err := action.Status(ctx, &state)

	require.NoError(t, err)
	require.NotNil(t, result.Error)
	assert.Equal(t, `Failed to drain node "n1": cannot delete Pods with local storage`, result.Error.Title)
	assert.Equal(t, "kubectl's output is in the run log above.", *result.Error.Detail)
}

func TestKubectlAction_doesnt_warn_about_stopping_kubectl_when_it_already_finished(t *testing.T) {
	opts := KubectlOpts{
		Command:       []string{"echo", "deployment.apps/checkout scaled"},
		LogTargetType: "deployment",
		LogTargetName: "shop/checkout",
		LogActionName: "scale deployment",
	}
	action := KubectlAction{Description: action_kit_api.ActionDescription{Id: "test.kubectl"}}
	ctx := execlog.WithCollector(context.Background(), uuid.New(), "test.kubectl")
	cmd := exec.Command(opts.Command[0], opts.Command[1:]...)
	cmdState := extcmd.NewCmdState(cmd)
	t.Cleanup(func() { extcmd.RemoveCmdState(cmdState.Id) })
	require.NoError(t, cmd.Run())

	// No status poll came in between, so CommandCompleted is still false.
	_, err := action.Stop(ctx, &KubectlActionState{Opts: opts, CmdStateID: cmdState.Id, Pid: cmd.Process.Pid})

	require.NoError(t, err)
	assert.Equal(t, []string{"info: kubectl: deployment.apps/checkout scaled"}, runLog(ctx))
}
