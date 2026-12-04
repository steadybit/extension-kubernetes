package extcommon

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/steadybit/extension-kubernetes/v2/extconfig"
	"github.com/stretchr/testify/assert"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestGetPodBasedAttributes_warnsAgainAfterDroppingBelowTheLimit(t *testing.T) {
	var buf bytes.Buffer
	originalLogger, originalMax := log.Logger, extconfig.Config.DiscoveryMaxPodCount
	log.Logger = zerolog.New(&buf).Level(zerolog.DebugLevel)
	extconfig.Config.DiscoveryMaxPodCount = 1
	t.Cleanup(func() { log.Logger, extconfig.Config.DiscoveryMaxPodCount = originalLogger, originalMax })

	owner := metav1.ObjectMeta{Namespace: "shop", Name: "checkout-warn-test"}
	tooMany := []*v1.Pod{{}, {}}
	levels := func() []string {
		var result []string
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if strings.Contains(line, "checkout-warn-test has more than 1 pods") {
				result = append(result, strings.Split(strings.Split(line, `"level":"`)[1], `"`)[0])
			}
		}
		buf.Reset()
		return result
	}

	assert.Equal(t, tooManyPodsAttributes, GetPodBasedAttributes("deployment", owner, tooMany, nil))
	assert.Equal(t, []string{"warn"}, levels(), "first time over the limit")

	GetPodBasedAttributes("deployment", owner, tooMany, nil)
	assert.Equal(t, []string{"debug"}, levels(), "still over the limit")

	GetPodBasedAttributes("deployment", owner, nil, nil)
	assert.Empty(t, levels(), "back under the limit")

	GetPodBasedAttributes("deployment", owner, tooMany, nil)
	assert.Equal(t, []string{"warn"}, levels(), "over the limit again")
}
