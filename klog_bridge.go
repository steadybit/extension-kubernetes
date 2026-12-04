package main

import (
	"flag"
	"strings"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"k8s.io/klog/v2"
)

func initKlogBridge(logKubernetesHttpRequests bool) {
	klog.InitFlags(nil)
	_ = flag.Set("logtostderr", "false")
	if logKubernetesHttpRequests {
		_ = flag.Set("vmodule", "round_trippers=6")
	}
	flag.Parse()
	klog.SetOutput(zeroLogWriter{})
}

type zeroLogWriter struct {
	includes []string
}

func (e zeroLogWriter) Write(p []byte) (int, error) {
	logMessage := strings.ReplaceAll(string(p), "\n", "")
	log.WithLevel(klogLevel(logMessage)).Msgf("klog --> %s", logMessage)
	return len(p), nil
}

// klogLevel reads the severity from klog's header ("I1204 10:00:00.000000 ...", "W...", "E...", "F..."), so reflector
// warnings and errors keep their level instead of all showing up as INFO.
func klogLevel(line string) zerolog.Level {
	if len(line) == 0 {
		return zerolog.InfoLevel
	}
	switch line[0] {
	case 'W':
		return zerolog.WarnLevel
	case 'E', 'F':
		return zerolog.ErrorLevel
	default:
		return zerolog.InfoLevel
	}
}
