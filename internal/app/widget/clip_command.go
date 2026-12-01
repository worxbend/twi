package widget

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// clipOffsets carries the optional "T-<offset>" arguments from a /clip
// command. They are never sent to Twitch - Create Clip has no parameter for
// a start time, end time, or duration, and only ever captures approximately
// the last 30-60 seconds at the moment of the call. They're kept purely to
// echo the requested range back to the user alongside the clip's edit URL,
// as a reminder of what to trim to in Twitch's own clip editor.
type ClipOffsets struct {
	HasStart   bool
	StartLabel string
	StartAgo   time.Duration
	HasEnd     bool
	EndLabel   string
	EndAgo     time.Duration
}

// parseClipCommand recognizes a "/clip [T-<offset>] [T-<offset>]" chat
// command, e.g. "/clip", "/clip T-5m" (5 minutes ago until now), or
// "/clip T-4m T-2m" (between two past offsets). ok reports whether draft is
// a /clip command at all, so callers know to intercept it instead of
// sending it as chat text; when ok is true and err is non-nil, draft was a
// /clip command with invalid arguments.
func ParseClipCommand(draft string) (offsets ClipOffsets, ok bool, err error) {
	fields := strings.Fields(strings.TrimSpace(draft))
	if len(fields) == 0 || !strings.EqualFold(fields[0], "/clip") {
		return ClipOffsets{}, false, nil
	}
	const Usage = "usage: /clip [T-<offset>] [T-<offset>], e.g. /clip T-5m or /clip T-4m T-2m"

	args := fields[1:]
	if len(args) > 2 {
		return ClipOffsets{}, true, errors.New(Usage)
	}
	if len(args) >= 1 {
		ago, label, parseErr := ParseClipOffset(args[0])
		if parseErr != nil {
			return ClipOffsets{}, true, parseErr
		}
		offsets.HasStart = true
		offsets.StartAgo = ago
		offsets.StartLabel = label
	}
	if len(args) == 2 {
		ago, label, parseErr := ParseClipOffset(args[1])
		if parseErr != nil {
			return ClipOffsets{}, true, parseErr
		}
		if ago >= offsets.StartAgo {
			return ClipOffsets{}, true, errors.New("start offset must be further in the past than end offset (e.g. /clip T-4m T-2m)")
		}
		offsets.HasEnd = true
		offsets.EndAgo = ago
		offsets.EndLabel = label
	}
	return offsets, true, nil
}

// parseClipOffset parses one "T-<number><unit>" token (unit is s, m, or h),
// returning how long ago it refers to and a normalized label for display.
func ParseClipOffset(token string) (time.Duration, string, error) {
	invalid := fmt.Errorf("invalid offset %q, expected T-<number><s|m|h>, e.g. T-5m", token)
	lower := strings.ToLower(strings.TrimSpace(token))
	if !strings.HasPrefix(lower, "t-") || len(lower) < 3 {
		return 0, "", invalid
	}
	body := lower[2:]
	unit := body[len(body)-1]
	amount, err := strconv.Atoi(body[:len(body)-1])
	if err != nil || amount <= 0 {
		return 0, "", invalid
	}
	var unitDuration time.Duration
	switch unit {
	case 's':
		unitDuration = time.Second
	case 'm':
		unitDuration = time.Minute
	case 'h':
		unitDuration = time.Hour
	default:
		return 0, "", invalid
	}
	if time.Duration(amount) > math.MaxInt64/unitDuration {
		return 0, "", invalid
	}
	return time.Duration(amount) * unitDuration, body, nil
}

// formatClipOffsets renders the requested range for display, or "" when the
// command had no offsets at all (a plain "/clip").
func FormatClipOffsets(offsets ClipOffsets) string {
	switch {
	case offsets.HasStart && offsets.HasEnd:
		return "requested " + offsets.StartLabel + " ago -> " + offsets.EndLabel + " ago"
	case offsets.HasStart:
		return "requested " + offsets.StartLabel + " ago -> now"
	default:
		return ""
	}
}
