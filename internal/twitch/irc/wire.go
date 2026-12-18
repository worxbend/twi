package irc

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/textsafe"
)

// Twitch IRC wire facts shared by managedSession (the chat client's socket)
// and Producer (the synchronous sender). Each used to keep its own copy, and
// the copies had begun to drift (NET-014).
const (
	twitchIRCAddr = "irc.chat.twitch.tv:6697"
	dialTimeout   = 15 * time.Second
	writeTimeout  = 15 * time.Second
	maxLineBytes  = 64 * 1024

	maxReplyParentIDBytes = 512
	// replyParentIDForbidden would end the IRCv3 tag value or the line.
	replyParentIDForbidden = " ;\\\t\r\n"
)

// dialTwitchIRC opens a TLS connection to Twitch chat. TLS takes the server
// name from twitchIRCAddr. Both TCP connect and TLS handshake are bounded by
// dialTimeout while respecting any earlier caller deadline.
func dialTwitchIRC(ctx context.Context) (net.Conn, error) {
	return dialTLSAddr(ctx, twitchIRCAddr, dialTimeout)
}

func dialTLSAddr(ctx context.Context, addr string, timeout time.Duration) (net.Conn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: timeout}, Config: &tls.Config{MinVersion: tls.VersionTLS12}}
	return dialer.DialContext(dialCtx, "tcp", addr)
}

// registrationLines are the lines that open a session, in order.
func registrationLines(caps []string, token, nick string) []string {
	return []string{"CAP REQ :" + strings.Join(caps, " "), "PASS " + token, "NICK " + nick}
}

// newLineScanner splits an IRC stream into lines of at most maxLineBytes.
func newLineScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), maxLineBytes)
	return scanner
}

// validateReplyParentID accepts an id that is safe to send as a
// reply-parent-msg-id tag value. An empty id means "not a reply" and passes.
func validateReplyParentID(id string) error {
	if !utf8.ValidString(id) || len(id) > maxReplyParentIDBytes || strings.ContainsAny(id, replyParentIDForbidden) {
		return errors.New("invalid IRC reply identifier")
	}
	for _, character := range id {
		if unicode.IsControl(character) {
			return errors.New("invalid IRC reply identifier")
		}
	}
	return nil
}

// authNoticeTexts are the NOTICE bodies Twitch sends when login itself fails.
//
// These arrive before registration completes, on the "*" channel, with no
// msg-id, so the text is the only signal available. Every tagged notice --
// msg_banned, no_permission, msg_channel_suspended and the rest -- describes
// channel or account state on a connection that authenticated fine, and none
// of them belong here.
var authNoticeTexts = []string{
	"login authentication failed",
	"login unsuccessful",
	"improperly formatted auth",
}

// isAuthNoticeText reports whether a NOTICE body means the credentials were
// rejected.
//
// It matches the specific bodies Twitch sends for a failed login rather than
// searching for "auth", "invalid", "permission" or "scope" anywhere in the
// notice. That broad matching flipped the whole client to a failed state --
// red status bar, "verify your OAuth token" -- on an ordinary no_permission
// notice, while the connection was perfectly healthy.
func isAuthNoticeText(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return false
	}
	return slices.ContainsFunc(authNoticeTexts, func(known string) bool {
		return strings.Contains(text, known)
	})
}

// errMalformedLine reports a line from Twitch that the gempir parser
// panicked on.
var errMalformedLine = errors.New("malformed IRC line")

// parseWireLine parses one line from Twitch. gempir indexes parts it assumes
// every line carries (a badge version, an emote range inside the text, a
// command's first parameter), so a line without them panics. The recover
// turns that into errMalformedLine: the reader skips one line instead of
// crashing twi.
func parseWireLine(line string) (message gempir.Message, err error) {
	defer func() {
		if recover() != nil {
			message, err = nil, errMalformedLine
		}
	}()
	return gempir.ParseMessage(line), nil
}

// malformedLine is what managedSession forwards in place of a line
// parseWireLine rejected, so the Client counts and logs it. prefix is at
// most the first 32 bytes of the line, display-safe.
type malformedLine struct{ prefix string }

func (*malformedLine) GetType() gempir.MessageType { return gempir.UNSET }

func newMalformedLine(line string) *malformedLine {
	return &malformedLine{prefix: textsafe.Display(line[:min(len(line), 32)])}
}

// writeLine writes one IRC line and its CRLF. A writer that takes fewer
// bytes without an error reports io.ErrShortWrite: the rest of the line
// never reached the server. managedSession and Producer both write through
// it, so the check cannot drift between them.
func writeLine(w io.Writer, line string) error {
	payload := line + "\r\n"
	n, err := io.WriteString(w, payload)
	if err == nil && n != len(payload) {
		err = io.ErrShortWrite
	}
	return err
}
