package animation

import (
	"time"

	"github.com/worxbend/twi/internal/display"
)

// defaultTextStep keeps every effect readable at the shared frame clock's
// rate. Reduced mode roughly halves the motion instead of disabling it, which
// matches how the reveal queue treats the same setting.
func defaultTextStep(effect TextEffect, mode display.MotionMode) time.Duration {
	reduced := mode == display.MotionReduced
	switch effect {
	case EffectTypewriter:
		if reduced {
			return 90 * time.Millisecond
		}
		return 45 * time.Millisecond
	case EffectGradientWave:
		if reduced {
			return 200 * time.Millisecond
		}
		return 100 * time.Millisecond
	case EffectShimmer:
		if reduced {
			return 160 * time.Millisecond
		}
		return 80 * time.Millisecond
	case EffectBounce:
		if reduced {
			return 180 * time.Millisecond
		}
		return 90 * time.Millisecond
	default:
		return 0
	}
}
