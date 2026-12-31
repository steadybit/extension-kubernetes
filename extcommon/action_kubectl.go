// Copyright 2025 steadybit GmbH. All rights reserved.

package extcommon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rs/zerolog/log"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_sdk"
	"github.com/steadybit/action-kit/go/action_kit_sdk/execlog"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kit/extcmd"
	"github.com/steadybit/extension-kit/extutil"
)

// Base for actions executing a kubectl-command in the background, checking the state periodically and stopping the command and optionally rolling it back with another command.
// - if the action defines a duration, the action continues to run until the duration is over
// - if the action does not define a duration, the action is stopped after the command has completed

type KubectlOpts struct {
	Command                     []string `json:"command"`
	RollbackPreconditionCommand []string `json:"rollbackPreconditionCommand,omitempty"`
	RollbackCommand             []string `json:"rollbackCommand,omitempty"`
	LogTargetType               string   `json:"targetType"`
	LogTargetName               string   `json:"targetName"`
	LogActionName               string   `json:"actionName"`
}

type KubectlActionState struct {
	Opts             KubectlOpts `json:"opts"`
	CmdStateID       string      `json:"cmdStateId"`
	Pid              int         `json:"pid"`
	CommandCompleted bool        `json:"commandCompleted"`
	// OutputLogged is set once kubectl's output reached the run log, which then says how the command ended.
	OutputLogged bool `json:"outputLogged,omitempty"`
	// LastError is the last error kubectl printed while it was running. Those lines are already in the run log, so a
	// later failure still names the error when its own output doesn't contain it.
	LastError string `json:"lastError,omitempty"`
}

type KubectlOptsProvider func(ctx context.Context, request action_kit_api.PrepareActionRequestBody) (*KubectlOpts, error)

type KubectlAction struct {
	Description  action_kit_api.ActionDescription
	OptsProvider KubectlOptsProvider
}

var _ action_kit_sdk.Action[KubectlActionState] = (*KubectlAction)(nil)
var _ action_kit_sdk.ActionWithStatus[KubectlActionState] = (*KubectlAction)(nil)
var _ action_kit_sdk.ActionWithStop[KubectlActionState] = (*KubectlAction)(nil)

func (a KubectlAction) NewEmptyState() KubectlActionState {
	return KubectlActionState{}
}

func (a KubectlAction) Describe() action_kit_api.ActionDescription {
	return a.Description
}

func (a KubectlAction) Prepare(ctx context.Context, state *KubectlActionState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	opts, err := a.OptsProvider(ctx, request)
	if err != nil {
		var extensionError extension_kit.ExtensionError
		if errors.As(err, &extensionError) {
			return nil, extensionError
		} else {
			return nil, extension_kit.ToError(fmt.Sprintf("Failed to prepare \"%s\"", a.Description.Label), err)
		}
	}
	state.Opts = *opts
	return nil, nil
}

func (a KubectlAction) Start(ctx context.Context, state *KubectlActionState) (*action_kit_api.StartResult, error) {
	execlog.Info(ctx, "%s \"%s\" with command '%s'", upperFirst(state.Opts.LogActionName), state.Opts.LogTargetName, strings.Join(state.Opts.Command, " "))
	cmd := exec.Command(state.Opts.Command[0], state.Opts.Command[1:]...)

	cmdState := extcmd.NewCmdState(cmd)
	state.CmdStateID = cmdState.Id
	err := cmd.Start()
	if err != nil {
		return nil, extension_kit.ToError(fmt.Sprintf("Failed to start kubectl to %s \"%s\"", state.Opts.LogActionName, state.Opts.LogTargetName), err)
	}

	state.Pid = cmd.Process.Pid
	go func() {
		cmdErr := cmd.Wait()
		if cmdErr != nil {
			log.Error().
				Str(state.Opts.LogTargetType, state.Opts.LogTargetName).
				Msgf("Failed to %s: %s", state.Opts.LogActionName, cmdErr)
		}
	}()

	return nil, nil
}

func (a KubectlAction) Status(ctx context.Context, state *KubectlActionState) (*action_kit_api.StatusResult, error) {
	var result action_kit_api.StatusResult

	if !state.CommandCompleted {
		log.Debug().
			Int("pid", state.Pid).
			Str(state.Opts.LogTargetType, state.Opts.LogTargetName).
			Msgf("Checking command...")

		cmdState, err := extcmd.GetCmdState(state.CmdStateID)
		if err != nil {
			return nil, extension_kit.ToError(fmt.Sprintf("Lost track of the kubectl command to %s \"%s\"", state.Opts.LogActionName, state.Opts.LogTargetName), err)
		}

		// check if command is still running
		exitCode := cmdState.Cmd.ProcessState.ExitCode()
		stdOut := cmdState.GetLines(false)
		if exitCode == -1 {
			logOutput(ctx, state, stdOut)
			// The agent doesn't show debug Messages, so this stays in the extension's log.
			execlog.Debug(ctx, "%s \"%s\" still running", upperFirst(state.Opts.LogActionName), state.Opts.LogTargetName)
		} else if exitCode == 0 {
			logOutput(ctx, state, stdOut)
			if !state.OutputLogged {
				execlog.Info(ctx, "%s \"%s\" completed successfully", upperFirst(state.Opts.LogActionName), state.Opts.LogTargetName)
			}
			state.CommandCompleted = true
			if !hasDuration(&a.Description) {
				result.Completed = true
			}
		} else {
			// The output of this poll becomes the error's detail, so it only goes to the extension's log here.
			stdOutToLog(stdOut, state.Opts)
			reason := fmt.Sprintf("exit code %d", exitCode)
			if stdOutError := extractErrorFromStdOut(stdOut); stdOutError != "" {
				reason = stdOutError
			} else if state.LastError != "" {
				reason = state.LastError
			}
			detail := strings.Join(stdOut, "\n")
			if strings.TrimSpace(detail) == "" && state.OutputLogged {
				detail = "kubectl's output is in the run log above."
			}
			result.Completed = true
			result.Error = &action_kit_api.ActionKitError{
				Status: extutil.Ptr(action_kit_api.Errored),
				Title:  fmt.Sprintf("Failed to %s \"%s\": %s", state.Opts.LogActionName, state.Opts.LogTargetName, reason),
				Detail: new(detail),
			}
			state.CommandCompleted = true
		}
	}

	return &result, nil
}

// logOutput writes kubectl's own output to the run log, e.g. "deployment.apps/checkout scaled" or the pods a drain
// evicts. It says more precisely than a generic line what the command did.
func logOutput(ctx context.Context, state *KubectlActionState, lines []string) {
	for _, line := range lines {
		if trimmed := strings.TrimSpace(strings.ReplaceAll(line, "\n", "")); len(trimmed) > 0 {
			if kubectlError := extractErrorFromStdOut([]string{trimmed}); kubectlError != "" {
				execlog.Warn(ctx, "kubectl: %s", trimmed)
				state.LastError = kubectlError
			} else {
				execlog.Info(ctx, "kubectl: %s", trimmed)
			}
			state.OutputLogged = true
		}
	}
}

func stdOutToLog(lines []string, opts KubectlOpts) {
	for _, line := range lines {
		trimmed := strings.TrimSpace(strings.ReplaceAll(line, "\n", ""))
		if len(trimmed) > 0 {
			log.Info().
				Str(opts.LogTargetType, opts.LogTargetName).
				Msgf("---- %s", trimmed)
		}
	}
}

var regexpErrors = []*regexp.Regexp{regexp.MustCompile(`error: (.*)$`), regexp.MustCompile(`Error from server \([^)]+\): (.*)`)}

func extractErrorFromStdOut(lines []string) string {
	//Find error, last log lines first
	for i := len(lines) - 1; i >= 0; i-- {
		for _, re := range regexpErrors {
			if matches := re.FindStringSubmatch(lines[i]); len(matches) > 1 {
				return matches[1]
			}
		}
	}
	return ""
}

func hasDuration(description *action_kit_api.ActionDescription) bool {
	for _, param := range (*description).Parameters {
		if param.Name == "duration" {
			return true
		}
	}
	return false
}

func (a KubectlAction) Stop(ctx context.Context, state *KubectlActionState) (*action_kit_api.StopResult, error) {
	if state.CmdStateID == "" {
		log.Debug().
			Str(state.Opts.LogTargetType, state.Opts.LogTargetName).
			Msg("Command not yet started, nothing to stop.")
		return nil, nil
	}

	if !state.CommandCompleted {
		// Only Status sets CommandCompleted, so kubectl may have finished without a poll in between.
		stillRunning := true
		if cmdState, err := extcmd.GetCmdState(state.CmdStateID); err == nil {
			stillRunning = cmdState.Cmd.ProcessState.ExitCode() == -1
		}
		// kill command if it is still running
		if process, err := os.FindProcess(state.Pid); err == nil {
			_ = process.Kill()
		} else {
			return nil, extension_kit.ToError(fmt.Sprintf("Failed to stop the kubectl command to %s \"%s\"", state.Opts.LogActionName, state.Opts.LogTargetName), err)
		}
		if stillRunning {
			execlog.Warn(ctx, "Stopped the kubectl command to %s \"%s\" while it was still running", state.Opts.LogActionName, state.Opts.LogTargetName)
		}
	}

	// remove cmd state and read remaining stdout
	if cmdState, err := extcmd.GetCmdState(state.CmdStateID); err == nil {
		extcmd.RemoveCmdState(state.CmdStateID)
		logOutput(ctx, state, cmdState.GetLines(true))
	}

	performRollback := true
	if len(state.Opts.RollbackPreconditionCommand) > 0 {
		precondition := strings.Join(state.Opts.RollbackPreconditionCommand, " ")
		execlog.Debug(ctx, "Checking whether %s \"%s\" needs a rollback with command '%s'", state.Opts.LogActionName, state.Opts.LogTargetName, precondition)
		cmd := exec.Command((state.Opts.RollbackPreconditionCommand)[0], (state.Opts.RollbackPreconditionCommand)[1:]...)
		output, rollbackPreconditionErr := cmd.CombinedOutput()
		log.Debug().Msgf("Rollback precondition output: %s", string(output))
		if rollbackPreconditionErr != nil {
			reason := extractErrorFromStdOut(strings.Split(strings.TrimSpace(string(output)), "\n"))
			if reason == "" {
				reason = rollbackPreconditionErr.Error()
			}
			execlog.Warn(ctx, "Skipped the rollback of %s \"%s\", because '%s' failed: %s. If \"%s\" still exists, the change is still in place.", state.Opts.LogActionName, state.Opts.LogTargetName, precondition, reason, state.Opts.LogTargetName)
			performRollback = false
		}
	}

	// rollback action
	if performRollback && len(state.Opts.RollbackCommand) > 0 {
		execlog.Info(ctx, "Rolling back %s \"%s\" with command '%s'", state.Opts.LogActionName, state.Opts.LogTargetName, strings.Join(state.Opts.RollbackCommand, " "))

		cmd := exec.Command((state.Opts.RollbackCommand)[0], (state.Opts.RollbackCommand)[1:]...)
		output, rollbackErr := cmd.CombinedOutput()
		lines := strings.Split(strings.TrimSpace(string(output)), "\n")

		if rollbackErr != nil {
			detail := strings.TrimSpace(string(output))
			if detail == "" {
				detail = rollbackErr.Error()
			}
			return nil, extension_kit.ToError(fmt.Sprintf("Failed to roll back %s \"%s\"", state.Opts.LogActionName, state.Opts.LogTargetName), errors.New(detail))
		}
		rollbackLogged := false
		for _, line := range lines {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				execlog.Info(ctx, "kubectl: %s", trimmed)
				rollbackLogged = true
			}
		}
		if !rollbackLogged {
			execlog.Info(ctx, "Rollback of %s \"%s\" completed", state.Opts.LogActionName, state.Opts.LogTargetName)
		}
	}

	// Stop only writes to the run log what it did: an action without a rollback (delete pod) has nothing to add.
	return nil, nil
}

// upperFirst capitalizes only the first letter, so action names in run messages stay sentence case
// ("Scale ReplicaSet \"shop/checkout\" completed successfully").
func upperFirst(s string) string {
	for i, r := range s {
		return string(unicode.ToUpper(r)) + s[i+utf8.RuneLen(r):]
	}
	return s
}
