// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package extingress

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/steadybit/action-kit/go/action_kit_sdk/execlog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runLogLines(ctx context.Context) []string {
	var lines []string
	for _, m := range execlog.Collected(ctx) {
		lines = append(lines, fmt.Sprintf("%s: %s", *m.Level, m.Message))
	}
	return lines
}

func TestNginxAction_tells_the_run_log_when_it_adds_and_removes_its_rule(t *testing.T) {
	testEnv := setupNginxTestEnvironment(t)
	defer testEnv.cleanup()

	action := NewNginxBlockTrafficAction().(*nginxAction)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, createNginxTestRequest("test-nginx-ingress", map[string]any{
		"responseStatusCode":   503,
		"conditionPathPattern": "/api/.*",
	}))
	require.NoError(t, err)
	ctx := execlog.WithCollector(context.Background(), uuid.New(), NginxBlockTrafficActionId)

	_, err = action.Start(ctx, &state)
	require.NoError(t, err)
	assert.Equal(t, []string{`info: Added the "NGINX block traffic" rule to annotation nginx.ingress.kubernetes.io/configuration-snippet of ingress "demo/test-nginx-ingress"`}, runLogLines(ctx))

	_, err = action.Stop(ctx, &state)
	require.NoError(t, err)
	assert.Equal(t, []string{`info: Removed the "NGINX block traffic" rule from ingress "demo/test-nginx-ingress"`}, runLogLines(ctx))

	_, err = action.Stop(ctx, &state)
	require.NoError(t, err)
	assert.Equal(t, []string{`info: The "NGINX block traffic" rule was no longer on ingress "demo/test-nginx-ingress", nothing to remove`}, runLogLines(ctx))
}
