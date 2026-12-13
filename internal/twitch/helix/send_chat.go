package helix

import (
	"context"
	"errors"
	"net/http"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/jsonbody"
)

var errInvalidSendResponse = errors.New("invalid Twitch send acknowledgement")

// SendChatRequest contains the documented user-token sending fields.
type SendChatRequest struct {
	// ForSourceOnly is omitted for user tokens and explicitly selected for app tokens.
	ForSourceOnly    *bool  `json:"for_source_only,omitempty"`
	BroadcasterID    string `json:"broadcaster_id"`
	SenderID         string `json:"sender_id"`
	Message          string `json:"message"`
	ReplyToMessageID string `json:"reply_parent_message_id,omitempty"`
}

type dropReasonWire struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type sendChatResultWire struct {
	MessageID  string          `json:"message_id"`
	IsSent     bool            `json:"is_sent"`
	DropReason *dropReasonWire `json:"drop_reason"`
}

func (w sendChatResultWire) receipt() twitch.SendReceipt {
	receipt := twitch.SendReceipt{MessageID: w.MessageID, Sent: w.IsSent}
	if w.DropReason != nil {
		receipt.DropCode, receipt.DropMessage = w.DropReason.Code, w.DropReason.Message
	}
	return receipt
}

// SendChatClient sends once. Ambiguous responses are never retried.
type SendChatClient struct {
	transport
	endpoint string
}

func NewSendChatClient(cfg ClientConfig) *SendChatClient {
	return &SendChatClient{transport: newTransport(cfg), endpoint: endpointOrDefault(cfg.Endpoint, defaultHelixChatMessagesURL)}
}

// Send returns Twitch's receipt for one chat message. A failure once the
// request was sent matches a send class from the twitch package through
// errors.Is (ErrSendRejected, ErrSendForbidden, ErrAuthFailed or
// ErrSendOutcomeUnknown) and keeps any *HTTPError reachable through errors.As
// for diagnostics. A failure before sending (a done context, an unencodable
// request) carries no class.
func (c *SendChatClient) Send(ctx context.Context, input SendChatRequest) (twitch.SendReceipt, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return twitch.SendReceipt{}, err
		}
		bounded, cancel := c.attemptContext(ctx)
		receipt, err := c.sendOnce(bounded, input)
		cancel()
		var failure *HTTPError
		if err == nil || !errors.As(err, &failure) {
			return receipt, err
		}
		delay, retry := c.retry.next(ctx, failure, attempt, (*HTTPError).RetryableSend)
		if !retry {
			return receipt, err
		}
		if waitErr := c.retry.WaitFunc(ctx, delay); waitErr != nil {
			return receipt, waitFailure(err, waitErr)
		}
	}
}
func (c *SendChatClient) sendOnce(ctx context.Context, input SendChatRequest) (twitch.SendReceipt, error) {
	req, err := c.newJSONRequest(ctx, writeRequest{method: http.MethodPost, endpoint: c.endpoint, body: input}, writeLabels{encodeAction: "encode chat send", createAction: "create chat send"})
	if err != nil {
		return twitch.SendReceipt{}, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return twitch.SendReceipt{}, classifiedSendError(credentialSafeUserError("send chat", err, c.token()), twitch.ErrSendOutcomeUnknown)
	}
	defer resp.Body.Close()
	if !isSuccess(resp) {
		return twitch.SendReceipt{}, classifiedSendError(c.responseError(resp, errorLabels{action: "send chat", endpoint: "Send Chat Message"}), sendStatusClasses(resp.StatusCode)...)
	}
	var payload struct {
		Data []sendChatResultWire `json:"data"`
	}
	if err = jsonbody.Decode(resp.Body, maxResponseBodySize, &payload); err != nil {
		return twitch.SendReceipt{}, classifiedSendError(credentialSafeUserError("decode send response", err, c.token()), twitch.ErrSendOutcomeUnknown)
	}
	if len(payload.Data) != 1 {
		return twitch.SendReceipt{}, classifiedSendError(errInvalidSendResponse, twitch.ErrSendOutcomeUnknown)
	}
	if payload.Data[0].IsSent && payload.Data[0].MessageID == "" {
		return twitch.SendReceipt{}, classifiedSendError(errInvalidSendResponse, twitch.ErrSendOutcomeUnknown)
	}
	if reason := payload.Data[0].DropReason; reason != nil {
		credentials := auth.TokenCredentials{OAuthToken: secret.NewSecret(c.token())}
		reason.Code = redactCredentials(reason.Code, credentials)
		reason.Message = redactCredentials(reason.Message, credentials)
	}
	return payload.Data[0].receipt(), nil
}

// sendStatusClasses maps a non-2xx Send Chat Message status to its send
// classes. Only 401 may be fixed by a token refresh; 403 means the sender may
// not post in the room. Any other 4xx is a definitive rejection, and every
// other status may hide an accepted message.
func sendStatusClasses(status int) []error {
	switch {
	case status == http.StatusUnauthorized:
		return []error{twitch.ErrSendRejected, twitch.ErrAuthFailed}
	case status == http.StatusForbidden:
		return []error{twitch.ErrSendRejected, twitch.ErrSendForbidden}
	case status >= 400 && status < 500:
		return []error{twitch.ErrSendRejected}
	default:
		return []error{twitch.ErrSendOutcomeUnknown}
	}
}

// classifiedSendError tags cause with its send classes. Its text stays the
// cause's own, because the producer copies it verbatim into the send result.
func classifiedSendError(cause error, classes ...error) error {
	return &sendError{cause: cause, classes: classes}
}

type sendError struct {
	cause   error
	classes []error
}

func (e *sendError) Error() string   { return e.cause.Error() }
func (e *sendError) Unwrap() []error { return append([]error{e.cause}, e.classes...) }
