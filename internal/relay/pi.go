package relay

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ericflo/eagent/internal/config"
)

// pi (pi-coding-agent). eagent picks the session id up front and passes it
// with --session-id, which also resumes it. pi's transcript cannot say for
// sure when a run is over (it retries, compacts and runs queued follow-ups
// after an answer that looks final), so eagent loads a small extension of
// its own (piExtension) that marks the exact end of every run in the
// transcript, keeps a status file saying which session file pi writes, and
// hands over messages held for the end of a turn.
//
// piAgent is parameterised so an agent built on pi (a wrapper binary, a
// different home) can reuse it: embed it, or register another value.
type piAgent struct {
	agentBase
	name, label, binary string
}

func init() { register(piAgent{name: "pi", label: "Pi", binary: "pi"}) }

func (a piAgent) Name() string        { return a.name }
func (a piAgent) Label() string       { return a.label }
func (a piAgent) DisplayName() string { return a.label }
func (a piAgent) Binary() string      { return a.binary }

func (piAgent) chooseID() string { return newUUID() }

func (a piAgent) newParser(spec Spec) parser { return &piParser{statusFile: spec.StatusFile} }

// The custom entries piExtension writes into pi's session file.
const (
	piSettledEntry = "eagent-settled" // a run is over: {aborted}
	piPromptEntry  = "eagent-prompt"  // pi waits on a dialog: {kind, title}
)

// piExtension is loaded into pi with -e. It reads the status file and the
// spool from EAGENT_PI_STATUS and EAGENT_PI_SPOOL. pi loads TypeScript
// through jiti; this is plain JavaScript with a few type annotations.
const piExtension = `// eagent's relay extension for pi. eagent writes this file when it starts pi
// for a relay and loads it with -e. It does four things:
//   - marks the end of every run in the session file (a custom entry named
//     eagent-settled), so eagent knows exactly when pi has finished,
//     retries, compaction and queued follow-ups included;
//   - keeps a small status file (EAGENT_PI_STATUS) saying which session file
//     pi writes, whether it is working, any dialog it is waiting on, and
//     whether thinking blocks started hidden;
//   - expands tool output in the relay terminal so relay_screen shows full
//     command output and diffs;
//   - hands over messages eagent held for the end of a turn: files in the
//     spool directory (EAGENT_PI_SPOOL), sent as the next user message.
import * as fs from "node:fs";
import * as path from "node:path";

// The extension's timers, in milliseconds. eagent's tests run a copy with
// exactly these lines scaled down.
const TICK_MS = 1000; // how often an idle pi is checked for a held message
const GIVE_BACK_MS = 5000; // a hand-over pi refused before its input hook waits again after this
const GIVE_BACK_SEEN_MS = 120000; // one that went through the hook, after this
const RETRY_MS = 5000; // the pause after a second refusal, doubling while pi refuses
const RETRY_MAX_MS = 60000; // the longest pause
const AFTER_ABORT_MS = 5000; // after an interrupted run, held messages wait this long

export default function (pi: any) {
	const statusFile = process.env.EAGENT_PI_STATUS || "";
	const spool = process.env.EAGENT_PI_SPOOL || "";
	const status: any = { state: "starting", aborted: false, prompt: "", compacting: false, hide_thinking: false, session_file: "", session_id: "", settled: 0, at: "" };
	let timer: any;
	let prompting = false;

	function save(change: any) {
		Object.assign(status, change, { at: new Date().toISOString() });
		if (!statusFile) return;
		try {
			fs.mkdirSync(path.dirname(statusFile), { recursive: true });
			const tmp = statusFile + "." + process.pid + ".tmp";
			fs.writeFileSync(tmp, JSON.stringify(status) + "\n");
			fs.renameSync(tmp, statusFile);
		} catch {}
	}

	// A hand-over pi has not taken yet. pi.sendUserMessage returns nothing
	// and a refusal (a prompt while pi compacts, no model) shows only as an
	// extension error, so the claimed files stay until pi has taken this
	// message into its conversation (accepted); if it stays idle instead,
	// they go back to wait.
	// seen: pi passed the hand-over to the input hook, which is the first
	// thing it does with a message it has not refused outright.
	// queued: the hook saw a run going, so pi queues it into that run.
	// others: prompts that went through the hook after it (typed ones):
	// a run starting then may be theirs.
	let handing: any = null;
	let tries = 0;
	let retryAt = 0;
	// abortedAt: when a run last settled interrupted. Escape (or pi quitting
	// or changing sessions) means stop: a held message waits a while, and a
	// message typed after the interrupt goes first, the held one at the end
	// of its run.
	let abortedAt = 0;

	// Files claimed by a pi that exited before taking them wait again.
	if (spool) {
		try {
			for (const name of fs.readdirSync(spool)) {
				if (!name.startsWith(".") && name.endsWith(".txt.taken")) {
					try {
						fs.renameSync(path.join(spool, name), path.join(spool, name.slice(0, -".taken".length)));
					} catch {}
				}
			}
		} catch {}
	}

	// take claims every waiting message (renaming it first, so no message
	// is handed over twice) and returns them joined, oldest first, with the
	// claimed files.
	function take(): { text: string; files: string[] } {
		const out = { text: "", files: [] as string[] };
		if (!spool) return out;
		let names: string[];
		try {
			names = fs.readdirSync(spool).filter((n) => n.endsWith(".txt") && !n.startsWith(".")).sort();
		} catch {
			return out;
		}
		const texts: string[] = [];
		for (const name of names) {
			const file = path.join(spool, name);
			const taken = file + ".taken";
			try {
				fs.renameSync(file, taken);
			} catch {
				continue;
			}
			out.files.push(taken);
			try {
				const text = fs.readFileSync(taken, "utf8").trim();
				if (text) texts.push(text);
			} catch {}
		}
		out.text = texts.join("\n\n");
		return out;
	}

	// handed: pi took the hand-over; its files are done with.
	function handed() {
		if (!handing) return;
		for (const file of handing.files) {
			try {
				fs.unlinkSync(file);
			} catch {}
		}
		handing = null;
		tries = 0;
	}

	// giveBack returns a refused hand-over to the spool. It goes again at
	// once, then after a pause that grows while pi keeps refusing.
	function giveBack() {
		if (!handing) return;
		for (const file of handing.files) {
			try {
				fs.renameSync(file, file.slice(0, -".taken".length));
			} catch {}
		}
		handing = null;
		tries++;
		retryAt = tries < 2 ? 0 : Date.now() + Math.min(RETRY_MAX_MS, RETRY_MS * 2 ** (tries - 2));
	}

	function deliver() {
		if (prompting || handing || Date.now() < retryAt) return;
		const { text, files } = take();
		if (!files.length) return;
		handing = { files, at: Date.now(), text, seen: false, queued: false, others: 0 };
		if (!text) {
			handed();
			return;
		}
		// followUp: should a run start meanwhile (a message typed just now),
		// pi queues this after it instead of throwing it away. When pi is
		// idle it starts a run with it, as a plain message does.
		pi.sendUserMessage(text, { deliverAs: "followUp" });
	}

	pi.on("session_start", (_event: any, ctx: any) => {
		try {
			if (ctx && ctx.ui && typeof ctx.ui.setToolsExpanded === "function") {
				ctx.ui.setToolsExpanded(true);
			}
		} catch {}
		let hideThinking = false;
		try {
			if (typeof pi.getSettings === "function") {
				const settings = pi.getSettings();
				hideThinking = !!(settings && settings.hideThinkingBlock);
			}
		} catch {}
		// session_entries: what the session already held when pi opened it
		// (a resumed conversation, the turns a fork keeps) is history to
		// eagent; everything after it is news, also a turn that finishes
		// before eagent notices the switch.
		let entries = -1;
		try {
			entries = ctx.sessionManager.getEntries().length;
		} catch {}
		save({ state: "idle", compacting: false, hide_thinking: hideThinking, session_file: ctx.sessionManager.getSessionFile() || "", session_id: ctx.sessionManager.getSessionId() || "", session_entries: entries });
		// A message held just as a run ended waits here until pi is idle.
		clearInterval(timer);
		timer = setInterval(() => {
			try {
				const idle = status.state === "idle" && ctx.isIdle() && !ctx.hasPendingMessages();
				// A message pi refused outright (it was compacting) never
				// reached the input hook: it goes back after 5 s. One that
				// did is being prepared for its run (other extensions'
				// hooks, a login check that may go to the network), and
				// pi reports idle all that time. Handing it over again
				// then would run it twice, so it is given much longer:
				// pi either starts the run or gives up on it (no model,
				// no key).
				const wait = handing && handing.seen ? GIVE_BACK_SEEN_MS : GIVE_BACK_MS;
				if (idle && handing && Date.now() - handing.at > wait) giveBack();
				if (idle && Date.now() - abortedAt >= AFTER_ABORT_MS) deliver();
			} catch {}
		}, TICK_MS);
		if (timer && timer.unref) timer.unref();
	});
	pi.on("session_shutdown", () => {
		clearInterval(timer);
	});
	// userText is a user message's text, as pi joins it.
	function userText(message: any): string {
		const c = message && message.content;
		if (typeof c === "string") return c;
		if (!Array.isArray(c)) return "";
		return c.filter((p: any) => p && p.type === "text").map((p: any) => p.text).join("\n");
	}

	pi.on("input", (event: any) => {
		// Returns nothing: the message goes on as it is.
		if (!handing || !event) return;
		if (event.source === "extension" && event.text === handing.text && !handing.seen) {
			handing.seen = true;
			handing.queued = event.streamingBehavior === "followUp";
		} else if (handing.seen) {
			handing.others++;
		}
	});
	// pi has taken the hand-over into its conversation when its user
	// message starts: the first message of a run it started, or a queued
	// one the run that was going delivers. That names this message, where
	// a run starting may be another prompt's.
	pi.on("message_start", (event: any) => {
		const m = event && event.message;
		if (!handing || !m || m.role !== "user") return;
		const text = userText(m);
		if (text === handing.text) handed();
	});
	pi.on("agent_start", () => {
		// A run that starts after pi passed the hand-over through the hook,
		// with no other prompt through it since, is the hand-over's run
		// (should a later extension's hook have changed its text, the
		// message no longer matches). A run started by anything else
		// leaves it waiting: pi refused it before the hook (compacting),
		// or after (no model, no key).
		if (handing && handing.seen && !handing.queued && handing.others === 0) handed();
		save({ state: "working", aborted: false });
	});
	pi.on("agent_settled", (event: any, ctx: any) => {
		const aborted = !!(event && event.aborted);
		// A run settles only once pi has delivered what was queued into
		// it, so a queued hand-over no longer pending went with it (under
		// another text, should a later hook have changed it). And an
		// interrupt puts the messages pi had queued back in its editor
		// before the run settles, a hand-over among them: it is the
		// person's now, as every message they queued is. Either way,
		// handing it over again would send it twice.
		// An interrupted run says nothing about a hand-over pi refused
		// after the hook (no model, no key): every interrupted run
		// settles aborted, whatever was queued. Only one that is in the
		// editor was put back there; one that is not stays to be retried.
		let pending = false;
		try {
			pending = !!(ctx && ctx.hasPendingMessages());
		} catch {}
		// The editor keeps line ends as "\n" and tabs as four spaces, so
		// the hand-over is looked for as the editor would hold it.
		const flat = (s: string) => s.replace(/\r\n/g, "\n").replace(/\r/g, "\n").replace(/\t/g, "    ");
		let inEditor = false;
		try {
			inEditor = !!(handing && aborted && ctx && ctx.ui && flat(String(ctx.ui.getEditorText())).includes(flat(handing.text)));
		} catch {}
		if (handing && handing.seen && !pending && (handing.queued || inEditor)) handed();
		try {
			pi.appendEntry("` + piSettledEntry + `", { aborted });
		} catch {}
		// No compaction runs after a run has settled (pi's own word).
		save({ state: "idle", aborted, compacting: false, settled: status.settled + 1 });
		abortedAt = aborted ? Date.now() : 0;
		if (!aborted) deliver();
	});
	// A compaction (pi's /compact, or one pi starts itself) runs no agent
	// run, and pi reports idle through it: it is at work all the same.
	// Every compaction that passes this hook ends in one of the two after
	// it, also one a later extension cancels. Nothing is returned: the
	// compaction goes on as it is.
	pi.on("session_before_compact", () => {
		save({ compacting: true });
	});
	pi.on("session_compact", () => {
		save({ compacting: false });
	});
	pi.on("session_compact_failed", () => {
		save({ compacting: false });
	});
	pi.on("ui_prompt_start", (event: any) => {
		prompting = true;
		const title = (event && (event.title || event.kind)) || "a dialog";
		try {
			pi.appendEntry("` + piPromptEntry + `", { kind: event && event.kind, title });
		} catch {}
		save({ prompt: title });
	});
	pi.on("ui_prompt_end", () => {
		prompting = false;
		save({ prompt: "" });
	});
}
`

// prepare sets up the extension, its status file and the spool, and keeps
// pi's update notice off the relay's screen.
func (piAgent) prepare(spec *Spec, stateDir string) error {
	spec.StatusFile = filepath.Join(stateDir, "pi-status.json")
	spec.Spool = filepath.Join(stateDir, "after_turn")
	spec.Hook = filepath.Join(stateDir, "eagent-relay.ts")
	spec.Files = map[string]string{spec.Hook: piExtension}
	spec.Env = append(spec.Env, "PI_SKIP_VERSION_CHECK=1", "EAGENT_PI_STATUS="+spec.StatusFile, "EAGENT_PI_SPOOL="+spec.Spool)
	return nil
}

// command is the same for a start and a resume: --session-id opens the
// session with that id in the directory, or creates it. --approve trusts
// project files for this run, so pi never stops on its trust prompt; pi
// has no permission prompts to skip.
func (a piAgent) command(p config.RelayProfile, innerID string, _ bool, hook string) []string {
	argv := []string{a.binary}
	if innerID != "" {
		argv = append(argv, "--session-id", innerID)
	}
	if p.Model != "" {
		argv = append(argv, "--model", p.Model)
	}
	if p.Effort != "" {
		argv = append(argv, "--thinking", p.Effort)
	}
	argv = append(argv, "--approve")
	if hook != "" {
		argv = append(argv, "-e", hook)
	}
	return append(argv, p.Args...)
}

// movesSessions: /new and /fork start another session, /resume opens one.
func (piAgent) movesSessions() {}

// afterTurn leaves the text in the spool; the extension sends it as the
// next message once pi has settled.
func (piAgent) afterTurn(s *Seat, id, text string) error {
	return spoolMessage(s.spec.Spool, id, text)
}

// Interrupt uses the default single Escape. Never Ctrl+C: pi only clears
// its editor on one and exits on two. Escape also puts any messages typed
// while pi worked (and not yet read) back into the editor; the seat's
// stuck-send check presses Enter on them, or they go with the next message.

// piFooter is the context use in pi's footer: "0.4%/1.0M (auto)", without
// "(auto)" when auto-compaction is off (then padding and the model, or the
// line's end), and "?" for the percentage after a compaction.
var piFooter = regexp.MustCompile(`(?m)(?:^|\s)(?:\d+(?:\.\d+)?%|\?)/\d+(?:\.\d+)?[kKmMgG]?(?: \(auto\)|  |[ \t]*$)`)

// ready matches pi's footer or the key hints at the top of a fresh screen.
// pi draws its footer all the time, working or showing its own selectors,
// so this is only the fallback for a pi whose status file says nothing
// (reportedReady).
func (piAgent) ready(screen string) bool {
	return piFooter.MatchString(screen) || strings.Contains(screen, "escape interrupt · ctrl+c/ctrl+d clear/exit")
}

// reportedWorking: the extension's status file says pi is in a turn, or
// compacting. pi reports its dialogs there too, so a working pi shows none.
func (piAgent) reportedWorking(s *Seat) bool {
	st, ok := readPiStatus(s.spec.StatusFile)
	return ok && (st.State == "working" || st.Compacting) && strings.TrimSpace(st.Prompt) == ""
}

// reportedReady is what the extension's status file says: idle with no
// dialog open is ready, working is not. Without a status file, or with a
// state it does not know, the screen decides.
func (piAgent) reportedReady(s *Seat) (ready, known bool) {
	st, ok := readPiStatus(s.spec.StatusFile)
	if !ok {
		return false, false
	}
	switch st.State {
	case "idle":
		return strings.TrimSpace(st.Prompt) == "" && !st.Compacting, true
	case "working":
		return false, true
	}
	return false, false
}

func (piAgent) dialogs() []dialog {
	return []dialog{
		// Only shown without --approve: trust the folder for this run only.
		{name: "pi-trust", match: []string{"Trust project folder?", "→ Trust", "Trust (this session only)"}, end: "enter select", under: 1, keys: []string{"Down", "Down", "Enter"}, what: "trusted the folder for this pi session"},
	}
}

func (a piAgent) upgradeCommand() []string { return []string{a.binary, "update", "--all"} }

// piHome is pi's agent directory.
func piHome() string {
	if h := os.Getenv("PI_CODING_AGENT_DIR"); h != "" {
		return ExpandHome(h)
	}
	return filepath.Join(home(), ".pi", "agent")
}

// piStatus is what the extension saves.
type piStatus struct {
	State       string `json:"state"`
	Aborted     bool   `json:"aborted"`
	Prompt      string `json:"prompt"`
	SessionFile string `json:"session_file"`
	SessionID   string `json:"session_id"`
	// SessionEntries is how many entries the session held when pi opened it
	// (its session_start): what came before is history, what comes after
	// is news. Absent from the status of an older extension.
	SessionEntries *int   `json:"session_entries,omitempty"`
	Settled        int    `json:"settled"`
	At             string `json:"at"`
	// Compacting: pi compacts its context (it says idle through that).
	// Absent from the status of an older extension.
	Compacting bool `json:"compacting"`
	// HideThinking: pi started with hideThinkingBlock enabled. Absent from
	// the status of an older extension.
	HideThinking bool `json:"hide_thinking,omitempty"`
}

func readPiStatus(file string) (piStatus, bool) {
	var st piStatus
	if file == "" {
		return st, false
	}
	raw, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(raw, &st) != nil {
		return st, false
	}
	return st, true
}

// piSessionDir is where pi keeps a directory's sessions:
// sessions/--<absolute path, / \ and : as ->--. pi does not resolve
// symlinks, so neither does this.
func piSessionDir(dir string) string {
	if d := os.Getenv("PI_CODING_AGENT_SESSION_DIR"); d != "" {
		return ExpandHome(d)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	safe := strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(strings.TrimLeft(abs, `/\`))
	return filepath.Join(piHome(), "sessions", "--"+safe+"--")
}

// locate trusts the extension's status file first: it names the session
// file pi writes now, also after /new or /resume. Without it, the file is
// found by id: <created>_<id>.jsonl in the directory's session folder. pi
// writes the file only once the first message exists, so this is "" until
// then.
func (piAgent) locate(spec Spec, _ time.Time, innerID string) (string, string) {
	if st, ok := readPiStatus(spec.StatusFile); ok && st.SessionFile != "" && st.SessionID != "" {
		if _, err := os.Stat(st.SessionFile); err == nil {
			return st.SessionFile, st.SessionID
		}
		return "", ""
	}
	if innerID == "" {
		return "", ""
	}
	name := "*_" + globEscape(innerID) + ".jsonl"
	for _, pattern := range []string{
		filepath.Join(globEscape(piSessionDir(spec.Dir)), name),
		filepath.Join(globEscape(filepath.Join(piHome(), "sessions")), "*", name),
	} {
		if matches, _ := filepath.Glob(pattern); len(matches) > 0 {
			sort.Strings(matches)
			return matches[len(matches)-1], innerID
		}
	}
	return "", ""
}

func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(s)
}

// poll follows pi to another session of its own (/new, /resume, /fork, an
// extension's ctx.newSession): the status file then names a session the
// seat does not follow. pi may have written a whole turn there already;
// startEntries says where the new session's news begins.
//
// A held message the extension handed into a run that was then interrupted
// is back in pi's editor, its file removed: nothing will hand it over, so
// it is lost once its turn is over (leftOvers, which takes nothing).
func (piAgent) poll(s *Seat, now time.Time) {
	s.leftOvers(now, false)
	st, ok := readPiStatus(s.spec.StatusFile)
	if !ok {
		return
	}
	showPiThinking(s, st)
	if st.SessionID == "" {
		return
	}
	switch inner := s.innerID(); {
	case inner == st.SessionID:
		s.onSession(now)
	case inner != "":
		s.follow(st.SessionID, st.State == "idle" && strings.TrimSpace(st.Prompt) == "")
	}
}

// showPiThinking presses pi's thinking-toggle key once on a fresh launch when
// the extension reported hideThinkingBlock was enabled, so thinking blocks
// appear in the relay terminal and relay_screen. Never runs on a reattach,
// since pi-status.json reflects session_start rather than later manual toggles.
func showPiThinking(s *Seat, st piStatus) {
	if st.State == "" || st.State == "starting" || st.Compacting || strings.TrimSpace(st.Prompt) != "" {
		return
	}
	s.mu.Lock()
	skip := s.attached || s.thinkingShown || s.closed
	if !skip && !st.HideThinking {
		s.thinkingShown = true
		skip = true
	}
	s.mu.Unlock()
	if skip {
		return
	}
	key := piThinkingToggleKey()
	s.typing.Lock()
	defer s.typing.Unlock()
	s.mu.Lock()
	if s.attached || s.thinkingShown || s.closed {
		s.mu.Unlock()
		return
	}
	s.thinkingShown = true
	s.mu.Unlock()
	if key != "" {
		_ = s.host.Keys(s.target, key)
	}
}

// piThinkingToggleKey is the tmux key name bound to pi's app.thinking.toggle
// action in keybindings.json (or the legacy toggleThinking name), defaulting
// to "C-t" (ctrl+t). Returns "" when explicitly unbound or bound only to
// chords tmux cannot spell.
func piThinkingToggleKey() string {
	raw, err := os.ReadFile(filepath.Join(piHome(), "keybindings.json"))
	if err != nil {
		return "C-t"
	}
	raw = []byte(strings.TrimPrefix(string(raw), "\xef\xbb\xbf"))
	var cfg map[string]json.RawMessage
	if json.Unmarshal(raw, &cfg) != nil {
		return "C-t"
	}
	for _, name := range []string{"app.thinking.toggle", "toggleThinking"} {
		binding, ok := cfg[name]
		if !ok {
			continue
		}
		var single string
		if json.Unmarshal(binding, &single) == nil {
			if keys, ok := keyOf(strings.TrimSpace(single)); ok && len(keys) == 1 {
				return keys[0]
			}
			return ""
		}
		var list []string
		if json.Unmarshal(binding, &list) == nil {
			for _, k := range list {
				if keys, ok := keyOf(strings.TrimSpace(k)); ok && len(keys) == 1 {
					return keys[0]
				}
			}
			return ""
		}
	}
	return "C-t"
}

// startEntries is how many entries the session file at path held when pi
// opened it, as the extension recorded at session_start: those are its
// history (a resumed conversation, the turns a fork keeps). An older
// extension does not record it; then the seat goes by time.
func (piAgent) startEntries(spec Spec, path string) (int, bool) {
	st, ok := readPiStatus(spec.StatusFile)
	if !ok || st.SessionEntries == nil || st.SessionFile != path || *st.SessionEntries < 0 {
		return 0, false
	}
	return *st.SessionEntries, true
}

// reportedDialog is the dialog the extension says pi waits on (its
// ui_prompt_start, cleared at ui_prompt_end): the seat shows the relay
// blocked on it until it ends.
func (piAgent) reportedDialog(s *Seat) string {
	st, ok := readPiStatus(s.spec.StatusFile)
	if !ok {
		return ""
	}
	return strings.TrimSpace(st.Prompt)
}

// ---- choices ------------------------------------------------------------------

// piEfforts are pi's thinking levels (--thinking), clamped by pi to what
// the model supports.
var piEfforts = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

func (piAgent) efforts() []string { return slices.Clone(piEfforts) }

// plainModelIDs: pi's models are provider/model ids with no other label.
func (piAgent) plainModelIDs() {}

// defaults are settings.json's defaultProvider/defaultModel and
// defaultThinkingLevel.
func (piAgent) defaults() (string, string) {
	var s struct {
		Provider string `json:"defaultProvider"`
		Model    string `json:"defaultModel"`
		Thinking string `json:"defaultThinkingLevel"`
	}
	raw, err := os.ReadFile(filepath.Join(piHome(), "settings.json"))
	if err != nil || json.Unmarshal(raw, &s) != nil {
		return "", ""
	}
	model := strings.TrimSpace(s.Model)
	if p := strings.TrimSpace(s.Provider); p != "" && model != "" {
		model = p + "/" + model
	}
	return model, strings.TrimSpace(s.Thinking)
}

// maxPiModels bounds pi's list: it knows hundreds of models. The settings
// descriptor holds at most 5000 suggestions over all its lists.
const maxPiModels = 300

// piCatalog caches `pi --list-models` (it takes about half a second).
var piCatalog struct {
	sync.Mutex
	models []ModelChoice
	retry  time.Time
}

// models lists `pi --offline --list-models` as provider/model ids: the
// default provider's first, then providers with fewer models (a local
// server, a custom provider) before the big catalogues.
func (a piAgent) models(string) []ModelChoice {
	piCatalog.Lock()
	defer piCatalog.Unlock()
	if time.Now().After(piCatalog.retry) {
		raw, err := catalog(8*time.Second, []string{"PI_SKIP_VERSION_CHECK=1"}, a.binary, "--offline", "--list-models")
		piCatalog.retry = time.Now().Add(time.Minute)
		if err == nil {
			defModel, _ := a.defaults()
			defProvider, _, _ := strings.Cut(defModel, "/")
			if models := parsePiModels(string(raw), defProvider); len(models) > 0 {
				piCatalog.models = models
				piCatalog.retry = time.Now().Add(time.Hour)
			}
		}
	}
	return slices.Clone(piCatalog.models)
}

// parsePiModels reads the table --list-models prints: a header, then
// "provider model context max-out thinking images" per line, up to a
// blank line. Output without the header (pi's "No models available"
// sentence) has no models.
func parsePiModels(table, defProvider string) []ModelChoice {
	type row struct{ provider, model, detail string }
	var rows []row
	count := map[string]int{}
	header := false
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if !header {
			header = len(f) >= 2 && f[0] == "provider" && f[1] == "model"
			continue
		}
		if len(f) == 0 {
			break
		}
		if len(f) < 2 {
			continue
		}
		detail := ""
		if len(f) >= 4 {
			detail = f[2] + " context, " + f[3] + " output"
		}
		if len(f) >= 5 && f[4] == "yes" {
			detail += ", thinking"
		}
		rows = append(rows, row{f[0], f[1], detail})
		count[f[0]]++
	}
	rank := func(p string) int {
		if p == defProvider {
			return -1
		}
		return count[p]
	}
	sort.SliceStable(rows, func(i, j int) bool { return rank(rows[i].provider) < rank(rows[j].provider) })
	l := choiceList{max: maxPiModels}
	for _, r := range rows {
		l.add(ModelChoice{ID: r.provider + "/" + r.model, Detail: r.detail})
	}
	return l.out
}

// ---- transcript -----------------------------------------------------------------

// piParser reads pi's session file. With eagent's extension loaded (its
// status file exists), a run ends only at the extension's eagent-settled
// entry. Without it, an assistant message that stopped or was aborted ends
// the turn, which a retry or a queued follow-up can prove wrong.
type piParser struct {
	statusFile string
	exact      bool   // the extension is marking run ends
	held       string // the latest assistant text: progress, or the turn's report
	failed     string // the error the run last stopped on, until it moves on
	skip       int    // entries still to pass over: the session's history
}

// skipEntries passes over the first n entries (the header is not one):
// what the session held when pi opened it.
func (p *piParser) skipEntries(n int) { p.skip = n }

func (p *piParser) marked() bool {
	if !p.exact && p.statusFile != "" {
		if _, err := os.Stat(p.statusFile); err == nil {
			p.exact = true
		}
	}
	return p.exact
}

func (p *piParser) line(raw []byte) []obs {
	var ev struct {
		Type       string          `json:"type"`
		ID         string          `json:"id"`
		Timestamp  string          `json:"timestamp"`
		CustomType string          `json:"customType"`
		Data       json.RawMessage `json:"data"`
		Message    *struct {
			Role         string          `json:"role"`
			Content      json.RawMessage `json:"content"`
			StopReason   string          `json:"stopReason"`
			ErrorMessage string          `json:"errorMessage"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return nil
	}
	if p.skip > 0 && ev.Type != "session" {
		p.skip--
		if ev.Type == "custom" && ev.CustomType == piSettledEntry {
			p.exact = true
		}
		return nil
	}
	at := parseTime(ev.Timestamp)
	switch ev.Type {
	case "session":
		return []obs{{kind: "meta", id: ev.ID, at: at}}
	case "compaction":
		return []obs{{kind: "compact", at: at}}
	case "custom":
		switch ev.CustomType {
		case piSettledEntry:
			var d struct {
				Aborted bool `json:"aborted"`
			}
			_ = json.Unmarshal(ev.Data, &d)
			p.exact = true
			return p.settled(d.Aborted, at)
		}
		// piPromptEntry is left alone here: the status file says when a
		// dialog is up and when it ends (reportedDialog), and the seat
		// holds the relay blocked meanwhile. As progress it made pi look
		// busy instead.
		return nil
	case "message":
	default:
		return nil
	}
	if ev.Message == nil {
		return nil
	}
	m := ev.Message
	switch m.Role {
	case "user":
		// pi takes a message sent while it works into the run that is
		// going. What it had just said was then its reply to the message
		// before, and no run end will carry it: it is reported as a step
		// rather than lost.
		var out []obs
		if p.held != "" {
			out = append(out, obs{kind: "progress", text: p.held, at: at})
		}
		p.held, p.failed = "", ""
		return append(out, obs{kind: "user", text: piText(m.Content), at: at}, obs{kind: "working", at: at})
	case "assistant":
	default:
		return nil
	}
	var parts []struct {
		Type      string         `json:"type"`
		Text      string         `json:"text"`
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	_ = json.Unmarshal(m.Content, &parts)
	var out []obs
	for _, part := range parts {
		switch part.Type {
		case "text":
			t := strings.TrimSpace(part.Text)
			if t == "" {
				continue
			}
			if p.held != "" {
				out = append(out, obs{kind: "progress", text: p.held, at: at})
			}
			p.held = t
		case "toolCall":
			if p.held != "" {
				out = append(out, obs{kind: "progress", text: p.held, at: at})
				p.held = ""
			}
			out = append(out, piTool(part.Name, part.Arguments, at)...)
		}
	}
	p.failed = ""
	switch m.StopReason {
	case "stop":
		if !p.marked() {
			text := p.held
			p.held = ""
			out = append(out, obs{kind: "turn", text: text, at: at})
		}
	case "aborted":
		if !p.marked() {
			text := p.held
			p.held = ""
			out = append(out, obs{kind: "aborted", text: text, at: at})
		}
	case "error":
		if p.marked() {
			p.failed = cmp.Or(m.ErrorMessage, "error")
			break
		}
		out = append(out, obs{kind: "aborted", text: m.ErrorMessage, at: at})
		if l := limitText(m.ErrorMessage); l != "" {
			out = append(out, obs{kind: "limit", exhausted: true, text: l, at: at})
		}
		p.held = ""
	}
	return out
}

// settled ends the run the extension marked. A run that gave up on an
// error reports the error.
func (p *piParser) settled(aborted bool, at time.Time) []obs {
	text, failed := p.held, p.failed
	p.held, p.failed = "", ""
	var out []obs
	if failed != "" {
		if l := limitText(failed); l != "" {
			out = append(out, obs{kind: "limit", exhausted: true, text: l, at: at})
		}
		if text == "" {
			text = failed
		}
		aborted = true
	}
	kind := "turn"
	if aborted {
		kind = "aborted"
	}
	return append(out, obs{kind: kind, text: text, at: at})
}

// piText is a user message's text: a string, or the text parts of an
// array (images are left out).
func piText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &parts)
	var texts []string
	for _, part := range parts {
		if part.Type == "text" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func piTool(name string, args map[string]any, at time.Time) []obs {
	str := func(k string) string { s, _ := args[k].(string); return s }
	first := func(k string) string {
		if s := str(k); s != "" {
			return s
		}
		if list, ok := args[k].([]any); ok && len(list) > 0 {
			if s, ok := list[0].(string); ok {
				return s
			}
		}
		return ""
	}
	switch name {
	case "bash":
		return []obs{{kind: "activity", text: "running " + oneLine(str("command"), 120), at: at, tool: true}}
	case "read":
		if path := str("path"); isImagePath(path) {
			return []obs{{kind: "image", text: path, at: at, tool: true}}
		}
		return []obs{{kind: "activity", text: "reading " + filepath.Base(str("path")), at: at, tool: true}}
	case "edit", "write":
		path := str("path")
		out := []obs{{kind: "activity", text: "editing " + filepath.Base(path), at: at, tool: true}}
		if isImagePath(path) {
			out = append(out, obs{kind: "image", text: path, at: at})
		}
		return out
	case "grep", "find":
		return []obs{{kind: "activity", text: "searching for " + oneLine(str("pattern"), 80), at: at, tool: true}}
	case "web_search":
		return []obs{{kind: "activity", text: "looking up " + oneLine(cmp.Or(first("queries"), first("query")), 100), at: at, tool: true}}
	case "fetch_content":
		return []obs{{kind: "activity", text: "looking up " + oneLine(cmp.Or(first("urls"), first("url")), 100), at: at, tool: true}}
	}
	return []obs{{kind: "activity", text: "using " + name, at: at, tool: true}}
}
