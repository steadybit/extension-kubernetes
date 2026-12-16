// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package extcommon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/extension-kubernetes/v2/client"
	"github.com/steadybit/extension-kubernetes/v2/extconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type logLine struct {
	ts      time.Time
	message string
}

// fakeLogStreamer emulates the pods/log endpoint: it honours sinceTime with second precision only
// (like the real API) and always prefixes lines with their RFC3339Nano timestamp.
type fakeLogStreamer struct {
	mu       sync.Mutex
	logs     map[string][]logLine
	previous map[string][]logLine
	failures map[string]error
	calls    int
	lastOpts *corev1.PodLogOptions
}

func newFakeLogStreamer() *fakeLogStreamer {
	return &fakeLogStreamer{logs: map[string][]logLine{}, previous: map[string][]logLine{}, failures: map[string]error{}}
}

func (s *fakeLogStreamer) add(pod, container string, ts time.Time, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := pod + "/" + container
	s.logs[key] = append(s.logs[key], logLine{ts: ts, message: message})
}

func (s *fakeLogStreamer) PodLogs(_ context.Context, _ string, podName string, opts *corev1.PodLogOptions) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.lastOpts = opts
	key := podName + "/" + opts.Container
	if err := s.failures[key]; err != nil {
		return nil, err
	}
	var since time.Time
	if opts.SinceTime != nil {
		since = opts.SinceTime.Time.Truncate(time.Second)
	}
	lines := s.logs[key]
	if opts.Previous {
		lines = s.previous[key]
	}
	// like the kubelet, start at the tail and apply sinceTime to it
	if opts.TailLines != nil && int64(len(lines)) > *opts.TailLines {
		lines = lines[int64(len(lines))-*opts.TailLines:]
	}
	var sb strings.Builder
	for _, l := range lines {
		if l.ts.Before(since) {
			continue
		}
		sb.WriteString(l.ts.UTC().Format(time.RFC3339Nano))
		sb.WriteString(" ")
		sb.WriteString(l.message)
		sb.WriteString("\n")
	}
	out := sb.String()
	if opts.LimitBytes != nil && int64(len(out)) > *opts.LimitBytes {
		out = out[:*opts.LimitBytes]
	}
	return io.NopCloser(strings.NewReader(out)), nil
}

// restart simulates a container restart: the current logs become the previous instance's logs.
func (s *fakeLogStreamer) restart(pod *corev1.Pod, container string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := pod.Name + "/" + container
	s.previous[key] = s.logs[key]
	s.logs[key] = nil
	for i := range pod.Status.ContainerStatuses {
		if pod.Status.ContainerStatuses[i].Name == container {
			pod.Status.ContainerStatuses[i].RestartCount++
		}
	}
}

func testPod(name string, containers ...string) *corev1.Pod {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop"}}
	for _, c := range containers {
		pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: c})
		pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{
			Name:  c,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		})
	}
	return pod
}

func newTestLogErrorCountCheck(streamer PodLogStreamer, pods *[]*corev1.Pod) LogErrorCountCheckAction {
	return LogErrorCountCheckAction{
		ActionId:        "test",
		TargetType:      "test-type",
		TargetTypeLabel: "Deployment",
		GetTarget: func(request action_kit_api.PrepareActionRequestBody) string {
			return request.Target.Attributes["k8s.deployment"][0]
		},
		GetPods: func(_ *client.Client, _ string, _ string) ([]*corev1.Pod, error) {
			return *pods, nil
		},
		MetricLabelKey: "k8s.deployment",
		logStreamer:    streamer,
		waitForReads:   true,
	}
}

// resetLogStreamSlots drops the reservations left behind by other tests (steps prepared but never stopped).
func resetLogStreamSlots() {
	logStreamSlots.Lock()
	defer logStreamSlots.Unlock()
	for executionId, u := range logStreamSlots.steps {
		if u.open == 0 {
			delete(logStreamSlots.steps, executionId)
		} else {
			u.reserved = 0
		}
	}
}

func setLogStreamLimits(t *testing.T, maxPerStep, maxConcurrent int) {
	resetLogStreamSlots()
	previousPerStep, previousConcurrent := extconfig.Config.LogErrorCountMaxContainersPerStep, extconfig.Config.LogErrorCountMaxConcurrentStreams
	extconfig.Config.LogErrorCountMaxContainersPerStep = maxPerStep
	extconfig.Config.LogErrorCountMaxConcurrentStreams = maxConcurrent
	t.Cleanup(func() {
		extconfig.Config.LogErrorCountMaxContainersPerStep = previousPerStep
		extconfig.Config.LogErrorCountMaxConcurrentStreams = previousConcurrent
	})
}

func TestMain(m *testing.M) {
	extconfig.Config.LogErrorCountMaxContainersPerStep = 20
	extconfig.Config.LogErrorCountMaxConcurrentStreams = 100
	extconfig.Config.LogErrorCountMaxLogMiBPerSecond = 10
	m.Run()
}

func prepareRequest(config map[string]any) action_kit_api.PrepareActionRequestBody {
	return action_kit_api.PrepareActionRequestBody{
		ExecutionId: uuid.New(),
		Config:      config,
		Target: new(action_kit_api.Target{
			Attributes: map[string][]string{
				"k8s.namespace":  {"shop"},
				"k8s.deployment": {"checkout"},
			},
		}),
	}
}

func metricValue(metrics *[]action_kit_api.Metric, name, pod string) (float64, bool) {
	if metrics == nil {
		return 0, false
	}
	for _, m := range *metrics {
		if *m.Name == name && m.Metric["k8s.pod.name"] == pod {
			return m.Value, true
		}
	}
	return 0, false
}

func TestLogErrorCountCheck_PrepareDefaults(t *testing.T) {
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(newFakeLogStreamer(), &pods)
	state := action.NewEmptyState()

	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 10_000}))

	require.NoError(t, err)
	assert.Equal(t, LogErrorCountCheckModeNone, state.CheckMode)
	assert.Equal(t, DefaultLogErrorPattern, state.ErrorPattern)
	assert.Equal(t, "shop", state.Namespace)
	assert.Equal(t, "checkout", state.Target)
	assert.Equal(t, "k8s.deployment", state.MetricLabelKey)
	assert.False(t, state.FailEarly)
	assert.Equal(t, 10*time.Second, state.End.Sub(state.Start))
}

func TestLogErrorCountCheck_PrepareRejectsInvalidConfig(t *testing.T) {
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(newFakeLogStreamer(), &pods)

	for name, config := range map[string]map[string]any{
		"invalid error pattern":  {"duration": 1000, "errorPattern": "("},
		"invalid ignore pattern": {"duration": 1000, "ignorePattern": "["},
		"unknown check mode":     {"duration": 1000, "checkMode": "whatever"},
		"negative max":           {"duration": 1000, "checkMode": string(LogErrorCountCheckModeTotalExceeded), "maxErrorCount": -1},
	} {
		t.Run(name, func(t *testing.T) {
			state := action.NewEmptyState()
			_, err := action.Prepare(context.Background(), &state, prepareRequest(config))
			require.Error(t, err)
		})
	}
}

func TestLogErrorCountCheck_CountsOnlyNewLinesAcrossStatusCalls(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app", "sidecar"), testPod("checkout-2", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, err = action.Start(context.Background(), &state)
	require.NoError(t, err)

	// logged before the step started -> ignored
	streamer.add("checkout-1", "app", state.Start.Add(-2*time.Second), "ERROR before start")

	base := state.Start.Add(10 * time.Millisecond)
	streamer.add("checkout-1", "app", base, "ERROR failed to connect to db")
	streamer.add("checkout-1", "app", base.Add(time.Millisecond), "INFO request served")
	streamer.add("checkout-1", "sidecar", base, `{"level":"error","msg":"upstream reset"}`)
	streamer.add("checkout-2", "app", base, "level=info msg=ok")

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.False(t, result.Completed)
	assert.Nil(t, result.Error)

	v, ok := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	require.True(t, ok)
	assert.Equal(t, float64(2), v, "app + sidecar errors are aggregated per pod")
	v, _ = metricValue(result.Metrics, LogLineCountMetricName, "checkout-1")
	assert.Equal(t, float64(3), v)
	v, ok = metricValue(result.Metrics, LogErrorCountMetricName, "checkout-2")
	require.True(t, ok)
	assert.Equal(t, float64(0), v)

	// new lines within the same second as the last seen line must be counted exactly once
	streamer.add("checkout-1", "app", base.Add(2*time.Millisecond), "panic: runtime error")
	streamer.add("checkout-2", "app", base.Add(3*time.Second), "java.lang.NullPointerException: boom")

	result, err = action.Status(context.Background(), &state)
	require.NoError(t, err)
	v, _ = metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(3), v)
	v, _ = metricValue(result.Metrics, LogLineCountMetricName, "checkout-1")
	assert.Equal(t, float64(4), v)
	v, _ = metricValue(result.Metrics, LogErrorCountMetricName, "checkout-2")
	assert.Equal(t, float64(1), v)

	// nothing new -> counts stay
	result, err = action.Status(context.Background(), &state)
	require.NoError(t, err)
	v, _ = metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(3), v)
}

func TestLogErrorCountCheck_PicksUpNewPodsAndIgnoresGonePodsInMetrics(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{
		"duration":      60_000,
		"checkMode":     string(LogErrorCountCheckModeTotalExceeded),
		"maxErrorCount": 1,
	}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)

	streamer.add("checkout-1", "app", state.Start.Add(time.Millisecond), "ERROR one")
	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.Nil(t, result.Error)

	// rollout: old pod is replaced by a new one which logs an error
	pods = []*corev1.Pod{testPod("checkout-2", "app")}
	streamer.add("checkout-2", "app", state.Start.Add(time.Second), "ERROR two")
	result, err = action.Status(context.Background(), &state)
	require.NoError(t, err)

	_, ok := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.False(t, ok, "gone pods are not reported anymore")
	v, ok := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-2")
	require.True(t, ok)
	assert.Equal(t, float64(1), v)

	// errors of the gone pod still count towards the total; not fail early -> not completed yet
	assert.False(t, result.Completed)
	assert.Nil(t, result.Error)

	state.End = time.Now()
	result, err = action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.True(t, result.Completed)
	require.NotNil(t, result.Error)
	assert.Equal(t, action_kit_api.Failed, *result.Error.Status)
	assert.Contains(t, result.Error.Title, "logged 2 error lines, max allowed is 1")
	require.NotNil(t, result.Messages)
	assert.Contains(t, (*result.Messages)[len(*result.Messages)-1].Message, "checkout-1 1/1, checkout-2 1/1")
}

func TestLogErrorCountCheck_FailEarlyPerPod(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app"), testPod("checkout-2", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{
		"duration":      60_000,
		"checkMode":     string(LogErrorCountCheckModePerPodExceeded),
		"maxErrorCount": 1,
		"failEarly":     true,
	}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)

	streamer.add("checkout-1", "app", state.Start.Add(time.Millisecond), "ERROR one")
	streamer.add("checkout-2", "app", state.Start.Add(time.Millisecond), "ERROR one")
	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.False(t, result.Completed, "1 error per pod is within the limit even though the total is 2")

	streamer.add("checkout-2", "app", state.Start.Add(2*time.Millisecond), "ERROR two")
	result, err = action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.True(t, result.Completed)
	require.NotNil(t, result.Error)
	require.NotNil(t, result.Error.Detail)
	assert.Contains(t, *result.Error.Detail, "checkout-2 (2)")
	assert.NotContains(t, *result.Error.Detail, "checkout-1")
}

func TestLogErrorCountCheck_ModeNoneNeverFails(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000, "failEarly": true}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)
	// the step already ended
	state.Start = state.Start.Add(-5 * time.Second)
	state.End = state.Start.Add(time.Second)
	for i := 0; i < 10; i++ {
		streamer.add("checkout-1", "app", state.Start.Add(time.Duration(i)*time.Millisecond), fmt.Sprintf("ERROR %d", i))
	}

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.True(t, result.Completed)
	assert.Nil(t, result.Error)
	v, _ := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(10), v)
}

func TestLogErrorCountCheck_ContainerFilterAndIgnorePattern(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app", "istio-proxy")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{
		"duration":      60_000,
		"containerName": "app",
		"ignorePattern": "health",
	}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)

	streamer.add("checkout-1", "app", state.Start.Add(time.Millisecond), "ERROR healthcheck flaky")
	streamer.add("checkout-1", "app", state.Start.Add(2*time.Millisecond), "ERROR real problem")
	streamer.add("checkout-1", "istio-proxy", state.Start.Add(time.Millisecond), "ERROR upstream")

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	v, _ := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(1), v)
	v, _ = metricValue(result.Metrics, LogLineCountMetricName, "checkout-1")
	assert.Equal(t, float64(2), v, "sidecar lines are not read")
}

func TestLogErrorCountCheck_ReportsLogReadFailuresAsWarnings(t *testing.T) {
	streamer := newFakeLogStreamer()
	streamer.failures["checkout-1/app"] = errors.New("forbidden")
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.Nil(t, result.Error)
	require.NotNil(t, result.Messages)
	assert.Equal(t, action_kit_api.Warn, *(*result.Messages)[0].Level)
	assert.Contains(t, (*result.Messages)[0].Message, "forbidden")
}

func TestCountLogLines_TruncatesLongLinesAndSkipsUnparsable(t *testing.T) {
	ts := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	long := strings.Repeat("x", logMaxLineLength*2) + " ERROR"
	input := strings.Join([]string{
		ts.Format(time.RFC3339Nano) + " " + long,
		"not-a-timestamp ERROR",
		ts.Add(time.Millisecond).Format(time.RFC3339Nano) + " ERROR short",
		"",
	}, "\n")
	cursor := &ContainerLogCursor{LastTime: ts}

	err := countLogLines(strings.NewReader(input), cursor, regexp.MustCompile(DefaultLogErrorPattern), nil, time.Time{}, nil, &sync.Mutex{})

	require.NoError(t, err)
	assert.Equal(t, 2, cursor.Lines)
	assert.Equal(t, 1, cursor.Errors, "the ERROR beyond the max line length is cut off")
	assert.Equal(t, ts.Add(time.Millisecond), cursor.LastTime)
	assert.Equal(t, 1, cursor.SeenAtLast)
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestCountLogLines_LeavesALineOfABrokenStreamForTheNextRead(t *testing.T) {
	ts := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	first := ts.Format(time.RFC3339Nano) + " INFO ok\n"
	second := ts.Add(time.Millisecond).Format(time.RFC3339Nano) + " something went wrong: ERROR\n"
	cursor := &ContainerLogCursor{LastTime: ts}
	errorRegex := regexp.MustCompile(DefaultLogErrorPattern)

	// the connection breaks in the middle of the second line, before the error marker
	broken := io.MultiReader(strings.NewReader(first+second[:len(second)-10]), failingReader{err: io.ErrUnexpectedEOF})
	err := countLogLines(broken, cursor, errorRegex, nil, time.Time{}, nil, &sync.Mutex{})
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, 1, cursor.Lines)
	assert.Equal(t, 0, cursor.Errors)

	// the next read (sinceTime truncated to the second) returns both lines completely
	err = countLogLines(strings.NewReader(first+second), cursor, errorRegex, nil, time.Time{}, nil, &sync.Mutex{})
	require.NoError(t, err)
	assert.Equal(t, 2, cursor.Lines)
	assert.Equal(t, 1, cursor.Errors)
}

func TestCountLogLines_CountsUnterminatedLastLineAtTheEndOfTheStream(t *testing.T) {
	ts := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	cursor := &ContainerLogCursor{LastTime: ts}
	input := ts.Format(time.RFC3339Nano) + " INFO starting\n" + ts.Add(time.Millisecond).Format(time.RFC3339Nano) + " FATAL crashed without newline"

	err := countLogLines(strings.NewReader(input), cursor, regexp.MustCompile(DefaultLogErrorPattern), nil, time.Time{}, nil, &sync.Mutex{})

	require.NoError(t, err)
	assert.Equal(t, 2, cursor.Lines)
	assert.Equal(t, 1, cursor.Errors)
}

func TestCountLogLines_IgnoresLinesAfterTheEndOfTheStep(t *testing.T) {
	ts := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	cursor := &ContainerLogCursor{LastTime: ts}
	input := ts.Add(time.Second).Format(time.RFC3339Nano) + " ERROR within the step\n" +
		ts.Add(10*time.Second).Format(time.RFC3339Nano) + " ERROR at the end\n" +
		ts.Add(11*time.Second).Format(time.RFC3339Nano) + " ERROR after the step\n"

	err := countLogLines(strings.NewReader(input), cursor, regexp.MustCompile(DefaultLogErrorPattern), nil, ts.Add(10*time.Second), nil, &sync.Mutex{})

	require.NoError(t, err)
	assert.Equal(t, 2, cursor.Lines)
	assert.Equal(t, 2, cursor.Errors)
}

func TestLogErrorCountCheck_CountsLogsOfCrashedContainer(t *testing.T) {
	streamer := newFakeLogStreamer()
	pod := testPod("checkout-1", "app")
	pod.Status.ContainerStatuses[0].RestartCount = 3 // restarts before the step are ignored
	pods := []*corev1.Pod{pod}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)

	streamer.add("checkout-1", "app", state.Start.Add(time.Millisecond), "ERROR first")
	_, err = action.Status(context.Background(), &state)
	require.NoError(t, err)

	// the container logs a fatal error and crashes before the next status call
	streamer.add("checkout-1", "app", state.Start.Add(2*time.Second), "FATAL out of memory")
	streamer.restart(pod, "app")
	streamer.add("checkout-1", "app", state.Start.Add(3*time.Second), "INFO started again")

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	v, _ := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(2), v)
	v, _ = metricValue(result.Metrics, LogLineCountMetricName, "checkout-1")
	assert.Equal(t, float64(3), v)
}

func TestLogErrorCountCheck_ReadsLargeBacklog(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)

	// ~10 MiB, spread over several seconds
	payload := strings.Repeat("x", 1000)
	lines := 10 * 1024 * 1024 / 1040
	for i := 0; i < lines; i++ {
		streamer.add("checkout-1", "app", state.Start.Add(time.Duration(i)*time.Millisecond), "ERROR "+payload)
	}

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	v, _ := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(lines), v, "all lines are read")
}

func TestLogErrorCountCheck_CutTailMakesTheCountsIncomplete(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)
	t.Cleanup(func() { _, _ = action.Stop(context.Background(), &state) })

	// a flood logs more lines before the stream is opened than its tail delivers
	for i := 1; i <= logStreamTailLines+100; i++ {
		streamer.add("checkout-1", "app", state.Start.Add(time.Duration(i)*time.Nanosecond), "ERROR flood")
	}

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	require.NotNil(t, streamer.lastOpts.TailLines)
	assert.Equal(t, int64(logStreamTailLines), *streamer.lastOpts.TailLines)
	v, _ := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(logStreamTailLines), v)
	assert.True(t, state.Incomplete)
	require.NotNil(t, result.Messages)
	assert.Contains(t, (*result.Messages)[0].Message, "Some logs of pod checkout-1 container app may not have been counted")

}

func TestLogErrorCountCheck_LinesBeforeTheStepDontCutTheTail(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)
	t.Cleanup(func() { _, _ = action.Stop(context.Background(), &state) })

	for i := 1; i <= logStreamTailLines+100; i++ {
		streamer.add("checkout-1", "app", state.Start.Add(-2*time.Second+time.Duration(i)*time.Nanosecond), "ERROR before the step")
	}
	for i := 1; i <= 10; i++ {
		streamer.add("checkout-1", "app", state.Start.Add(time.Duration(i)*time.Nanosecond), "ERROR during the step")
	}

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	v, _ := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(10), v)
	assert.False(t, state.Incomplete)
	assert.Nil(t, result.Messages)
}

func TestCountLogLines_DetectsACutTail(t *testing.T) {
	position := time.Date(2026, 12, 16, 10, 0, 0, 500_000_000, time.UTC)
	line := func(offset time.Duration) string {
		return position.Add(offset).Format(time.RFC3339Nano) + " ERROR\n"
	}
	errorRegex := regexp.MustCompile(DefaultLogErrorPattern)
	tests := []struct {
		name     string
		input    string
		wantCuts int
	}{
		{name: "full tail after the position", input: line(1) + line(2) + line(3), wantCuts: 1},
		{name: "full tail reaching back to the position", input: line(-1) + line(1) + line(2)},
		{name: "tail not full", input: line(1) + line(2)},
		{name: "full tail with lines logged while the stream was opened", input: line(1) + line(time.Millisecond) + line(time.Millisecond+1), wantCuts: 1},
		{name: "lines logged after the stream was opened", input: line(1) + line(time.Minute) + line(time.Minute+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cut := 0
			tail := &logTail{lines: 3, end: position.Add(10 * time.Millisecond), cut: func() { cut++ }}
			cursor := &ContainerLogCursor{LastTime: position}
			require.NoError(t, countLogLines(strings.NewReader(tt.input), cursor, errorRegex, nil, time.Time{}, tail, &sync.Mutex{}))
			assert.Equal(t, tt.wantCuts, cut)
		})
	}
}

func TestCountLogLines_TailEndsWhenTheFirstLineArrives(t *testing.T) {
	requested := time.Now().Add(-time.Minute)
	tests := []struct {
		name     string
		logged   time.Duration
		wantCuts int
	}{
		// the kubelet took the tail a few seconds after the request: the lines still belong to the tail
		{name: "slow kubelet", logged: 5 * time.Second, wantCuts: 1},
		// the tail was empty and the container started to flood later: the lines are followed, not the tail
		{name: "flood after an empty tail", logged: 30 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var input strings.Builder
			for i := 1; i <= 3; i++ {
				input.WriteString(requested.Add(tt.logged+time.Duration(i)).Format(time.RFC3339Nano) + " ERROR\n")
			}
			cut := 0
			tail := &logTail{lines: 3, requested: requested, cut: func() { cut++ }}
			cursor := &ContainerLogCursor{LastTime: requested}
			require.NoError(t, countLogLines(strings.NewReader(input.String()), cursor, regexp.MustCompile(DefaultLogErrorPattern), nil, time.Time{}, tail, &sync.Mutex{}))
			assert.Equal(t, tt.wantCuts, cut)
		})
	}
}

func TestCountLogLines_CountsOutOfOrderLinesWithinARead(t *testing.T) {
	ts := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	input := strings.Join([]string{
		ts.Add(5*time.Millisecond).Format(time.RFC3339Nano) + " INFO stdout",
		ts.Add(4*time.Millisecond).Format(time.RFC3339Nano) + " ERROR stderr, stamped slightly earlier",
		"",
	}, "\n")
	cursor := &ContainerLogCursor{LastTime: ts}
	errorRegex := regexp.MustCompile(DefaultLogErrorPattern)

	require.NoError(t, countLogLines(strings.NewReader(input), cursor, errorRegex, nil, time.Time{}, nil, &sync.Mutex{}))
	assert.Equal(t, 2, cursor.Lines)
	assert.Equal(t, 1, cursor.Errors)
	assert.Equal(t, ts.Add(5*time.Millisecond), cursor.LastTime)

	// reading the same second again does not count anything twice
	require.NoError(t, countLogLines(strings.NewReader(input), cursor, errorRegex, nil, time.Time{}, nil, &sync.Mutex{}))
	assert.Equal(t, 2, cursor.Lines)
	assert.Equal(t, 1, cursor.Errors)
}

func TestLogErrorCountCheck_PrepareRejectsTooManyContainers(t *testing.T) {
	setLogStreamLimits(t, 2, 100)
	pods := []*corev1.Pod{testPod("checkout-1", "app", "sidecar"), testPod("checkout-2", "app")}
	action := newTestLogErrorCountCheck(newFakeLogStreamer(), &pods)

	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 1000}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at most 2 containers")

	// restricting to one container per pod fits into the limit
	state = action.NewEmptyState()
	_, err = action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 1000, "containerName": "app"}))
	require.NoError(t, err)
}

func TestLogErrorCountCheck_PrepareRejectsWhenGlobalLimitIsReached(t *testing.T) {
	setLogStreamLimits(t, 20, 2)
	other := uuid.New()
	require.NoError(t, reserveLogStreamSlots(other, 1, time.Now().Add(time.Minute)))
	t.Cleanup(func() { releaseLogStreamReservation(other) })
	pods := []*corev1.Pod{testPod("checkout-1", "app"), testPod("checkout-2", "app")}
	action := newTestLogErrorCountCheck(newFakeLogStreamer(), &pods)

	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 1000}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "1 already in use")
}

func TestLogErrorCountCheck_PrepareReservesTheSlotsOfTheStep(t *testing.T) {
	setLogStreamLimits(t, 20, 3)
	streamer := &blockingLogStreamer{fakeLogStreamer: newFakeLogStreamer()}
	pods := []*corev1.Pod{testPod("checkout-1", "app"), testPod("checkout-2", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	action.waitForReads = false
	first := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &first, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = action.Stop(context.Background(), &first) })

	// a second step prepared before the first one opened its streams can't take the reserved slots
	second := action.NewEmptyState()
	_, err = action.Prepare(context.Background(), &second, prepareRequest(map[string]any{"duration": 60_000}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "2 already in use")

	// the first step gets all of its streams
	_, _ = action.Start(context.Background(), &first)
	result, err := action.Status(context.Background(), &first)
	require.NoError(t, err)
	assert.Nil(t, result.Messages)
	assert.Equal(t, 2, openLogStreamCount())

	// stopping the step releases its slots
	_, err = action.Stop(context.Background(), &first)
	require.NoError(t, err)
	assert.Eventually(t, func() bool { return openLogStreamCount() == 0 }, time.Second, 10*time.Millisecond)
	_, err = action.Prepare(context.Background(), &second, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Stop(context.Background(), &second)
}

func TestLogErrorCountCheck_PrepareIgnoresTerminatedPods(t *testing.T) {
	setLogStreamLimits(t, 2, 100)
	evicted := testPod("checkout-old", "app")
	evicted.Status.Phase = corev1.PodFailed
	pods := []*corev1.Pod{testPod("checkout-1", "app"), testPod("checkout-2", "app"), evicted}
	action := newTestLogErrorCountCheck(newFakeLogStreamer(), &pods)

	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 1000}))
	require.NoError(t, err)
	_, _ = action.Stop(context.Background(), &state)
}

func TestLogErrorCountCheck_IncompleteCountsCantPassAThreshold(t *testing.T) {
	setLogStreamLimits(t, 1, 100)
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{
		"duration":      60_000,
		"checkMode":     string(LogErrorCountCheckModeTotalExceeded),
		"maxErrorCount": 5,
	}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)
	t.Cleanup(func() { _, _ = action.Stop(context.Background(), &state) })

	// a rollout adds a pod beyond the per-step limit while the first one is followed
	streamer.add("checkout-1", "app", state.Start.Add(time.Millisecond), "ERROR one")
	blocking := &blockingLogStreamer{fakeLogStreamer: streamer}
	action.logStreamer = blocking
	action.waitForReads = false
	_, err = action.Status(context.Background(), &state)
	require.NoError(t, err)
	pods = append(pods, testPod("checkout-2", "app"))
	_, err = action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.True(t, state.Incomplete)

	state.End = time.Now()
	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.True(t, result.Completed)
	require.NotNil(t, result.Error, "a threshold that isn't exceeded can't pass on incomplete counts")
	assert.Equal(t, action_kit_api.Errored, *result.Error.Status)
	assert.Contains(t, result.Error.Title, "can't be verified")
}

func TestLogErrorCountCheck_FollowsNativeSidecars(t *testing.T) {
	streamer := newFakeLogStreamer()
	pod := testPod("checkout-1", "app")
	always := corev1.ContainerRestartPolicyAlways
	pod.Spec.InitContainers = []corev1.Container{{Name: "istio-proxy", RestartPolicy: &always}, {Name: "init-db"}}
	pod.Status.InitContainerStatuses = []corev1.ContainerStatus{
		{Name: "istio-proxy", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}},
		{Name: "init-db", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}},
	}
	pods := []*corev1.Pod{pod}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)
	t.Cleanup(func() { _, _ = action.Stop(context.Background(), &state) })

	streamer.add("checkout-1", "istio-proxy", state.Start.Add(time.Millisecond), "ERROR upstream connect error")
	streamer.add("checkout-1", "init-db", state.Start.Add(time.Millisecond), "ERROR not followed, a regular init container")

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	v, _ := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(1), v)
	assert.Contains(t, state.Cursors, "shop/checkout-1/istio-proxy")
	assert.NotContains(t, state.Cursors, "shop/checkout-1/init-db")
}

func TestLogErrorCountCheck_BacksOffFailingStreams(t *testing.T) {
	streamer := newFakeLogStreamer()
	streamer.failures["checkout-1/app"] = errors.New("forbidden")
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)
	t.Cleanup(func() { _, _ = action.Stop(context.Background(), &state) })

	for i := 0; i < 3; i++ {
		_, err = action.Status(context.Background(), &state)
		require.NoError(t, err)
	}
	streamer.mu.Lock()
	defer streamer.mu.Unlock()
	assert.Equal(t, 1, streamer.calls, "a failing stream is retried with a backoff, not on every status call")
}

func TestLogErrorCountCheck_KeepsCountingWhenTheWorkloadIsGone(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	var podsErr error
	action := newTestLogErrorCountCheck(streamer, &pods)
	action.GetPods = func(_ *client.Client, _ string, _ string) ([]*corev1.Pod, error) {
		if podsErr != nil {
			return nil, podsErr
		}
		return pods, nil
	}
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{
		"duration":      60_000,
		"checkMode":     string(LogErrorCountCheckModeTotalExceeded),
		"maxErrorCount": 0,
	}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)
	t.Cleanup(func() { _, _ = action.Stop(context.Background(), &state) })

	streamer.add("checkout-1", "app", state.Start.Add(time.Millisecond), "ERROR before the deletion")
	_, err = action.Status(context.Background(), &state)
	require.NoError(t, err)

	podsErr = errors.New("Deployment checkout not found")
	state.End = time.Now()
	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	require.NotNil(t, result.Error)
	assert.Equal(t, action_kit_api.Failed, *result.Error.Status, "the errors counted so far are still evaluated")
	require.NotNil(t, result.Messages)
	assert.Contains(t, (*result.Messages)[0].Message, "Deployment checkout not found")
}

func TestLogErrorCountCheck_ReportsAWarningAgainWhenItComesBack(t *testing.T) {
	w := &logWatcher{warnings: map[string]string{}, reportedWarnings: map[string]string{}}
	w.setWarning("k", "limit reached")
	assert.Len(t, w.drainWarnings(), 1)
	assert.Empty(t, w.drainWarnings())

	w.mu.Lock()
	w.clearWarning("k")
	w.setWarning("k", "limit reached")
	w.mu.Unlock()
	assert.Len(t, w.drainWarnings(), 1)
}

func TestLogErrorCountCheck_SkipsContainersBeyondTheLimitDuringTheStep(t *testing.T) {
	setLogStreamLimits(t, 1, 100)
	streamer := &blockingLogStreamer{fakeLogStreamer: newFakeLogStreamer()}
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	action.waitForReads = false
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)
	t.Cleanup(func() { stopLogWatcher(state.ExecutionId) })

	_, err = action.Status(context.Background(), &state)
	require.NoError(t, err)

	// a rollout adds a second pod while the first one is still followed
	pods = append(pods, testPod("checkout-2", "app"))
	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	require.NotNil(t, result.Messages)
	require.Len(t, *result.Messages, 1)
	assert.Contains(t, (*result.Messages)[0].Message, "Not counting the logs of pod checkout-2")

	// the warning is reported once only
	result, err = action.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.Nil(t, result.Messages)
}

func TestLogErrorCountCheck_ClosesStreamsOnStop(t *testing.T) {
	streamer := &blockingLogStreamer{fakeLogStreamer: newFakeLogStreamer()}
	pods := []*corev1.Pod{testPod("checkout-1", "app"), testPod("checkout-2", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	action.waitForReads = false
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)

	_, err = action.Status(context.Background(), &state)
	require.NoError(t, err)
	before := openLogStreamCount()
	require.GreaterOrEqual(t, before, 2)

	_, err = action.Stop(context.Background(), &state)
	require.NoError(t, err)
	// <= as streams of previous tests may still be closing in the background
	assert.Eventually(t, func() bool { return openLogStreamCount() <= before-2 }, time.Second, 10*time.Millisecond)
	logWatchers.Lock()
	assert.NotContains(t, logWatchers.m, state.ExecutionId)
	logWatchers.Unlock()
}

func TestLogErrorCountCheck_ResumesFromStateAfterExtensionRestart(t *testing.T) {
	streamer := newFakeLogStreamer()
	pods := []*corev1.Pod{testPod("checkout-1", "app")}
	action := newTestLogErrorCountCheck(streamer, &pods)
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)

	streamer.add("checkout-1", "app", state.Start.Add(time.Millisecond), "ERROR one")
	_, err = action.Status(context.Background(), &state)
	require.NoError(t, err)

	// the extension restarts: the in-memory watcher is gone, the state is sent again by the platform
	stopLogWatcher(state.ExecutionId)
	streamer.add("checkout-1", "app", state.Start.Add(2*time.Millisecond), "ERROR two")

	result, err := action.Status(context.Background(), &state)
	require.NoError(t, err)
	v, _ := metricValue(result.Metrics, LogErrorCountMetricName, "checkout-1")
	assert.Equal(t, float64(2), v, "counts are resumed from the state without counting lines twice")
}

func startBlockingStep(t *testing.T, podNames ...string) (LogErrorCountCheckAction, *LogErrorCountCheckState, *[]*corev1.Pod) {
	streamer := &blockingLogStreamer{fakeLogStreamer: newFakeLogStreamer()}
	pods := make([]*corev1.Pod, 0, len(podNames))
	for _, name := range podNames {
		pods = append(pods, testPod(name, "app"))
	}
	action := newTestLogErrorCountCheck(streamer, &pods)
	action.waitForReads = false
	state := action.NewEmptyState()
	_, err := action.Prepare(context.Background(), &state, prepareRequest(map[string]any{"duration": 60_000}))
	require.NoError(t, err)
	_, _ = action.Start(context.Background(), &state)
	t.Cleanup(func() { stopLogWatcher(state.ExecutionId) })
	_, err = action.Status(context.Background(), &state)
	require.NoError(t, err)
	return action, &state, &pods
}

func watcherOf(state *LogErrorCountCheckState) *logWatcher {
	logWatchers.Lock()
	defer logWatchers.Unlock()
	return logWatchers.m[state.ExecutionId]
}

func TestLogVolumeBudget_StopsTheHeaviestStepOnly(t *testing.T) {
	previous := extconfig.Config.LogErrorCountMaxLogMiBPerSecond
	extconfig.Config.LogErrorCountMaxLogMiBPerSecond = 1
	t.Cleanup(func() { extconfig.Config.LogErrorCountMaxLogMiBPerSecond = previous })

	heavyAction, heavy, _ := startBlockingStep(t, "heavy-1", "heavy-2")
	lightAction, light, _ := startBlockingStep(t, "light-1")
	heavyWatcher, lightWatcher := watcherOf(heavy), watcherOf(light)
	require.Eventually(t, func() bool {
		heavyWatcher.mu.Lock()
		defer heavyWatcher.mu.Unlock()
		return len(heavyWatcher.active) == 2
	}, time.Second, 10*time.Millisecond)

	// 1 MiB/s over 10s allows 10 MiB per window: 15 MiB + 1 MiB exceed it, 1 MiB alone fits
	heavyWatcher.bytesRead.Add(15 * 1024 * 1024)
	lightWatcher.bytesRead.Add(1 * 1024 * 1024)
	enforceLogVolumeBudget()

	assert.True(t, heavyWatcher.isBudgetExceeded())
	assert.False(t, lightWatcher.isBudgetExceeded())
	require.Eventually(t, func() bool {
		heavyWatcher.mu.Lock()
		defer heavyWatcher.mu.Unlock()
		return len(heavyWatcher.active) == 0
	}, time.Second, 10*time.Millisecond, "the streams of the heavy step are closed")

	result, err := heavyAction.Status(context.Background(), heavy)
	require.NoError(t, err)
	assert.True(t, heavy.LogVolumeBudgetExceeded)
	assert.Nil(t, result.Error, "exceeding the budget doesn't fail the step")
	require.NotNil(t, result.Messages)
	assert.Contains(t, (*result.Messages)[0].Message, "log volume budget of 1 MiB/s")
	heavyWatcher.mu.Lock()
	assert.Empty(t, heavyWatcher.active, "streams are not reopened")
	heavyWatcher.mu.Unlock()

	result, err = lightAction.Status(context.Background(), light)
	require.NoError(t, err)
	assert.False(t, light.LogVolumeBudgetExceeded)
	assert.Nil(t, result.Messages)
}

func TestLogVolumeBudget_AveragesOverTheWindow(t *testing.T) {
	previous := extconfig.Config.LogErrorCountMaxLogMiBPerSecond
	extconfig.Config.LogErrorCountMaxLogMiBPerSecond = 1
	t.Cleanup(func() { extconfig.Config.LogErrorCountMaxLogMiBPerSecond = previous })
	_, state, _ := startBlockingStep(t, "burst-1")
	w := watcherOf(state)

	// a 5 MiB burst within one second is fine on average (limit is 10 MiB per 10s)
	w.bytesRead.Add(5 * 1024 * 1024)
	enforceLogVolumeBudget()
	assert.False(t, w.isBudgetExceeded())

	// sustained volume exceeds it
	w.bytesRead.Add(6 * 1024 * 1024)
	enforceLogVolumeBudget()
	assert.True(t, w.isBudgetExceeded())
}

func TestLogVolumeBudget_ZeroDisablesIt(t *testing.T) {
	previous := extconfig.Config.LogErrorCountMaxLogMiBPerSecond
	extconfig.Config.LogErrorCountMaxLogMiBPerSecond = 0
	t.Cleanup(func() { extconfig.Config.LogErrorCountMaxLogMiBPerSecond = previous })
	_, state, _ := startBlockingStep(t, "unlimited-1")
	w := watcherOf(state)

	w.bytesRead.Add(1024 * 1024 * 1024)
	enforceLogVolumeBudget()
	assert.False(t, w.isBudgetExceeded())
}

func TestLogVolumeBudget_StaysExceededAfterExtensionRestart(t *testing.T) {
	action, state, _ := startBlockingStep(t, "restart-1")
	watcherOf(state).exceedBudget(20*1024*1024, 20*1024*1024)
	_, err := action.Status(context.Background(), state)
	require.NoError(t, err)
	require.True(t, state.LogVolumeBudgetExceeded)

	// extension restart: the watcher is recreated from the state
	stopLogWatcher(state.ExecutionId)
	_, err = action.Status(context.Background(), state)
	require.NoError(t, err)
	w := watcherOf(state)
	assert.True(t, w.isBudgetExceeded())
	w.mu.Lock()
	assert.Empty(t, w.active)
	w.mu.Unlock()
}

// blockingLogStreamer returns streams that stay open (like follow=true) until their context is cancelled.
type blockingLogStreamer struct {
	*fakeLogStreamer
}

func (s *blockingLogStreamer) PodLogs(ctx context.Context, _ string, _ string, _ *corev1.PodLogOptions) (io.ReadCloser, error) {
	reader, writer := io.Pipe()
	go func() {
		<-ctx.Done()
		_ = writer.Close()
	}()
	return reader, nil
}

func TestDefaultLogErrorPattern(t *testing.T) {
	pattern := regexp.MustCompile(DefaultLogErrorPattern)
	for _, line := range []string{
		"ERROR something failed",
		"2026-10-15 [error] boom",
		`{"level":"error","msg":"x"}`,
		"level=ERROR msg=x",
		"FATAL cannot start",
		"panic: runtime error: index out of range",
		"java.lang.NullPointerException: x",
		"Exception in thread \"main\"",
		"CRITICAL disk full",
	} {
		assert.True(t, pattern.MatchString(line), line)
	}
	for _, line := range []string{
		"INFO request served",
		"errors=0",
		"error_count=0",
		"stderr redirected",
		`{"level":"info","msg":"x"}`,
	} {
		assert.False(t, pattern.MatchString(line), line)
	}
}

func TestBuildLogCountMetrics_MarksPointsAboveTheThreshold(t *testing.T) {
	pods := []*corev1.Pod{testPod("checkout-1", "app"), testPod("checkout-2", "app")}
	state := &LogErrorCountCheckState{
		Namespace: "shop", Target: "checkout", MetricLabelKey: "k8s.deployment", MaxErrorCount: 2,
		Cursors: map[string]*ContainerLogCursor{
			"shop/checkout-1/app": {Pod: "checkout-1", Container: "app", Errors: 3},
			"shop/checkout-2/app": {Pod: "checkout-2", Container: "app", Errors: 1},
		},
	}
	labelsOf := func(pod string) map[string]string {
		for _, m := range buildLogCountMetrics(state, pods, time.Now()) {
			if *m.Name == LogErrorCountMetricName && m.Metric["k8s.pod.name"] == pod {
				return m.Metric
			}
		}
		return nil
	}

	state.CheckMode = LogErrorCountCheckModePerPodExceeded
	assert.Equal(t, "true", labelsOf("checkout-1")[LogMaxExceededLabel])
	assert.Equal(t, "false", labelsOf("checkout-2")[LogMaxExceededLabel])
	assert.Equal(t, "2", labelsOf("checkout-1")[LogMaxErrorCountLabel])

	state.CheckMode = LogErrorCountCheckModeTotalExceeded
	assert.Equal(t, "true", labelsOf("checkout-1")[LogMaxExceededLabel], "total 4 > 2 marks every pod")
	assert.Equal(t, "true", labelsOf("checkout-2")[LogMaxExceededLabel])

	state.CheckMode = LogErrorCountCheckModeNone
	assert.NotContains(t, labelsOf("checkout-1"), LogMaxExceededLabel)
	assert.NotContains(t, labelsOf("checkout-1"), LogMaxErrorCountLabel)
}
