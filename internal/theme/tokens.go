package theme

// tokens.go derives the semantic design-token layer every component styles
// itself from. A Palette is the user's nine raw colors; Tokens is the larger,
// opinionated vocabulary the UI actually speaks -- raised surfaces, tracks,
// faint separators, readable on-color pairs -- computed from those nine so
// all of the built-in presets (and any custom theme) restyle every component
// at once instead of each widget naming palette fields directly.
//
// Every derivation goes through the palette package's own color math (Darken,
// Mix, ContrastCorrectedForeground), which all share the same failure rule:
// an invalid hex value degrades the decoration, never the UI. Custom themes
// with blank or malformed entries therefore still render, just quieter.

// Kind names the semantic states a badge, chip, or status indicator can
// carry. Components ask for a Kind, never a raw color, so the meaning of a
// surface ("this failed", "this is live") survives a theme switch.
type Kind int

const (
	KindNeutral Kind = iota
	KindAccent
	KindSuccess
	KindWarning
	KindError
	// KindInfo is informational emphasis. It deliberately rides the accent
	// hue: a nine-color palette has no separate info slot, and accent is the
	// color every preset already reserves for "look here".
	KindInfo
)

// Tokens is the semantic vocabulary components style from. Nothing in the
// app package should name a Palette field for a layered or blended surface;
// it should ask for the matching token instead.
type Tokens struct {
	// Canvas is the app's deepest background, behind every pane.
	Canvas string
	// Surface is the standard panel fill (the palette's own Surface).
	Surface string
	// SurfaceHi is the raised fill for overlays, selected rows, and chips:
	// visibly above Surface without introducing a new hue.
	SurfaceHi string
	// Track is the resting fill for meter troughs and quiet chrome strips
	// (tab bar, status line), sitting between Canvas and Surface.
	Track string

	// Text is the palette foreground. Muted roles live on mutedColors so
	// Tokens stays within the field budget: Muted is the raw decoration
	// color, and MutedText keeps timestamp, deleted, reply, and author-meta
	// text at 4.5:1 on Background and Surface.
	Text string
	mutedColors
	// Faint is the tertiary role: separators, track glyphs, hint text that
	// should recede further than Muted.
	Faint string

	// Accent is the palette accent; AccentSoft is that accent washed into
	// Surface for selection rows and soft chips; OnAccent is guaranteed-
	// readable text on Accent itself.
	Accent     string
	AccentSoft string
	OnAccent   string

	// Border is the palette border; BorderSoft is it dimmed toward the
	// background for quiet frames and dividers.
	Border     string
	BorderSoft string

	// Semantic state colors and their readable on-color partners for solid
	// badges. Info mirrors Accent by design (see KindInfo). Success and
	// Warning stay the raw hues; message text uses messageColors.
	Success   string
	Warning   string
	Error     string
	Info      string
	OnSuccess string
	OnWarning string
	OnError   string
	OnInfo    string

	// Selection is the background an active/highlighted row in a list gets:
	// present and themed, but never louder than the content it sits behind.
	// Its foreground is SelectionText.
	Selection string
}

// mutedColors is the raw muted role, the contrast-corrected muted text, and
// the message chip colors. SelectionText is the foreground of a selected row.
// The chips and that role share this embed so Tokens stays inside the field
// budget.
type mutedColors struct {
	Muted         string
	MutedText     string
	SelectionText string
	messageColors
}

// messageColors is emote and emoji washes plus the message text that has to
// clear 4.5:1. EmoteChip is Mix(Surface, Accent, chipBlend). EmojiChip is the
// same blend toward Warning, so the two chips stay distinct. EmoteOnChip walks
// Success toward the foreground until it clears on EmoteChip. SuccessText and
// WarningText clear on Background and Surface. The wash is not that check.
type messageColors struct {
	EmoteChip   string
	EmoteOnChip string
	EmojiChip   string
	SuccessText string
	WarningText string
}

// For derives the full token set from a palette.
func For(p Palette) Tokens {
	canvas := Darken(p.Background, canvasDarken)
	emoteChip := Mix(p.Surface, p.Accent, chipBlend)
	page := []string{p.Background, p.Surface}
	accentWash := Mix(p.Surface, p.Accent, 0.25)
	onAccent := ContrastCorrectedForeground(p.Foreground, p.Accent, p.Background)
	return Tokens{
		Canvas:    canvas,
		Surface:   p.Surface,
		SurfaceHi: Mix(p.Surface, p.Foreground, 0.07),
		Track:     Mix(canvas, p.Surface, 0.55),

		Text: p.Foreground,
		mutedColors: mutedColors{
			Muted:         p.Muted,
			MutedText:     mutedTextColor(p),
			SelectionText: selectionTextColor(p.Foreground, accentWash),
			messageColors: messageColors{
				EmoteChip:   emoteChip,
				EmoteOnChip: contrastText(p.Success, p.Foreground, []string{emoteChip}),
				EmojiChip:   Mix(p.Surface, p.Warning, chipBlend),
				SuccessText: contrastText(p.Success, p.Foreground, page),
				WarningText: contrastText(p.Warning, p.Foreground, page),
			},
		},
		Faint: Mix(p.Muted, p.Background, 0.45),

		Accent:     p.Accent,
		AccentSoft: accentWash,
		OnAccent:   onAccent,

		Border:     p.Border,
		BorderSoft: Mix(p.Border, p.Background, 0.40),

		Success:   p.Success,
		Warning:   p.Warning,
		Error:     p.Error,
		Info:      p.Accent,
		OnSuccess: ContrastCorrectedForeground(p.Foreground, p.Success, p.Background),
		OnWarning: ContrastCorrectedForeground(p.Foreground, p.Warning, p.Background),
		OnError:   ContrastCorrectedForeground(p.Foreground, p.Error, p.Background),
		OnInfo:    onAccent,

		Selection: accentWash,
	}
}

// selectionTextColor is readableTint(Foreground, black or white, whichever
// contrasts more, {Selection}, 4.5). An unparseable foreground stays put.
func selectionTextColor(foreground, selection string) string {
	return readableTint(foreground, contrastPole([]string{selection}), []string{selection}, minimumTextContrast)
}

// mutedTextColor is timestamp, deleted, reply, and author-meta text.
func mutedTextColor(p Palette) string {
	return contrastText(p.Muted, p.Foreground, []string{p.Background, p.Surface})
}

func hexClears(foreground string, backgrounds []string, floor float64) bool {
	for _, background := range backgrounds {
		if Contrast(foreground, background) < floor {
			return false
		}
	}
	return true
}

func worstContrast(foreground string, backgrounds []string) float64 {
	worst := Contrast(foreground, backgrounds[0])
	for _, background := range backgrounds[1:] {
		if ratio := Contrast(foreground, background); ratio < worst {
			worst = ratio
		}
	}
	return worst
}

// contrastText walks base toward foreground until it clears minimumTextContrast
// on every background. When the foreground itself misses, the walk continues
// toward black or white, whichever contrasts more. An unparseable foreground
// stays on the first result, the same degrade readableTint uses.
func contrastText(base, foreground string, backgrounds []string) string {
	tinted := readableTint(base, foreground, backgrounds, minimumTextContrast)
	if hexClears(tinted, backgrounds, minimumTextContrast) {
		return tinted
	}
	if _, ok := parseHexColor(foreground); !ok {
		return tinted
	}
	return readableTint(tinted, contrastPole(backgrounds), backgrounds, minimumTextContrast)
}

func contrastPole(backgrounds []string) string {
	if worstContrast("#000000", backgrounds) > worstContrast("#ffffff", backgrounds) {
		return "#000000"
	}
	return "#ffffff"
}

// softBadgeBlend is how far a quiet badge leaves Surface toward its hue.
const softBadgeBlend = 0.18

// chipBlend is how far an emote or emoji chip leaves Surface toward its hue.
// The wash stays small so the chip reads as a raised surface. Text contrast
// is EmoteOnChip, SuccessText, and WarningText, not the wash.
const chipBlend = 0.22

// canvasDarken is how far Canvas sits below Background.
const canvasDarken = 0.14

// Color returns the Kind's hue. KindNeutral and KindInfo resolve to Muted and
// Accent respectively, so a component can map every state through one call.
func (t Tokens) Color(kind Kind) string {
	switch kind {
	case KindAccent, KindInfo:
		return t.Accent
	case KindSuccess:
		return t.Success
	case KindWarning:
		return t.Warning
	case KindError:
		return t.Error
	default:
		return t.Muted
	}
}

// OnColor returns text guaranteed readable on the Kind's hue as a solid
// badge background.
func (t Tokens) OnColor(kind Kind) string {
	switch kind {
	case KindAccent, KindInfo:
		return t.OnAccent
	case KindSuccess:
		return t.OnSuccess
	case KindWarning:
		return t.OnWarning
	case KindError:
		return t.OnError
	default:
		// Neutral's solid fill is Muted, which is not a text background.
		return contrastText(t.Text, t.Text, []string{t.Muted})
	}
}

// SoftBadge returns the (foreground, background) pair for a quiet badge: the
// kind's hue, walked until it is readable, on a surface tinted with that hue.
// It is the resting state of a status indicator; the solid Color/OnColor pair
// is the emphatic one. The pair is derived on the call so a later edit to
// Text or Surface cannot leave a stale wash behind.
func (t Tokens) SoftBadge(kind Kind) (foreground, background string) {
	hue := t.Color(kind)
	background = Mix(t.Surface, hue, softBadgeBlend)
	return contrastText(hue, t.Text, []string{background}), background
}
