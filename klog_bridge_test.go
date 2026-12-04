package main

import (
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
)

func TestKlogLevel(t *testing.T) {
	assert.Equal(t, zerolog.InfoLevel, klogLevel("I1204 10:00:00.000000       1 reflector.go:100] Caches populated"))
	assert.Equal(t, zerolog.WarnLevel, klogLevel("W1204 10:00:00.000000       1 reflector.go:561] failed to list *v1.Pod"))
	assert.Equal(t, zerolog.ErrorLevel, klogLevel("E1204 10:00:00.000000       1 reflector.go:158] Unhandled Error"))
	assert.Equal(t, zerolog.ErrorLevel, klogLevel("F1204 10:00:00.000000       1 main.go:1] fatal"))
	assert.Equal(t, zerolog.InfoLevel, klogLevel(""))
}
