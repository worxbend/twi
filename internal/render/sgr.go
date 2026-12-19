package render

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// writeFragment writes fragment as renderFragment draws it. A fragment the
// shape of nearly every chat fragment, one line in #rrggbb colors without
// strikethrough, has its SGR sequence written straight into b: byte for
// byte what lipgloss.Style.Render writes for it, but without building a
// Style or running its block layout, which was most of the time a repainted
// row took (TestWriteFragmentMatchesLipgloss). Any other fragment is drawn
// by renderFragment.
func writeFragment(b *strings.Builder, fragment Fragment) {
	text := fragmentFallbackText(fragment)
	var buf [48]byte
	sgr, ok := appendSGR(buf[:0], fragment.Style)
	if !ok || strings.ContainsAny(text, "\n\r\t") {
		b.WriteString(renderFragment(fragment))
		return
	}
	link := ""
	if fragment.Link != "" && text != "" {
		link = sanitizeHyperlinkURL(fragment.Link)
	}
	if link != "" {
		b.WriteString(osc8OpenPrefix)
		b.WriteString(link)
		b.WriteString(osc8ST)
	}
	if len(sgr) == 0 {
		b.WriteString(text)
	} else {
		b.Write(sgr)
		b.WriteString(text)
		b.WriteString(ansi.ResetStyle)
	}
	if link != "" {
		b.WriteString(osc8Close)
	}
}

// appendSGR appends the SGR sequence lipgloss opens a one-line span in style
// with, its parameters in lipgloss's order: bold, italic, foreground,
// background. A style with none of them appends nothing. ok is false for
// strikethrough, which lipgloss draws space by space, and for a color that
// is not #rrggbb.
func appendSGR(b []byte, style FragmentStyle) (_ []byte, ok bool) {
	if style.Strikethrough {
		return b, false
	}
	open := len(b)
	b = append(b, "\x1b["...)
	params := len(b)
	if style.Bold {
		b = append(b, "1;"...)
	}
	if style.Italic {
		b = append(b, "3;"...)
	}
	if b, ok = appendRGB(b, "38;2;", style.Foreground); !ok {
		return b[:open], false
	}
	if b, ok = appendRGB(b, "48;2;", style.Background); !ok {
		return b[:open], false
	}
	if len(b) == params {
		return b[:open], true
	}
	b[len(b)-1] = 'm'
	return b, true
}

// appendRGB appends color as the 24-bit SGR parameter prefix starts,
// "prefix r;g;b;", or nothing for no color. ok is false for a color that is
// not #rrggbb.
func appendRGB(b []byte, prefix, color string) (_ []byte, ok bool) {
	if color == "" {
		return b, true
	}
	if len(color) != len("#rrggbb") || color[0] != '#' {
		return b, false
	}
	b = append(b, prefix...)
	for i := 1; i < len(color); i += 2 {
		hi, hiOK := hexValue(color[i])
		lo, loOK := hexValue(color[i+1])
		if !hiOK || !loOK {
			return b, false
		}
		b = append(strconv.AppendUint(b, uint64(hi<<4|lo), 10), ';')
	}
	return b, true
}

// hexValue is the value of one hexadecimal digit, either case.
func hexValue(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}
