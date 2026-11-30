package animation

import (
	"time"

	"github.com/worxbend/twi/internal/display"
)

// Step is how long one frame of effect lasts in mode. Reduced mode slows the
// motion instead of stopping it. The chrome clock uses this when effect is
// the fastest motion on screen. An unknown effect does not move.
func Step(effect TextEffect, mode display.MotionMode) time.Duration {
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
