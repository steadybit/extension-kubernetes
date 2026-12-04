package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"k8s.io/klog/v2"
)

func TestKlogLevel(t *testing.T) {
	assert.Equal(t, zerolog.InfoLevel, klogLevel("I1204 10:00:00.000000       1 reflector.go:100] Caches populated"))
	assert.Equal(t, zerolog.WarnLevel, klogLevel("W1204 10:00:00.000000       1 reflector.go:561] failed to list *v1.Pod"))
	assert.Equal(t, zerolog.ErrorLevel, klogLevel("E1204 10:00:00.000000       1 reflector.go:158] Unhandled Error"))
	assert.Equal(t, zerolog.ErrorLevel, klogLevel("F1204 10:00:00.000000       1 main.go:1] fatal"))
	assert.Equal(t, zerolog.InfoLevel, klogLevel(""))
}

func TestKlogBridgeLogsEachLineOnce(t *testing.T) {
	var buf bytes.Buffer
	original := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = original })

	initKlogBridge(false)
	klog.Warning("bridge-test-warning")
	klog.Error("bridge-test-error")
	klog.Flush()

	out := buf.String()
	assert.Equal(t, 1, strings.Count(out, "bridge-test-warning"), out)
	assert.Equal(t, 1, strings.Count(out, "bridge-test-error"), out)
	assert.Contains(t, out, `"level":"warn"`)
	assert.Contains(t, out, `"level":"error"`)
}
