package render

import (
	"fmt"
	"testing"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/termtext"
)

// TestHeaderCellsMatchDrawnHeader holds the arithmetic KeepsRowCount and
// Retime measure a grouped header with to the header groupedHeaderFragments
// draws, cell for cell, and authorMetaCells to the author meta it draws, for
// every grouped minuteCase: avatars, plain and text badges, logins beside
// names, and each age label at each width.
func TestHeaderCellsMatchDrawnHeader(t *testing.T) {
	checked := 0
	for _, c := range minuteCases() {
		if c.opts.layout() != display.LayoutGrouped {
			continue
		}
		opts := c.opts
		opts.Meta = c.meta
		opts.Meta.Now = minuteCaseNow.Add(c.step)
		opts = opts.normalized()
		key := authorKeyOf(&c.msg, &opts).time
		name := fmt.Sprintf("width=%d msg=%s meta=%+v", opts.Width, c.msg.ID, opts.Meta)
		if got, want := headerCells(&c.msg, &opts, key), fragmentsWidth(groupedHeaderFragments(c.msg, opts)); got != want {
			t.Fatalf("%s: headerCells = %d, drawn header %d cells", name, got, want)
		}
		if opts.RendersAuthorMeta() {
			if got, want := authorMetaCells(opts.Meta, key), termtext.Width(authorMetaText(opts.Meta)); got != want {
				t.Fatalf("%s: authorMetaCells = %d, drawn %q is %d cells", name, got, authorMetaText(opts.Meta), want)
			}
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no grouped minuteCase")
	}
}

// TestHeaderCellsOfMultilineNameNeverFit holds headerCells to the wrapper,
// which breaks a header at a line break in the name: no width fits it on
// one row, so Retime leaves it to Rows.
func TestHeaderCellsOfMultilineNameNeverFit(t *testing.T) {
	c := minuteCases()[0]
	c.msg.DisplayName = "two\nlines"
	opts := DefaultOptions(200)
	opts.Layout = display.LayoutGrouped
	opts = opts.normalized()
	key := authorKeyOf(&c.msg, &opts)
	if got := headerCells(&c.msg, &opts, key.time); got <= opts.Width {
		t.Fatalf("headerCells = %d for a two-line name, want more than the width %d", got, opts.Width)
	}
	if _, ok := Retime(Rows(c.msg, opts), c.msg, opts, key); ok {
		t.Fatal("Retime redrew a header whose name breaks the row")
	}
}
