package broadcast

// Feature names one Twitch-backed capability of a Session, each served by
// one port.
type Feature int

const (
	FeatureStreamStatus Feature = iota
	FeatureChannelInfo
	FeatureCategories
	FeatureUsers
	FeatureMarkers
	FeatureClips
	FeatureFollowers
	FeatureSubscriptions
	FeatureFollowedChannels
)

var featureNames = [...]string{
	FeatureStreamStatus:     "stream status",
	FeatureChannelInfo:      "stream info",
	FeatureCategories:       "category search",
	FeatureUsers:            "user lookup",
	FeatureMarkers:          "stream markers",
	FeatureClips:            "clips",
	FeatureFollowers:        "follower count",
	FeatureSubscriptions:    "subscriber count",
	FeatureFollowedChannels: "followed channels",
}

func (f Feature) String() string {
	if f < 0 || int(f) >= len(featureNames) {
		return "unknown feature"
	}
	return featureNames[f]
}

// Has reports whether the port behind f is wired. A nil Session has none.
func (s *Session) Has(f Feature) bool {
	if s == nil {
		return false
	}
	switch f {
	case FeatureStreamStatus:
		return s.ports.Streams != nil
	case FeatureChannelInfo:
		return s.ports.Channels != nil
	case FeatureCategories:
		return s.ports.Games != nil
	case FeatureUsers:
		return s.ports.Users != nil
	case FeatureMarkers:
		return s.ports.Markers != nil
	case FeatureClips:
		return s.ports.Clips != nil
	case FeatureFollowers:
		return s.ports.Followers != nil
	case FeatureSubscriptions:
		return s.ports.Subscriptions != nil
	case FeatureFollowedChannels:
		return s.ports.FollowedChannels != nil
	}
	return false
}

// UnavailableError is returned by a Session method whose port is not wired,
// which happens when Twitch API credentials are missing or the feature is
// configured off.
type UnavailableError struct {
	Feature Feature
}

func (e UnavailableError) Error() string {
	return e.Feature.String() + ": unavailable (requires Twitch API credentials; run `twi login`)"
}
