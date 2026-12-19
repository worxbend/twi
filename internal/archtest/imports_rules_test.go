package archtest

import "slices"

// Third-party roots the "Third-party allowed" cells of ADR 0011 name.
const (
	bubbletea = "charm.land/bubbletea/..."
	lipgloss  = "charm.land/lipgloss/..."
	xansi     = "github.com/charmbracelet/x/ansi"
	uax29     = "github.com/clipperhouse/uax29/v2/..."
	xurls     = "mvdan.cc/xurls/v2"
	xsys      = "golang.org/x/sys/..."
	xsync     = "golang.org/x/sync/..."
	xterm     = "golang.org/x/term"
)

var (
	uiLibs      = []string{"charm.land/...", "github.com/charmbracelet/..."}
	adapterLibs = []string{"modernc.org/...", "github.com/gempir/...", "github.com/coder/..."}
	// innerLayerDeny keeps UI toolkits and adapter libraries out of the
	// kernel and the application layer, directly or through an import.
	innerLayerDeny = slices.Concat(uiLibs, adapterLibs)

	application = []string{
		"internal/chatservice", "internal/livechat", "internal/capture", "internal/producer",
		"internal/credentials", "internal/runtimeauth", "internal/runtimeapp", "internal/broadcast",
		"internal/history", "internal/history/replay", "internal/automation/fromtwitch",
	}
	presentation = []string{
		"internal/app/...", "internal/render", "internal/reveal", "internal/animation", "internal/theme",
	}
	adapters = []string{
		"internal/twitch/irc", "internal/twitch/helix", "internal/twitch/eventsub",
		"internal/storage", "internal/history/sqlite",
	}
)

// productionRules encodes the "Allowed import edges" table of ADR 0011.
// Every package needs a row; an unlisted package fails. Each exact allow
// entry names an edge a governed package has (TestImportAllowlistsAreUsed),
// and allowThirdParty is the row's "Third-party allowed" cell.
var productionRules = []rule{
	{
		pkgs: []string{
			"internal/display", "internal/paths", "internal/automation", "internal/textsafe", "internal/emoji",
		},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L0 kernel: stdlib only, no internal imports; emoji's presentation table is " +
			"generated from pinned Unicode data",
	},
	{
		pkgs: []string{"internal/privatefs"}, allowThirdParty: []string{xsys},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L0 kernel: stdlib plus x/sys for file locks, no internal imports",
	},
	{
		pkgs: []string{"internal/termtext"}, allowThirdParty: []string{xansi},
		denyExternal: innerLayerDeny, transitive: true,
		allowExternal: []string{xansi},
		why: "ADR 0011 L0 kernel: termtext measures with x/ansi, the one width model it shares " +
			"with lipgloss and the frame checks; no other UI or adapter library, no internal imports",
	},
	{
		pkgs: []string{"internal/secret"}, allow: []string{"internal/textsafe"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L0 kernel: secret imports only textsafe, which strips terminal controls " +
			"before RedactDisplay redacts (T-183)",
	},
	{
		pkgs: []string{"internal/twitch"}, transitive: true,
		denyExternal: []string{"net", "net/http", "encoding/json/...", "os/exec", "database/sql", "github.com/gempir/..."},
		why: "ADR 0011 L1: render and app are written against this chat model; transport, wire " +
			"decoding and the twitch/irc|helix|eventsub adapters import it, never the reverse",
	},
	{
		pkgs: []string{"internal/auth"}, allow: []string{"internal/secret", "internal/textsafe", "internal/twitch/jsonbody"},
		why: "ADR 0011: auth holds identity values and the OAuth client; no application, UI or composition imports",
	},
	{
		pkgs: []string{"internal/chatservice"}, allow: []string{"internal/twitch", "internal/auth"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: the headless session runtime imports no UI, no adapters, and not livechat, capture or history",
	},
	{
		pkgs: []string{"internal/livechat"},
		allow: []string{
			"internal/twitch", "internal/auth", "internal/chatservice", "internal/history",
			"internal/automation", "internal/secret",
		},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: livechat feeds the TUI but never imports UI packages, history/sqlite or Twitch adapters; " +
			"it hands events to its Recorder port, which capture implements without being imported (T-097), " +
			"and logs through its own DebugLogger, not debuglog",
	},
	{
		pkgs: []string{"internal/livechat/livechattest"}, allow: []string{"internal/livechat", "internal/twitch"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011: the scripted livechat Source/Sender for app and cli tests; only tests import it",
	},
	{
		pkgs: []string{"internal/capture"},
		allow: []string{
			"internal/chatservice", "internal/history", "internal/automation",
			"internal/automation/fromtwitch", "internal/twitch",
		},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: capture turns chatservice events into history writes; no UI, cli or adapters",
	},
	{
		pkgs: []string{"internal/producer"}, allow: []string{"internal/twitch", "internal/auth", "internal/automation", "internal/textsafe"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: the send use case reaches token refresh and send quotas through ports, never UI or cli",
	},
	{
		pkgs: []string{"internal/credentials"},
		allow: []string{
			"internal/auth", "internal/secret", "internal/twitch", "internal/config",
		},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: credential use cases; config is a declared compromise (T-107)",
	},
	{
		pkgs:            []string{"internal/runtimeauth"},
		allow:           []string{"internal/auth", "internal/secret", "internal/twitch", "internal/privatefs", "internal/paths"},
		allowThirdParty: []string{xsync},
		denyExternal:    innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: token managers use auth types and privatefs locks under paths' state dir, never helix, jsonbody or sendquota",
	},
	{
		pkgs:            []string{"internal/runtimeapp"},
		allow:           []string{"internal/auth", "internal/secret", "internal/twitch", "internal/broadcast"},
		allowThirdParty: []string{xsync},
		denyExternal:    innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: the app-token manager keeps tokens in memory and uses auth types and broadcast's " +
			"moderated-channel port, never helix, jsonbody or sendquota",
	},
	{
		pkgs: []string{"internal/broadcast"}, denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: broadcast metadata types and ports import nothing internal; twitch/helix implements them",
	},
	{
		pkgs: []string{"internal/history"}, allow: []string{"internal/automation", "internal/twitch", "internal/privatefs"},
		denyExternal: slices.Concat(innerLayerDeny, []string{"database/sql"}), transitive: true,
		why: "ADR 0011 L2: the history root holds domain values, ports, policy and cursor files; SQL belongs in history/sqlite",
	},
	{
		pkgs: []string{"internal/history/replay"}, allow: []string{"internal/history"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: replay reads through history ports, never the SQLite adapter",
	},
	{
		pkgs: []string{"internal/history/historytest"}, allow: []string{"internal/history", "internal/automation"},
		denyExternal: uiLibs, transitive: true, why: "ADR 0011: the in-memory history store and reader contract; only tests import it",
	},
	{
		pkgs:         []string{"internal/automation/fromtwitch"},
		allow:        []string{"internal/automation", "internal/twitch"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: pure translation from the twitch model to the published record",
	},
	{
		pkgs:            []string{"internal/history/sqlite"},
		allow:           []string{"internal/history", "internal/automation", "internal/privatefs"},
		allowThirdParty: []string{"modernc.org/sqlite/...", xsys},
		why:             "ADR 0011 L3: the SQLite adapter implements history ports; no UI, cli or chatservice",
	},
	{
		pkgs:            []string{"internal/doctor"},
		allow:           []string{"internal/config", "internal/auth", "internal/paths", "internal/secret"},
		allowThirdParty: []string{xsys},
		denyExternal:    []string{"charm.land/..."}, transitive: true,
		why: "ADR 0011 L3: read-only diagnostics; validating settings must not link render, animation, theme or charm.land",
	},
	{
		pkgs: []string{"internal/twitch/irc"},
		allow: []string{
			"internal/twitch", "internal/auth", "internal/secret", "internal/textsafe",
			"internal/twitch/eventstream", "internal/sendquota",
		},
		allowThirdParty: []string{"github.com/gempir/go-twitch-irc/...", uax29},
		denyExternal:    []string{"net/http", "net/url"},
		why: "ADR 0011 L3 + NET-008: the IRC adapter speaks IRC only; " +
			"OAuth token refresh belongs to runtimeauth, never a second HTTP client here. " +
			"Wire-length truncation segments with uax29, the clusters x/ansi uses. " +
			"It logs through its own DebugLogger, not debuglog",
	},
	{
		pkgs: []string{"internal/twitch/eventsub"},
		allow: []string{
			"internal/twitch", "internal/auth", "internal/textsafe", "internal/twitch/eventstream", "internal/sendquota",
		},
		allowThirdParty: []string{"github.com/coder/websocket/..."},
		why: "ADR 0011 L3: Twitch adapters translate wire formats into the twitch model; " +
			"no UI, application, config, storage, history or cli",
	},
	{
		pkgs: []string{"internal/twitch/helix"},
		allow: []string{
			"internal/twitch", "internal/auth", "internal/secret", "internal/textsafe",
			"internal/twitch/jsonbody", "internal/broadcast",
		},
		why: "ADR 0011 L3: helix implements the broadcast ports and translates wire formats into the twitch " +
			"and broadcast models; no UI, other application packages, config, storage, history or cli",
	},
	{
		pkgs: []string{"internal/twitch/adaptertest"}, allow: []string{"internal/twitch", "internal/textsafe"},
		why: "ADR 0012: adapter escape-test support asserts display safety over the twitch model; " +
			"only adapter tests import it",
	},
	{
		pkgs: []string{"internal/twitch/eventstream"}, allow: []string{"internal/twitch"},
		why: "ADR 0011 L3: the shared event sink depends on the twitch model only",
	},
	{
		pkgs: []string{"internal/twitch/jsonbody"},
		why:  "ADR 0011 L3: bounded JSON decoding imports nothing internal",
	},
	{
		pkgs: []string{"internal/storage"}, allow: []string{"internal/auth", "internal/secret", "internal/privatefs", "internal/paths"},
		why: "ADR 0011 L3: the credential file store imports no UI or application packages",
	},
	{
		pkgs: []string{"internal/storage/storagetest"}, allow: []string{"internal/storage", "internal/auth", "internal/secret"},
		why: "ADR 0011: credential-store fakes and the store contract test; only tests import it (ARCH-021)",
	},
	{
		pkgs: []string{"internal/auth/authtest", "internal/twitch/twitchtest"}, allow: []string{"internal/auth", "internal/twitch"},
		why: "ADR 0011: auth and twitch test doubles over their package's types; only tests import them (ARCH-021)",
	},
	{
		pkgs: []string{"internal/goldentest"},
		why:  "ADR 0011: the golden-file assertion every package's tests share; stdlib only, and only tests import it (ARCH-021)",
	},
	{
		pkgs: []string{"internal/automation/schematest"}, allowThirdParty: []string{"github.com/google/jsonschema-go/..."},
		why: "ADR 0011: validates JSON records against docs/schemas with jsonschema-go; no internal imports, " +
			"so automation's own tests can use it, and only tests import it (ARCH-021)",
	},
	{
		pkgs: []string{"internal/broadcast/broadcasttest"}, allow: []string{"internal/broadcast"},
		why: "ADR 0011: broadcast port fakes for the Session tests; only tests import them",
	},
	{
		pkgs: []string{"internal/sendquota"}, allow: []string{"internal/twitch", "internal/privatefs", "internal/paths"},
		allowThirdParty: []string{xsys},
		why:             "ADR 0011 L3: cross-process send permits; no auth, UI or application packages",
	},
	{
		pkgs: []string{"internal/output"}, allow: []string{"internal/automation", "internal/textsafe"},
		why: "ADR 0011 L3: output encodes the published record only; the text format sanitises through textsafe",
	},
	{
		pkgs: []string{"internal/config"}, allow: []string{"internal/display", "internal/secret", "internal/auth", "internal/twitch", "internal/privatefs", "internal/paths"},
		why: "ADR 0011 L3: config parses files and env; it imports no UI packages, and twitch only for its L1 value kernel",
	},
	{
		pkgs: []string{"internal/debuglog"}, allow: []string{"internal/secret", "internal/privatefs"},
		why: "ADR 0011 L3: the debug logger redacts through secret, not the OAuth package",
	},
	{
		pkgs: []string{"internal/notify"}, allow: []string{"internal/termtext", "internal/secret"},
		why: "ADR 0011 L3: notifiers use termtext and secret (redaction) only; no UI or application packages",
	},
	{
		pkgs: []string{"internal/assets"}, allow: []string{"internal/twitch"}, allowThirdParty: []string{xsync},
		why: "ADR 0011 L3: emote metadata over the twitch model; no UI, application or cli",
	},
	{
		pkgs: []string{"internal/theme"},
		why:  "ADR 0011 L4: palettes and tokens; no app, render or cli",
	},
	{
		pkgs: []string{"internal/render"},
		allow: []string{
			"internal/twitch", "internal/theme", "internal/textsafe", "internal/secret", "internal/emoji",
			"internal/termtext", "internal/display",
		},
		allowThirdParty: []string{lipgloss, xansi, xurls},
		why: "ADR 0011 L4: render turns twitch messages into rows; it uses xurls for strict http/https " +
			"OSC 8 links and secret/textsafe to sanitise and redact link payloads; it never imports " +
			"animation, reveal, app, application services, adapters or cli",
	},
	{
		pkgs: []string{"internal/reveal"}, allow: []string{"internal/render", "internal/termtext", "internal/display"},
		denyExternal: []string{"charm.land/bubbletea/...", "github.com/rivo/uniseg"},
		why: "ADR 0011 L4: reveal sequencing has no app or Bubble Tea dependency, and segments " +
			"text through termtext rather than uniseg",
	},
	{
		pkgs: []string{"internal/animation"}, allow: []string{"internal/theme", "internal/termtext", "internal/display"},
		allowThirdParty: []string{lipgloss},
		denyExternal:    []string{bubbletea},
		why:             "ADR 0011 L4: animation is text effects only; no render, app or Bubble Tea",
	},
	{
		pkgs:         []string{"internal/app/timeline"},
		allow:        []string{"internal/twitch", "internal/broadcast", "internal/render", "internal/reveal"},
		denyExternal: []string{"charm.land/bubbletea/..."}, transitive: true,
		denyDirect: []string{"charm.land/lipgloss/..."},
		why: "ADR 0011 L4: the timeline rules are UI-free: no app, no Bubble Tea even through an " +
			"import, and no lipgloss of their own (styled rows come from render)",
	},
	{
		pkgs: []string{"internal/app"},
		allow: []string{
			"internal/termtext", "internal/textsafe", "internal/display", "internal/twitch",
			"internal/livechat", "internal/broadcast", "internal/render", "internal/reveal", "internal/animation",
			"internal/theme", "internal/config", "internal/assets",
			"internal/app/timeline", "internal/app/widget", "internal/app/chrome",
		},
		allowThirdParty: []string{bubbletea, lipgloss, xansi, xterm},
		denyExternal:    adapterLibs, transitive: true,
		why: "ADR 0011 L4: the TUI consumes livechat and broadcast ports and owns its DebugLogger; never cli, " +
			"debuglog, storage, history, output, SQLite or Twitch adapters, nor their libraries through any import",
	},
	{
		pkgs: []string{"internal/app/widget"},
		allow: []string{
			"internal/twitch", "internal/livechat", "internal/broadcast", "internal/render",
			"internal/theme", "internal/config", "internal/assets", "internal/notify", "internal/secret",
			"internal/termtext", "internal/textsafe", "internal/display", "internal/app/timeline",
		},
		allowThirdParty: []string{bubbletea, lipgloss, xansi},
		denyExternal:    adapterLibs, transitive: true,
		why: "ADR 0011 L4: widgets draw over livechat, broadcast and render; never app, animation, debuglog, " +
			"cli, storage, history, output, SQLite or Twitch adapters, nor their libraries through any import",
	},
	{
		pkgs: []string{"internal/app/chrome"},
		allow: []string{
			"internal/app/widget", "internal/livechat", "internal/theme", "internal/termtext", "internal/display",
		},
		allowThirdParty: []string{lipgloss, xansi},
		denyExternal:    adapterLibs, transitive: true,
		why: "ADR 0011 L4: the shell chrome (tab strip, status bar, pane frame titles, sidebar rows, " +
			"composer card, help bar, theme page and its preview card) draws from values the shell hands it; " +
			"never app, animation, debuglog, cli, storage, history, output, SQLite or Twitch adapters, nor " +
			"their libraries through any import",
	},
	{
		pkgs: []string{"internal/cli"},
		allow: []string{
			"internal/secret", "internal/textsafe", "internal/paths", "internal/automation",
			"internal/twitch", "internal/auth",
			"internal/chatservice", "internal/livechat", "internal/capture", "internal/producer",
			"internal/credentials", "internal/runtimeauth", "internal/history", "internal/history/replay",
			"internal/automation/fromtwitch",
			"internal/app", "internal/theme", "internal/config", "internal/output",
			"internal/debuglog", "internal/doctor", "internal/cli/parse", "internal/cli/account",
			"internal/cli/dataflags", "internal/cli/historycmd",
		},
		allowThirdParty: []string{xterm},
		denyExternal:    adapterLibs, transitive: true,
		why: "ADR 0011 L5: cli maps flags to application entry points and takes adapters from bootstrap " +
			"through cli.Dependencies (T-132), so no adapter library reaches it through any import; " +
			"cli never imports bootstrap",
	},
	{
		pkgs: []string{"internal/cli/parse"},
		allow: []string{
			"internal/config", "internal/twitch", "internal/debuglog", "internal/paths",
			"internal/secret", "internal/auth", "internal/theme",
		},
		why: "ADR 0011 L5: shared flag, config and exit-code helpers (T-132). theme supplies the " +
			"session-config color warnings. parse never imports cli or bootstrap",
	},
	{
		pkgs: []string{"internal/cli/dataflags"},
		allow: []string{
			"internal/cli/parse", "internal/automation", "internal/twitch", "internal/history", "internal/output",
		},
		why: "ADR 0011 L5: the flags, diagnostics, history exit codes and output streams consume, record, " +
			"produce and history share. dataflags never imports cli or bootstrap",
	},
	{
		pkgs: []string{"internal/cli/historycmd"},
		allow: []string{
			"internal/cli/parse", "internal/cli/dataflags", "internal/automation", "internal/history", "internal/output",
		},
		why: "ADR 0011 L5: history status, prune, upgrade, search, sessions and backup over the store openers cli hands them. " +
			"historycmd never imports cli, bootstrap or the SQLite adapter",
	},
	{
		pkgs: []string{"internal/cli/account"},
		allow: []string{
			"internal/cli/parse", "internal/config", "internal/auth", "internal/credentials",
			"internal/secret", "internal/debuglog", "internal/display", "internal/paths",
		},
		why: "ADR 0011 L5: login, logout, account and setup (T-132). No cli, bootstrap, theme or transport adapters",
	},
	{
		pkgs: []string{"internal/bootstrap"}, allow: []string{"internal/..."}, allowThirdParty: []string{"..."},
		why: "ADR 0011 L5: the composition root wires everything; nothing imports it except cmd/twi",
	},
	{
		pkgs: []string{"cmd/twi"}, allow: []string{"internal/cli", "internal/bootstrap"},
		why: "ADR 0011 L5: the entrypoint imports cli and bootstrap only",
	},
	{
		pkgs: []string{"internal/archtest"},
		why:  "archtest is test-only and imports nothing internal",
	},
}

// testFileRules keep test fixtures inside their layer (ARCH-028).
var testFileRules = []testRule{
	{
		pkgs: presentation,
		deny: slices.Concat(adapters, adapterLibs, []string{"internal/cli"}),
		why:  "ARCH-028: presentation tests build fixtures from the twitch model or fakes, not from adapters",
	},
	{
		pkgs: application,
		deny: slices.Concat(presentation, uiLibs, []string{"internal/cli"}),
		why:  "ADR 0011 L2: application tests run without UI packages",
	},
}
