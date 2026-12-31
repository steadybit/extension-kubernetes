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
		`info: Checking whether drain node "n1" needs a rollback with command 'sh -c echo 'Error from server (NotFound): nodes "n1" not found'; exit 1'`,
		`info: Skipping the rollback of drain node "n1": the check failed: nodes "n1" not found`,
	}, stopped)
}
