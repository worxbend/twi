package render

import (
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/goldentest"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

const wrappedURLGoldenPath = "testdata/wrapped_url.golden"

type osc8Span struct {
	url     string
	visible string
}

// parseOSC8Spans validates every OSC sequence in line and returns the visible
// text of each OSC 8 hyperlink paired with its URI target. It fails on
// unterminated sequences, nested opens, stray closes, non-OSC-8 OSC escapes,
// or any unsafe/control/non-UTF-8 byte inside the URI payload.
func parseOSC8Spans(line string) ([]osc8Span, error) {
	var spans []osc8Span
	open := false
	curURL := ""
	var curText strings.Builder
	for i := 0; i < len(line); {
		if line[i] == 0x1b && i+1 < len(line) && line[i+1] == ']' {
			next, payload, err := cutOSC8(line, i)
			if err != nil {
				return nil, err
			}
			if payload == "" {
				if !open {
					return nil, fmt.Errorf("OSC 8 close without open at offset %d in %q", i, line)
				}
				spans = append(spans, osc8Span{url: curURL, visible: ansi.Strip(curText.String())})
				open, curURL = false, ""
				curText.Reset()
			} else {
				if open {
					return nil, fmt.Errorf("nested OSC 8 open %q while %q is open in %q", payload, curURL, line)
				}
				open, curURL = true, payload
			}
			i = next
			continue
		}
		if open {
			curText.WriteByte(line[i])
		}
		i++
	}
	if open {
		return nil, fmt.Errorf("unterminated OSC 8 hyperlink %q at end of line %q", curURL, line)
	}
	return spans, nil
}

func cutOSC8(line string, start int) (next int, payload string, err error) {
	end := strings.Index(line[start+2:], osc8ST)
	if end < 0 {
		return 0, "", fmt.Errorf("unterminated OSC sequence at offset %d in %q", start, line)
	}
	body := line[start+2 : start+2+end]
	if !strings.HasPrefix(body, "8;;") {
		return 0, "", fmt.Errorf("unexpected OSC sequence %q in %q", body, line)
	}
	payload = strings.TrimPrefix(body, "8;;")
	if payload != "" {
		if err := validateOSC8Payload(payload); err != nil {
			return 0, "", err
		}
	}
	return start + 2 + end + len(osc8ST), payload, nil
}

func validateOSC8Payload(payload string) error {
	if !utf8.ValidString(payload) {
		return fmt.Errorf("OSC 8 payload is not valid UTF-8: %q", payload)
	}
	if textsafe.NeedsSanitizing(payload) {
		return fmt.Errorf("OSC 8 payload contains unsafe characters: %q", payload)
	}
	for _, r := range payload {
		if unicode.IsControl(r) || r == ' ' {
			return fmt.Errorf("OSC 8 payload contains control or space rune %U: %q", r, payload)
		}
	}
	return nil
}

type hyperlinkMatchCase struct {
	name string
	msg  twitch.ChatMessage
	want []osc8Span
}

func hyperlinkMatchCases() []hyperlinkMatchCase {
	eventSub := goldenChat("")
	eventSub.Fragments = []twitch.MessageFragment{
		{Type: twitch.FragmentText, Text: "read https://example.net/guide "},
		{Type: twitch.FragmentMention, Text: "@viewer"},
	}
	ircEmotes := goldenChat("Kappa https://example.org/clip Kappa")
	ircEmotes.Emotes = []twitch.Emote{
		{ID: "25", Name: "Kappa", Start: 0, End: 4},
		{ID: "25", Name: "Kappa", Start: 31, End: 35},
	}
	return []hyperlinkMatchCase{
		{
			name: "http and https",
			msg:  goldenChat("visit http://example.com and https://example.org/docs?q=go&v=2#top!"),
			want: []osc8Span{
				{url: "http://example.com", visible: "http://example.com"},
				{url: "https://example.org/docs?q=go&v=2#top", visible: "https://example.org/docs?q=go&v=2#top"},
			},
		},
		{
			name: "uppercase scheme",
			msg:  goldenChat("see HTTPS://EXAMPLE.COM/Path"),
			want: []osc8Span{{url: "HTTPS://EXAMPLE.COM/Path", visible: "HTTPS://EXAMPLE.COM/Path"}},
		},
		{
			name: "balanced parens and trailing punctuation",
			msg:  goldenChat("check (https://en.wikipedia.org/wiki/Go_(programming_language))."),
			want: []osc8Span{{
				url:     "https://en.wikipedia.org/wiki/Go_(programming_language)",
				visible: "https://en.wikipedia.org/wiki/Go_(programming_language)",
			}},
		},
		{
			name: "at sign inside URL stays one link",
			msg:  goldenChat("watch https://www.youtube.com/@streamer/live now"),
			want: []osc8Span{{url: "https://www.youtube.com/@streamer/live", visible: "https://www.youtube.com/@streamer/live"}},
		},
		{
			name: "eventsub text fragment",
			msg:  eventSub,
			want: []osc8Span{{url: "https://example.net/guide", visible: "https://example.net/guide"}},
		},
		{
			name: "irc emote ranges around URL",
			msg:  ircEmotes,
			want: []osc8Span{{url: "https://example.org/clip", visible: "https://example.org/clip"}},
		},
	}
}

func TestHyperlinksMatchStrictHTTPAndHTTPS(t *testing.T) {
	opts := DefaultOptions(120)
	for _, tc := range hyperlinkMatchCases() {
		t.Run(tc.name, func(t *testing.T) {
			assertSingleRowHyperlinks(t, tc.msg, opts, tc.want)
		})
	}
}

func TestHyperlinksPreserveStateCodeAndPorts(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []osc8Span
	}{
		{
			name: "state query param and fragment",
			text: "see https://github.com/golang/go/issues?state=open#section",
			want: []osc8Span{{
				url:     "https://github.com/golang/go/issues?state=open#section",
				visible: "https://github.com/golang/go/issues?state=open#section",
			}},
		},
		{
			name: "code query param",
			text: "use https://example.com/redeem?code=SPRING2026 today",
			want: []osc8Span{{
				url:     "https://example.com/redeem?code=SPRING2026",
				visible: "https://example.com/redeem?code=SPRING2026",
			}},
		},
		{
			name: "named ipv4 and ipv6 hosts with ports",
			text: "https://example.com:8443/p http://127.0.0.1:8080/s http://[::1]:8080/v6",
			want: []osc8Span{
				{url: "https://example.com:8443/p", visible: "https://example.com:8443/p"},
				{url: "http://127.0.0.1:8080/s", visible: "http://127.0.0.1:8080/s"},
				{url: "http://[::1]:8080/v6", visible: "http://[::1]:8080/v6"},
			},
		},
		{
			name: "non-scheme leading dash or numbered prefix",
			text: "-https://example.com/dash 1.https://example.com/num",
			want: []osc8Span{
				{url: "https://example.com/dash", visible: "https://example.com/dash"},
				{url: "https://example.com/num", visible: "https://example.com/num"},
			},
		},
	}

	opts := DefaultOptions(200)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertSingleRowHyperlinks(t, goldenChat(tc.text), opts, tc.want)
		})
	}
}

func assertSingleRowHyperlinks(t *testing.T, msg twitch.ChatMessage, opts Options, want []osc8Span) {
	t.Helper()
	rows := Rows(msg, opts)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	styled := rows[0].TerminalString()
	spans, err := parseOSC8Spans(styled)
	if err != nil {
		t.Fatalf("parseOSC8Spans: %v", err)
	}
	if len(spans) != len(want) {
		t.Fatalf("spans = %+v, want %+v\nstyled: %q", spans, want, styled)
	}
	for i := range want {
		if spans[i] != want[i] {
			t.Errorf("span[%d] = %+v, want %+v", i, spans[i], want[i])
		}
	}
	if got, plain := ansi.Strip(styled), rows[0].Plain(); got != plain {
		t.Errorf("ansi.Strip(styled) = %q, Plain = %q", got, plain)
	}
	if got, width := ansi.StringWidth(styled), rows[0].Width(); got != width {
		t.Errorf("ansi.StringWidth(styled) = %d, Row.Width = %d", got, width)
	}
}

func TestHyperlinksDisabledAndDeletedEmitNoOSC8(t *testing.T) {
	msg := goldenChat("see https://example.com/docs")

	disabled := DefaultOptions(80)
	disabled.DisableHyperlinks = true
	disabledRows := Rows(msg, disabled)
	enabledRows := Rows(msg, DefaultOptions(80))

	if strings.Contains(disabledRows[0].TerminalString(), "\x1b]8;") {
		t.Fatalf("DisableHyperlinks emitted OSC 8: %q", disabledRows[0].TerminalString())
	}
	if disabledRows[0].Plain() != enabledRows[0].Plain() {
		t.Fatalf("Plain changed when hyperlinks disabled: %q vs %q", disabledRows[0].Plain(), enabledRows[0].Plain())
	}

	deleted := msg
	deleted.Deleted = true
	for _, row := range Rows(deleted, DefaultOptions(80)) {
		if strings.Contains(row.TerminalString(), "\x1b]8;") {
			t.Fatalf("deleted message emitted OSC 8: %q", row.TerminalString())
		}
	}
}

func TestHyperlinksRejectNonHTTPSchemes(t *testing.T) {
	cases := []string{
		"javascript:alert(1)",
		"javascript:https://example.com",
		"file:///etc/passwd",
		"file:///https://example.com",
		"ftp://files.example.com/pub",
		"data:text/html,<script>alert(1)</script>",
		"mailto:user@example.com",
		"xhttps://example.com/prefixed",
		"myhttp://example.com/prefixed",
		"view-source:https://example.com",
		"blob:https://example.com/1234",
		"git+https://example.com/repo",
		"see git+https://example.com/repo",
		"custom-https://example.com/path",
		"foo.http://example.com/path",
		"example.com/no-scheme",
		"https://",
		"https:///",
		"http://?foo=1",
		"http://:80/foo",
		"https://:443/foo",
		"http://:/foo",
	}

	opts := DefaultOptions(120)
	for _, text := range cases {
		t.Run(text, func(t *testing.T) {
			rows := Rows(goldenChat(text), opts)
			for _, row := range rows {
				styled := row.TerminalString()
				if strings.Contains(styled, "\x1b]8;") {
					t.Fatalf("text %q unexpectedly produced OSC 8: %q", text, styled)
				}
				if got, want := ansi.Strip(styled), row.Plain(); got != want {
					t.Fatalf("shown text changed: %q != %q", got, want)
				}
			}
		})
	}
}

func TestHyperlinksHostileMessageTextSanitised(t *testing.T) {
	cases := []struct {
		name        string
		text        string
		forbidden   []string
		wantNoLinks bool
	}{
		{
			name:      "ESC and OSC 8 ST breakout",
			text:      "see https://example.com/a\x1b]8;;https://evil.example\x1b\\b",
			forbidden: []string{"\x1b]8;;https://example.com/a\x1b"},
		},
		{name: "BEL inside URL", text: "see https://example.com/a\x07b"},
		{name: "CSI SGR inside URL", text: "see https://example.com/a\x1b[31mred"},
		{name: "NUL DEL C1 and invalid UTF-8", text: "see https://example.com/a\x00\x7f\x9b\xff\xfeb"},
		{name: "bidi override", text: "see https://example.com/\u202eevil"},
		{
			name:        "embedded credentials refused",
			text:        "see https://alice:s3cr3tpass@example.com/cb?access_token=tok123&oauth_token=tok456",
			forbidden:   []string{"s3cr3tpass", "tok123", "tok456"},
			wantNoLinks: true,
		},
		{
			name:        "query token param refused",
			text:        "see https://example.com/cb?refresh_token=ref123&client_secret=sec456",
			forbidden:   []string{"ref123", "sec456"},
			wantNoLinks: true,
		},
		{
			name:        "fragment access token refused",
			text:        "see https://example.com/cb#access_token=frag789&token_type=bearer",
			forbidden:   []string{"frag789"},
			wantNoLinks: true,
		},
	}

	opts := DefaultOptions(120)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, row := range Rows(goldenChat(tc.text), opts) {
				assertSafeRowHyperlinks(t, row, tc.forbidden, tc.wantNoLinks)
			}
		})
	}
}

func assertSafeRowHyperlinks(t *testing.T, row Row, forbidden []string, wantNoLinks bool) {
	t.Helper()
	plain := row.Plain()
	for _, styled := range []string{row.TerminalString(), row.TerminalStringWithBackground("#111018")} {
		spans, err := parseOSC8Spans(styled)
		if err != nil {
			t.Fatalf("parseOSC8Spans: %v", err)
		}
		if wantNoLinks && len(spans) != 0 {
			t.Errorf("expected no OSC 8 links, got %+v", spans)
		}
		for _, span := range spans {
			for _, bad := range forbidden {
				if strings.Contains(span.url, bad) {
					t.Errorf("OSC 8 URL %q contains forbidden %q", span.url, bad)
				}
			}
		}
		if strings.ContainsRune(styled, '\x07') {
			t.Errorf("rendered row contains BEL: %q", styled)
		}
		if got := ansi.Strip(styled); got != plain {
			t.Errorf("ansi.Strip = %q, Plain = %q", got, plain)
		}
		if got, want := ansi.StringWidth(styled), ansi.StringWidth(plain); got != want {
			t.Errorf("ansi.StringWidth = %d, Plain width = %d", got, want)
		}
	}
}

func TestHyperlinksDirectFragmentLinkSanitised(t *testing.T) {
	cases := []struct {
		name      string
		frag      Fragment
		wantLinks int
		forbidden []string
	}{
		{name: "ESC ST breakout stripped", frag: Fragment{Kind: FragmentText, Text: "click", Link: "https://example.com/a\x1b]8;;https://evil.example\x1b\\b"}, wantLinks: 1},
		{name: "BEL NUL DEL C1 invalid UTF-8 bidi stripped", frag: Fragment{Kind: FragmentText, Text: "click", Link: "https://example.com/a\x07\x00\x7f\x9b\xff\u202eb"}, wantLinks: 1},
		{name: "javascript rejected", frag: Fragment{Kind: FragmentText, Text: "click", Link: "javascript:alert(1)"}, wantLinks: 0},
		{name: "file rejected", frag: Fragment{Kind: FragmentText, Text: "click", Link: "file:///etc/passwd"}, wantLinks: 0},
		{name: "leading OSC sequence rejected", frag: Fragment{Kind: FragmentText, Text: "click", Link: "\x1b]8;;https://evil.example\x07"}, wantLinks: 0},
		{name: "space in URL rejected", frag: Fragment{Kind: FragmentText, Text: "click", Link: "https://example.com/has space"}, wantLinks: 0},
		{name: "userinfo credentials rejected", frag: Fragment{Kind: FragmentText, Text: "click", Link: "https://alice:secretpw@example.com/cb"}, wantLinks: 0},
		{name: "token query credentials rejected", frag: Fragment{Kind: FragmentText, Text: "click", Link: "https://example.com/cb?access_token=topsecret"}, wantLinks: 0},
		{name: "fragment token credentials rejected", frag: Fragment{Kind: FragmentText, Text: "click", Link: "https://example.com/cb#access_token=topsecret"}, wantLinks: 0},
		{name: "control-only text emits no empty OSC 8", frag: Fragment{Kind: FragmentText, Text: "\x1b\x07", Link: "https://example.com/ok"}, wantLinks: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := Row{Fragments: []Fragment{tc.frag}}
			for _, styled := range []string{row.TerminalString(), row.TerminalStringWithBackground("#111018")} {
				spans, err := parseOSC8Spans(styled)
				if err != nil {
					t.Fatalf("parseOSC8Spans: %v", err)
				}
				if len(spans) != tc.wantLinks {
					t.Fatalf("got %d OSC 8 spans (%+v), want %d\nstyled: %q", len(spans), spans, tc.wantLinks, styled)
				}
				for _, span := range spans {
					for _, bad := range tc.forbidden {
						if strings.Contains(span.url, bad) {
							t.Errorf("OSC 8 URL %q leaked %q", span.url, bad)
						}
					}
				}
				if strings.ContainsRune(styled, '\x07') {
					t.Errorf("rendered row contains BEL: %q", styled)
				}
			}
		})
	}
}

func TestWriteFragmentMatchesRenderFragmentWithLink(t *testing.T) {
	styles := []FragmentStyle{
		{},
		{Foreground: "#f2ede4", Background: "#16121e"},
		{Foreground: "#f2ede4", Bold: true, Italic: true},
		{Foreground: "#f2ede4", Strikethrough: true},
		{Foreground: "#fff"},
	}
	links := []string{
		"https://example.com/docs",
		"javascript:alert(1)",
		"https://example.com/a\x1b]8;;evil\x07b",
	}
	for _, style := range styles {
		for _, link := range links {
			for _, text := range []string{"https://example.com/docs", "", "two\nlines"} {
				frag := Fragment{Kind: FragmentText, Text: text, Style: style, Link: link}
				var b strings.Builder
				writeFragment(&b, frag)
				if got, want := b.String(), renderFragment(frag); got != want {
					t.Fatalf("writeFragment(%+v) =\n%q\nrenderFragment =\n%q", frag, got, want)
				}
			}
		}
	}
}

type wrappedURLSpec struct {
	layout    display.LayoutMode
	width     int
	targetURL string
}

// TestWrappedURLGolden pins OSC 8 hyperlink wrapping across lines: a long URL
// wrapped over multiple rows must close OSC 8 before each line break and
// reopen it on the next row (outside continuation indent padding). Regenerate
// with:
//
//	go test ./internal/render -run TestWrappedURLGolden -update
func TestWrappedURLGolden(t *testing.T) {
	const targetURL = "https://example.com/docs/terminal/hyperlinks/osc8-wrapping?mode=strict#line-breaks"
	msg := goldenChat("see " + targetURL + " after")

	cases := []wrappedURLSpec{
		{display.LayoutInline, 32, targetURL},
		{display.LayoutGrouped, 32, targetURL},
		{display.LayoutCompact, 24, targetURL},
	}

	var out strings.Builder
	for _, spec := range cases {
		opts := goldenOptions(spec.layout, spec.width, goldenFixture{msg: msg})
		rows := Rows(msg, opts)
		fmt.Fprintf(&out, "=== %s w=%d\n", spec.layout, spec.width)
		recordWrappedURLRows(t, &out, spec, rows)
	}

	goldentest.Assert(t, wrappedURLGoldenPath, out.String())
}

func recordWrappedURLRows(t *testing.T, out *strings.Builder, spec wrappedURLSpec, rows []Row) {
	t.Helper()
	var joinedVisible strings.Builder
	linkedRows := 0
	for i, row := range rows {
		styled := row.TerminalString()
		spans, err := parseOSC8Spans(styled)
		if err != nil {
			t.Fatalf("%s row %d: %v", spec.layout, i, err)
		}
		bgSpans, err := parseOSC8Spans(row.TerminalStringWithBackground("#111018"))
		if err != nil {
			t.Fatalf("%s row %d (withBg): %v", spec.layout, i, err)
		}
		if len(spans) != len(bgSpans) {
			t.Fatalf("%s row %d: TerminalString spans %d != TerminalStringWithBackground spans %d", spec.layout, i, len(spans), len(bgSpans))
		}
		if got := row.Width(); got > spec.width {
			t.Fatalf("%s row %d width %d > %d", spec.layout, i, got, spec.width)
		}
		if got, want := ansi.StringWidth(styled), row.Width(); got != want {
			t.Fatalf("%s row %d ansi.StringWidth %d != Row.Width %d", spec.layout, i, got, want)
		}
		if got, want := ansi.Strip(styled), row.Plain(); got != want {
			t.Fatalf("%s row %d ansi.Strip %q != Plain %q", spec.layout, i, got, want)
		}
		if len(spans) > 0 {
			linkedRows++
			for _, span := range spans {
				if span.url != spec.targetURL {
					t.Errorf("%s row %d span url = %q, want %q", spec.layout, i, span.url, spec.targetURL)
				}
				if strings.HasPrefix(span.visible, " ") {
					t.Errorf("%s row %d OSC 8 leaked into leading indent: %q", spec.layout, i, span.visible)
				}
				joinedVisible.WriteString(span.visible)
			}
		}
		fmt.Fprintf(out, "row %d plain=%q\n", i, row.Plain())
		fmt.Fprintf(out, "  term=%q\n", styled)
	}
	if linkedRows < 3 {
		t.Fatalf("%s: wrapped URL spanned %d rows, want at least 3", spec.layout, linkedRows)
	}
	if got := joinedVisible.String(); got != spec.targetURL {
		t.Fatalf("%s: joined linked visible text = %q, want %q", spec.layout, got, spec.targetURL)
	}
}
