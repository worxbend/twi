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
	// Canvas is the app's deepest background, behind every pane. It is
	// Background darkened by canvasDarken, unless that would put body text
	// under 4.5:1, in which case it stops closer to the page.
	Canvas string
	// Surface is the standard panel fill (the palette's own Surface).
	Surface string
	// SurfaceHi is the raised fill for overlays, selected rows, and chips:
	// visibly above Surface without introducing a new hue.
	SurfaceHi string
	// Track is the resting fill for meter troughs and quiet chrome strips
	// (tab bar, status line), sitting between Canvas and Surface.
	Track string

	// Text is body copy: the palette foreground when that already clears
	// 4.5:1 on the canvas, the background, and the surface, otherwise a
	// walk toward black or white. Muted roles live on mutedColors so Tokens
	// stays within the field budget.
	Text string
	mutedColors
	// Faint is decoration only: separators and track glyphs. It clears the
	// non-text 3:1 bar on Surface. Status-line text uses HintText.
	Faint string

	// Accent is the palette accent; AccentSoft is that accent washed into
	// Surface for selection rows and soft chips; OnAccent is guaranteed-
	// readable text on Accent itself.
	Accent     string
	AccentSoft string
	OnAccent   string

	// Border is the frame ink: the palette border, walked toward the
	// foreground until it clears frameContrast on Canvas. BorderSoft is the
	// palette border dimmed toward the background for quiet dividers.
	Border     string
	BorderSoft string

	// Semantic state colors and their readable on-color partners live on
	// statusColors so Tokens stays within the field budget. Info mirrors
	// Accent by design (see KindInfo). Success and Warning stay the raw hues;
	// message text uses messageColors.
	statusColors

	// Selection is the background an active/highlighted row in a list gets:
	// present and themed, but never louder than the content it sits behind.
	// Its foreground is SelectionText.
	Selection string
}

// statusColors is the semantic state hues and their readable on-color partners
// for solid badges. Embedded on Tokens so the promoted fields stay identical
// while keeping Tokens inside the field budget.
type statusColors struct {
	Success   string
	Warning   string
	Error     string
	Info      string
	OnSuccess string
	OnWarning string
	OnError   string
	OnInfo    string
}

// mutedColors is the raw muted role, the contrast-corrected text roles, and
// the message chip colors. HintText shares MutedText's backgrounds and floor,
// and keeps its own name so status copy is not drawn with the decoration
// color. AccentText and ErrorText are the same floor on the page; the solid
// accent and error fills stay the raw hues. SelectionText is the foreground
// of a selected row. These roles share this embed so Tokens stays inside the
// field budget.
type mutedColors struct {
	Muted         string
	MutedText     string
	HintText      string
	AccentText    string
	ErrorText     string
	SelectionText string
	messageColors
}

// messageColors is the emote wash plus the message text that has to clear
// 4.5:1. EmoteChip is Mix(Surface, Accent, chipBlend). EmoteOnChip walks
// Success toward the foreground until it clears on EmoteChip. SuccessText and
// WarningText clear on Background and Surface. The wash is not that check.
// Success and Warning themselves stay the raw hues, for solid badges. Emoji
// get no chip: they draw in body text.
type messageColors struct {
	EmoteChip   string
	EmoteOnChip string
	SuccessText string
	WarningText string
}

// For derives the full token set from a palette.
func For(p Palette) Tokens {
	canvas := canvasColor(p.Background, p.Foreground)
	emoteChip := Mix(p.Surface, p.Accent, chipBlend)
	page := []string{p.Background, p.Surface}
	accentWash := Mix(p.Surface, p.Accent, 0.25)
	onAccent := ContrastCorrectedForeground(p.Foreground, p.Accent, p.Background)
	return Tokens{
		Canvas:    canvas,
		Surface:   p.Surface,
		SurfaceHi: Mix(p.Surface, p.Foreground, 0.07),
		Track:     Mix(canvas, p.Surface, 0.55),

		Text:          bodyText(p, canvas),
		Muted:         p.Muted,
		MutedText:     mutedTextColor(p),
		HintText:      hintTextColor(p),
		AccentText:    contrastText(p.Accent, p.Foreground, page),
		ErrorText:     contrastText(p.Error, p.Foreground, page),
		SelectionText: selectionTextColor(p.Foreground, accentWash),
		EmoteChip:     emoteChip,
		EmoteOnChip:   contrastText(p.Success, p.Foreground, []string{emoteChip}),
		SuccessText:   contrastText(p.Success, p.Foreground, page),
		WarningText:   contrastText(p.Warning, p.Foreground, page),
		Faint:         faintColor(p),

		Accent:     p.Accent,
		AccentSoft: accentWash,
		OnAccent:   onAccent,

		Border:     frameColor(p, canvas),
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

// mutedTextColor is timestamp, deleted, reply, and author-meta text.
func mutedTextColor(p Palette) string {
	return contrastText(p.Muted, p.Foreground, []string{p.Background, p.Surface})
}

// hintTextColor is status-line text: readableTint(Muted, Foreground,
// {Surface, Background}, 4.5). Solarized Dark's foreground is only 4.11:1
// on its surface, so that tint still misses; the walk then continues the
// same way MutedText does.
func hintTextColor(p Palette) string {
	backgrounds := []string{p.Surface, p.Background}
	tinted := readableTint(p.Muted, p.Foreground, backgrounds, minimumTextContrast)
	if hexClears(tinted, backgrounds, minimumTextContrast) {
		return tinted
	}
	return mutedTextColor(p)
}

// faintColor is separators and track glyphs. It starts at Muted mixed toward
// the background, then walks toward the foreground until it clears the
// non-text bar on Surface.
func faintColor(p Palette) string {
	return readableTint(Mix(p.Muted, p.Background, 0.45), p.Foreground, []string{p.Surface}, nonTextContrast)
}

// frameContrast is the least contrast a pane or composer frame keeps on the
// canvas it is drawn on. It is modest, so a frame stays quiet, and just
// under the quietest dark preset frame (Synthwave '84, about 1.22:1), so only
// a border that sits on top of the darkened canvas moves.
const frameContrast = 1.2

// frameColor is the palette border when it clears frameContrast on canvas,
// unchanged. Otherwise it walks toward the foreground until it does: a light
// scheme's border is close to its page, and darkening the page into the
// canvas can land the canvas right on the border. An unparseable border or
// canvas degrades to the palette border, as readableTint does.
func frameColor(p Palette, canvas string) string {
	if Contrast(p.Border, canvas) >= frameContrast {
		return p.Border
	}
	return readableTint(p.Border, p.Foreground, []string{canvas}, frameContrast)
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

// selectionTextColor is readableTint(Foreground, black or white, whichever
// contrasts more, {Selection}, 4.5). An unparseable foreground stays put.
func selectionTextColor(foreground, selection string) string {
	return readableTint(foreground, contrastPole([]string{selection}), []string{selection}, minimumTextContrast)
}

// softBadgeBlend is how far a quiet badge leaves Surface toward its hue.
const softBadgeBlend = 0.18

// chipBlend is how far an emote chip leaves Surface toward the accent. The
// wash stays small so the chip reads as a raised surface. Text contrast is
// EmoteOnChip, not the wash.
const chipBlend = 0.22

// canvasDarken is how far Canvas sits below Background.
const canvasDarken = 0.14

// canvasColor is Background darkened by canvasDarken. On a light page that
// darkening pulls the canvas toward dark body text, so the result walks back
// toward the page, in tenths, until the foreground clears 4.5:1. A foreground
// that already misses the page itself keeps the darkened canvas: that miss
// belongs to the foreground. An unparseable background is returned unchanged.
func canvasColor(background, foreground string) string {
	darkened := Darken(background, canvasDarken)
	if Contrast(foreground, darkened) >= minimumTextContrast {
		return darkened
	}
	if Contrast(foreground, background) < minimumTextContrast {
		return darkened
	}
	const tenths = 10
	for step := 1; step <= tenths; step++ {
		eased := Mix(darkened, background, float64(step)/tenths)
		if Contrast(foreground, eased) >= minimumTextContrast {
			return eased
		}
	}
	return background
}

// bodyText is the palette foreground when it already clears 4.5:1 on the
// canvas, the background, and the surface. Otherwise it walks toward black
// or white, whichever contrasts more. A foreground that already clears is
// returned unchanged, so a passing preset keeps its exact color.
func bodyText(p Palette, canvas string) string {
	against := []string{canvas, p.Background, p.Surface}
	if hexClears(p.Foreground, against, minimumTextContrast) {
		return p.Foreground
	}
	return contrastText(p.Foreground, contrastPole(against), against)
}

// KindText is the Kind's hue walked until it clears 4.5:1 on the page.
// Badge glyphs and status text use it. Solid badges keep Color, the raw hue.
func (t Tokens) KindText(kind Kind) string {
	switch kind {
	case KindAccent, KindInfo:
		return t.AccentText
	case KindSuccess:
		return t.SuccessText
	case KindWarning:
		return t.WarningText
	case KindError:
		return t.ErrorText
	default:
		return t.MutedText
	}
}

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
