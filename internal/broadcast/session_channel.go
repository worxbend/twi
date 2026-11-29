package broadcast

import "context"

// ClipTarget names the channel to clip. ID is its broadcaster ID when the
// caller already knows it; otherwise it is resolved from Login.
type ClipTarget struct {
	Login string
	ID    string
}

// ClipResult is a created clip and the broadcaster ID it was cut from. The
// ID is set whenever it was resolved, even when Create Clip then failed, so
// callers can cache it.
type ClipResult struct {
	BroadcasterID string
	Clip          Clip
}

// CreateClip clips target's live stream. A target that is the token owner
// reuses, and fills, the cached self ID.
func (s *Session) CreateClip(ctx context.Context, target ClipTarget) (ClipResult, error) {
	if !s.Has(FeatureClips) {
		return ClipResult{}, UnavailableError{Feature: FeatureClips}
	}
	id, err := s.clipBroadcasterID(ctx, target)
	if err != nil {
		return ClipResult{}, err
	}
	clip, err := s.ports.Clips.CreateClip(ctx, id)
	if err != nil {
		return ClipResult{BroadcasterID: id}, err
	}
	return ClipResult{BroadcasterID: id, Clip: clip}, nil
}

func (s *Session) clipBroadcasterID(ctx context.Context, target ClipTarget) (string, error) {
	self := s.isSelf(target.Login)
	if target.ID != "" {
		if self {
			s.rememberSelfID(target.ID)
		}
		return target.ID, nil
	}
	if self {
		if id := s.KnownSelfID(); id != "" {
			return id, nil
		}
	}
	id, err := s.UserID(ctx, target.Login)
	if err == nil && self {
		s.rememberSelfID(id)
	}
	return id, err
}

// Metrics are the token owner's follower and subscriber counts. Each half
// carries its own error, because either lookup may be unavailable or fail
// while the other succeeds.
type Metrics struct {
	Followers        FollowersPage
	FollowersErr     error
	Subscriptions    SubscriptionsPage
	SubscriptionsErr error
}

// Metrics fetches the token owner's follower and subscriber counts. The
// error is set only when the owner's ID cannot be resolved; a half whose
// lookup is unavailable reports UnavailableError in its own field.
func (s *Session) Metrics(ctx context.Context) (Metrics, error) {
	if !s.Has(FeatureFollowers) && !s.Has(FeatureSubscriptions) {
		return Metrics{}, UnavailableError{Feature: FeatureFollowers}
	}
	id, err := s.SelfID(ctx)
	if err != nil {
		return Metrics{}, err
	}
	metrics := Metrics{
		FollowersErr:     UnavailableError{Feature: FeatureFollowers},
		SubscriptionsErr: UnavailableError{Feature: FeatureSubscriptions},
	}
	if s.Has(FeatureFollowers) {
		metrics.Followers, metrics.FollowersErr = s.ports.Followers.GetChannelFollowers(ctx, id, metricsFollowerLimit)
	}
	if s.Has(FeatureSubscriptions) {
		metrics.Subscriptions, metrics.SubscriptionsErr = s.ports.Subscriptions.GetBroadcasterSubscriptions(ctx, id, metricsSubscriptionLimit)
	}
	return metrics, nil
}
