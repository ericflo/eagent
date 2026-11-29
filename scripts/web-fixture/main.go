// A playground for the local web UI: a throwaway project full of synthetic
// sessions, served on loopback. It never runs a harness, starts an agent,
// contacts a provider or reads the user's configuration: every request that
// would (a new session, a message to a stopped one, a resume) is answered
// here, and the two sessions it shows as running are played by this program.
//
//	go run ./scripts/web-fixture -dir /tmp/eagent-web            # http://127.0.0.1:7341
//	go run ./scripts/web-fixture -dir /tmp/eagent-web -from ~/src/app/.agents/eagent/sessions -take 20
//	go run ./scripts/web-fixture -dir /tmp/eagent-web -static internal/web/static
//
// -from copies recorded sessions in (read only) so the page can be looked at
// over real ones. -static serves the page's files from the working tree, so
// an edit to them shows on the next reload.
package main

import (
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/store"
	"github.com/ericflo/eagent/internal/web"
)

type m = map[string]any

// tape writes one session's events, each a little later than the last.
type tape struct {
	s  *store.Session
	at time.Time
	mu sync.Mutex
}

func (t *tape) add(after time.Duration, typ, actor string, data m) event.Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.at = t.at.Add(after)
	ev := event.New(typ, actor, data)
	ev.Time = t.at
	ev, err := t.s.Append(ev)
	must(err)
	return ev
}

// now writes an event at the present moment, for the sessions that are live.
func (t *tape) now(typ, actor string, data m) event.Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.at = time.Now()
	ev := event.New(typ, actor, data)
	ev.Time = t.at
	ev, err := t.s.Append(ev)
	must(err)
	return ev
}

const model = "zai-org/GLM-5.3"

func open(project string, started time.Time, title, desc string) *tape {
	s, err := store.Create(store.Root(project), started)
	must(err)
	t := &tape{s: s, at: started}
	t.add(0, "session.start", "harness", m{"session": s.ID, "cwd": project, "interactive": true, "models": m{"eagent": model}, "efforts": m{"eagent": "low"}})
	t.add(0, "subsession.start", "harness", m{"index": 0, "reason": "new"})
	if title != "" {
		t.add(time.Second, "thread.title", "eagent", m{"title": title, "description": desc, "by": "summary"})
	}
	return t
}

// call records one of eagent's model calls, for the usage charts.
func (t *tape) call(after time.Duration, in, cached, out int, text string) {
	t.add(after, "turn.start", "eagent", m{"reason": "look"})
	t.add(1500*time.Millisecond, "assistant", "eagent", m{"provider": "together", "model": model, "text": text, "usage": m{"input": in, "output": out, "cached": cached}, "elapsed_ms": 1400})
	t.add(100*time.Millisecond, "turn.end", "eagent", m{})
}

func (t *tape) relayStart(name, agent, who, dir, modelName, effort string) {
	t.add(2*time.Second, "relay.start", "harness", m{"name": name, "profile": name, "agent": agent, "agent_label": who, "dir": dir, "host": "tmux", "target": "fixture-" + name, "model": modelName, "effort": effort})
	t.add(4*time.Second, "relay.state", "harness", m{"name": name, "state": "idle"})
}

// say is the user's words, forwarded to the agent and confirmed.
func (t *tape) say(after time.Duration, relay, id, text, source string) {
	ev := t.add(after, "user.message", "user", m{"text": text, "source": source})
	if relay == "" {
		return
	}
	t.add(200*time.Millisecond, "relay.send", "harness", m{"name": relay, "id": id, "from": "user", "seq": ev.Seq, "mode": "queue", "text": text, "auto": true})
	t.add(900*time.Millisecond, "relay.delivered", "harness", m{"name": relay, "id": id, "ok": true})
	t.add(300*time.Millisecond, "relay.state", "harness", m{"name": relay, "state": "working"})
}

func (t *tape) tell(after time.Duration, text string, important bool) {
	t.add(after, "narrator.message", "eagent", m{"text": text, "important": important})
}

func (t *tape) end(reason string) {
	t.add(time.Second, "session.end", "harness", m{"reason": reason})
	t.shut()
}

// shut closes a finished session and dates its files by its last event, as
// a session that ran then would have left them.
func (t *tape) shut() {
	must(t.s.Close())
	files, _ := filepath.Glob(filepath.Join(t.s.Path, "*"))
	for _, f := range files {
		_ = os.Chtimes(f, t.at, t.at)
	}
}

const report = "Merged all four pending PRs and finished the dependency pass.\n\n" +
	"## What changed\n\n" +
	"- **#412** retry budget for the checkout client (squash-merged)\n" +
	"- **#415** drop the legacy `cart_v1` table reads\n" +
	"- **#418** and **#421** were rebased first; both had conflicts in `go.sum`\n\n" +
	"## Dependencies\n\n" +
	"| Module | From | To | Notes |\n|---|---|---|---|\n" +
	"| `chi` | 5.0.12 | 5.2.1 | no API changes we use |\n" +
	"| `pgx` | 5.5.5 | 5.7.2 | new pool default; pinned `MaxConns` |\n" +
	"| `otel` | 1.24 | 1.33 | renamed two attributes |\n\n" +
	"The router's new major version is **not** taken yet; that one is your call.\n\n" +
	"```sh\n$ go test -race ./...\nok   storefront/cart      4.31s\nok   storefront/checkout  11.02s\nok   storefront/search    2.18s\n```\n\n" +
	"> One flaky test (`TestCheckoutTimeout`) failed once in five runs before the upgrade too. I left it alone.\n\n" +
	"Next I'd look at the two `TODO(deps)` notes in `internal/httpx/client.go`, see https://go.dev/doc/modules/release-workflow for the tagging steps."

// 1x1 PNGs scaled by the page; enough to show how pictures sit in a message.
const greenPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkaPj/HwAEhQJ/q0uGTwAAAABJRU5ErkJggg=="

func build(project string) (asking, working *tape) {
	now := time.Now()
	dir := filepath.Join(project, "storefront")
	must(os.MkdirAll(dir, 0o755))

	// Finished sessions on earlier days fill the list.
	for i, old := range []struct {
		ago         time.Duration
		title, desc string
		reason      string
		dur         time.Duration
	}{
		{9 * 24 * time.Hour, "Rate limiter for the public API", "Token bucket per key with a Redis script; shipped behind a flag and load-tested to 4k rps.", "done", 52 * time.Minute},
		{6 * 24 * time.Hour, "Flaky checkout test", "TestCheckoutTimeout raced the mock clock. Fixed with a fake timer; 200 runs clean.", "done", 18 * time.Minute},
		{3 * 24 * time.Hour, "Search relevance spike", "Compared BM25 against the embedding reranker on last month's queries. Notes are in docs/search-spike.md.", "quit", 2*time.Hour + 11*time.Minute},
		{27 * time.Hour, "Upgrade Postgres to 17", "Dry run on staging passed. Stopped before the production cutover; the runbook is drafted.", "interrupted", 41 * time.Minute},
		{22 * time.Hour, "", "", "done", 3 * time.Minute},
	} {
		t := open(project, now.Add(-old.ago), old.title, old.desc)
		prompt := "Read INSTRUCTIONS.md and get started on " + strings.ToLower(old.title)
		if old.title == "" {
			prompt = "what's the fastest way to see which migration is slow?"
		}
		t.relayStart("claude", "claude", "Claude", project, "claude-opus-5-5", "high")
		t.say(3*time.Second, "claude", fmt.Sprintf("o%d", i), prompt, "")
		t.call(5*time.Second, 9000+i*1500, 6000, 120, "")
		t.tell(time.Second, "Claude has the brief and is reading the code.", false)
		t.call(old.dur/2, 14000+i*2500, 12500, 90, "")
		t.add(old.dur/2, "relay.turn", "harness", m{"name": "claude", "text": "Done. " + old.desc, "duration_ms": old.dur.Milliseconds(), "tools": 14 + i*7})
		t.add(time.Second, "relay.state", "harness", m{"name": "claude", "state": "idle"})
		t.tell(2*time.Second, "Claude finished. "+old.desc, true)
		if old.reason == "interrupted" {
			t.shut() // no session.end: the run was cut off
			continue
		}
		t.add(time.Second, "relay.end", "harness", m{"name": "claude"})
		t.end(old.reason)
	}

	// A long finished session: markdown, pictures, a failed receipt, a
	// fresh conversation, schedules, an error, a second agent.
	t := open(project, now.Add(-5*time.Hour), "Merge the pending PRs", "Four PRs merged and a dependency pass done on storefront. The router's major upgrade is left for a decision.")
	t.add(time.Second, "phone.thread", "harness", m{"thread_id": "th_1", "external_id": "eagent-fixture", "base_url": "https://www.finalechat.com"})
	t.add(time.Second, "cwd.change", "harness", m{"path": dir})
	t.relayStart("codex", "codex", "Codex", dir, "gpt-6-astra", "xhigh")
	t.say(2*time.Second, "codex", "r1", "Merge every pending PR, then a deep dependency pass", "finalechat")
	t.call(6*time.Second, 11200, 0, 140, "")
	t.tell(time.Second, "Codex has it. It's listing the open PRs first.", false)
	t.add(40*time.Second, "relay.progress", "harness", m{"name": "codex", "text": "Four open PRs. #418 and #421 conflict with main in go.sum; rebasing those first."})
	t.call(50*time.Second, 14800, 11000, 60, "")
	t.add(time.Second, "schedule.create", "eagent", m{"id": "s1", "kind": "loop", "spec": "5m", "note": "check that the test run is still moving", "next": t.at.Add(5 * time.Minute)})
	t.tell(4*time.Minute, "Still in the test run: `go test -race ./...` has been going for seven minutes. It doesn't look stuck, it's just a slow suite.", false)
	t.add(time.Second, "schedule.fire", "harness", m{"id": "s1", "note": "check that the test run is still moving", "next": t.at.Add(5 * time.Minute)})
	t.call(2*time.Second, 21500, 19800, 80, "")
	must(os.MkdirAll(filepath.Join(t.s.Path, "attachments"), 0o755))
	png, _ := base64.StdEncoding.DecodeString(greenPNG)
	must(os.WriteFile(filepath.Join(t.s.Path, "attachments", "ci-run.png"), png, 0o644))
	must(os.WriteFile(filepath.Join(t.s.Path, "attachments", "go-test.log"), []byte("ok   storefront/cart 4.31s\n"), 0o644))
	t.add(6*time.Minute, "relay.turn", "harness", m{"name": "codex", "text": report, "duration_ms": 14 * 60 * 1000, "tools": 63})
	t.add(time.Second, "relay.state", "harness", m{"name": "codex", "state": "idle"})
	t.add(2*time.Second, "narrator.message", "eagent", m{"text": "Codex is done: all four PRs are merged and the dependency pass is in. Tests pass with the race detector on. One thing is left for you, the router's new major version.", "important": true,
		"attachments": []m{{"path": "attachments/ci-run.png", "name": "ci-run.png", "content_type": "image/png", "size": len(png), "kind": "image"}, {"path": "attachments/go-test.log", "name": "go-test.log", "content_type": "text/plain", "size": 27, "kind": "file"}}})
	t.add(time.Second, "schedule.cancel", "eagent", m{"id": "s1", "reason": "the turn ended"})
	q := t.add(3*time.Second, "narrator.question", "eagent", m{"id": "q1", "text": "Codex wants to know whether to take the new major version of the router or stay on the current one.", "options": []string{"Take it", "Stay"}})
	_ = q
	t.add(9*time.Minute, "user.answer", "user", m{"question_id": "q1", "text": "Stay", "source": "finalechat"})
	ev := t.add(40*time.Second, "user.message", "user", m{"text": "and open an issue for the router upgrade so we don't forget", "source": "web"})
	t.add(200*time.Millisecond, "relay.send", "harness", m{"name": "codex", "id": "r2", "from": "user", "seq": ev.Seq, "mode": "queue", "text": "and open an issue for the router upgrade so we don't forget", "auto": true})
	t.add(8*time.Second, "relay.delivered", "harness", m{"name": "codex", "id": "r2", "ok": false, "outcome": "unconfirmed", "detail": "its screen never showed the message"})
	t.add(time.Second, "error", "harness", m{"where": "relay codex", "text": "the terminal stopped answering; restarting it"})
	t.add(2*time.Second, "relay.limit", "harness", m{"name": "codex", "used_percent": 92, "window": "5h", "resets_at": t.at.Add(70 * time.Minute)})
	t.add(time.Second, "subsession.end", "harness", m{"reason": "rollover", "input_tokens": 98000})
	_, err := t.s.NewSubsession(t.at)
	must(err)
	t.add(time.Second, "subsession.start", "harness", m{"index": 1, "reason": "rollover"})
	t.add(time.Second, "dossier", "harness", m{"text": "Where the session stands…", "by": "eagent"})
	t.add(time.Second, "relay.end", "harness", m{"name": "codex"})
	t.relayStart("claude", "claude", "Claude", dir, "claude-opus-5-5", "max")
	t.add(time.Second, "relay.autopilot", "eagent", m{"name": "claude", "until": t.at.Add(2 * time.Hour), "instruction": "say yes to test runs, ask me before anything touches main"})
	t.say(4*time.Second, "claude", "r3", "open an issue for the router upgrade, link the changelog", "")
	t.call(5*time.Second, 6100, 0, 70, "")
	t.add(3*time.Minute, "relay.turn", "harness", m{"name": "claude", "text": "Opened **#427** “Evaluate router v6” with the changelog and the three breaking changes that touch us.", "duration_ms": 3 * 60 * 1000, "tools": 5})
	t.add(time.Second, "relay.state", "harness", m{"name": "claude", "state": "idle"})
	t.tell(2*time.Second, "Claude opened issue #427 for the router upgrade, with the changelog linked.", true)
	t.add(time.Second, "relay.end", "harness", m{"name": "claude"})
	t.end("done")

	// An older session from before eagent was one loop.
	t = open(project, now.Add(-12*24*time.Hour), "", "")
	t.add(time.Second, "user.message", "user", m{"text": "review the parser"})
	t.add(time.Second, "note", "orchestrator", m{"text": "starting with the tokenizer"})
	t.add(time.Second, "task.create", "orchestrator", m{"id": "t1", "title": "Review the tokenizer", "description": "look for off-by-one bugs", "kind": "work"})
	t.add(time.Second, "narrator.message", "narrator", m{"text": "The tokenizer had one bug, in peek; it is fixed."})
	t.add(time.Second, "yield", "orchestrator", m{"done": true, "reason": "reviewed the tokenizer and fixed peek"})
	t.end("done")

	// Running, and stopped on a question (the lock is held: it shows as live).
	asking = open(project, now.Add(-47*time.Minute), "Dependency pass", "Merging the pending PRs on storefront, then a deep dependency pass. Waiting on whether to take the router's new major version.")
	asking.add(time.Second, "phone.thread", "harness", m{"thread_id": "th_2", "external_id": "eagent-fixture-2", "base_url": "https://www.finalechat.com"})
	asking.add(time.Second, "cwd.change", "harness", m{"path": dir})
	asking.relayStart("codex", "codex", "Codex", dir, "gpt-6-astra", "xhigh")
	asking.say(2*time.Second, "codex", "a1", "Merge every pending PR, then a deep dependency pass", "")
	asking.call(5*time.Second, 10400, 0, 110, "")
	asking.tell(time.Second, "Codex has it. It's listing the open PRs first.", false)
	asking.add(3*time.Minute, "relay.progress", "harness", m{"name": "codex", "text": "Rebased #418 and #421; running the suite before merging."})
	asking.call(4*time.Minute, 15900, 13800, 70, "")
	asking.tell(6*time.Minute, "Still in the test run: `go test -race ./...` has been going for seven minutes. It doesn't look stuck, it's just a slow suite.", false)
	asking.call(9*time.Minute, 22800, 20100, 90, "")
	asking.add(8*time.Minute, "relay.state", "harness", m{"name": "codex", "state": "blocked", "detail": "Take router v6? (y/n)"})
	asking.add(2*time.Second, "narrator.question", "eagent", m{"id": "q9", "text": "Codex wants to know whether to take the new major version of the router or stay on the current one.", "options": []string{"Take it", "Stay"}})

	// Running and busy: an agent at work, eagent looking in on it.
	working = open(project, now.Add(-12*time.Minute), "Onboarding copy", "Rewriting the three onboarding screens in the new voice, with screenshots of each.")
	working.relayStart("claude", "claude", "Claude", project, "claude-opus-5-5", "high")
	working.say(2*time.Second, "claude", "w1", "Rewrite the onboarding screens in the voice from docs/voice.md. Show me each one before you move on.", "web")
	working.call(4*time.Second, 8800, 0, 95, "")
	working.tell(time.Second, "Claude is on it: reading `docs/voice.md` and the three screens.", false)
	working.add(4*time.Minute, "relay.progress", "harness", m{"name": "claude", "text": "Welcome screen drafted. Taking a screenshot in the simulator."})
	working.call(3*time.Minute, 13100, 11900, 60, "")
	working.tell(2*time.Minute, "The welcome screen is drafted and Claude is taking a screenshot of it now.", false)
	return asking, working
}

// What an agent's terminal might hold, for the screen viewer.
const screen = `● Reading docs/voice.md and the three onboarding screens.

● Read(docs/voice.md)
  ⎿  Read 84 lines

● Update(app/onboarding/Welcome.tsx)
  ⎿  Updated app/onboarding/Welcome.tsx with 6 additions and 9 removals
       12 -        <Title>Welcome to Storefront!</Title>
       13 -        <Body>We are so excited to have you on board.</Body>
       12 +        <Title>You're in.</Title>
       13 +        <Body>Three quick questions and your shop is live.</Body>

● Bash(npm run sim:screenshot -- Welcome)
  ⎿  Running… (%s)

╭──────────────────────────────────────────────────────────────────────────────╮
│ >                                                                            │
╰──────────────────────────────────────────────────────────────────────────────╯
  ⏵⏵ accept edits on (shift+tab to cycle)
`

// player answers the requests that would run a real session, for the two
// live fixtures only.
type player struct {
	mu      sync.Mutex
	tapes   map[string]*tape
	project string
	n       int
}

func (p *player) serve(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		// An agent's screen: there is no terminal behind these sessions.
		if r.Method == http.MethodGet && len(parts) == 6 && parts[1] == "sessions" && parts[3] == "agents" && parts[5] == "screen" {
			w.Header().Set("Content-Type", "application/json")
			who := strings.ToUpper(parts[4][:1]) + parts[4][1:]
			_ = json.NewEncoder(w).Encode(m{"name": parts[4], "who": who, "state": "working", "screen": fmt.Sprintf(screen, time.Now().Format("15:04:05"))})
			return
		}
		if r.Method != http.MethodPost || len(parts) < 2 || parts[0] != "api" || parts[1] != "sessions" {
			next.ServeHTTP(w, r)
			return
		}
		var body struct{ Text, Prompt, QuestionID string }
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		var loose map[string]any
		_ = json.Unmarshal(raw, &loose)
		body.Text, _ = loose["text"].(string)
		body.Prompt, _ = loose["prompt"].(string)
		body.QuestionID, _ = loose["question_id"].(string)
		answer := func(code int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(v)
		}
		if len(parts) == 2 {
			answer(409, m{"error": "This is the fixture playground: it starts no real sessions."})
			return
		}
		p.mu.Lock()
		t := p.tapes[parts[2]]
		p.mu.Unlock()
		action := ""
		if len(parts) > 3 {
			action = parts[3]
		}
		if t == nil {
			answer(409, m{"error": "This is the fixture playground: only its two running sessions take messages."})
			return
		}
		switch action {
		case "message":
			p.mu.Lock()
			p.n++
			id := fmt.Sprintf("f%d", p.n)
			p.mu.Unlock()
			ev := t.now("user.message", "user", m{"text": body.Text, "source": "web"})
			go func() {
				time.Sleep(400 * time.Millisecond)
				t.now("relay.send", "harness", m{"name": "claude", "id": id, "from": "user", "seq": ev.Seq, "mode": "queue", "text": body.Text, "auto": true})
				time.Sleep(900 * time.Millisecond)
				t.now("relay.delivered", "harness", m{"name": "claude", "id": id, "ok": true})
				time.Sleep(2500 * time.Millisecond)
				t.now("narrator.message", "eagent", m{"text": "Passed that on. Claude read it and is carrying on with the screens."})
			}()
			answer(200, m{"ok": true, "delivered": "inbox"})
		case "answer":
			t.now("user.answer", "user", m{"question_id": body.QuestionID, "text": body.Text, "source": "web"})
			go func() {
				time.Sleep(1200 * time.Millisecond)
				t.now("relay.state", "harness", m{"name": "codex", "state": "working"})
				t.now("narrator.message", "eagent", m{"text": "Told Codex: " + body.Text + ". It's carrying on."})
			}()
			answer(200, m{"ok": true})
		case "dismiss":
			t.now("user.dismiss", "user", m{"question_id": body.QuestionID, "source": "web"})
			answer(200, m{"ok": true})
		case "stop":
			t.now("session.end", "harness", m{"reason": "quit"})
			_ = t.s.Close()
			p.mu.Lock()
			delete(p.tapes, parts[2])
			p.mu.Unlock()
			answer(200, m{"ok": true})
		default:
			answer(409, m{"error": "This is the fixture playground: nothing is resumed here."})
		}
	})
}

// copyRecorded copies the newest n recorded sessions under from into the
// project, so the page can be looked at over real ones. Nothing is written
// to from.
func copyRecorded(from, project string, n int) {
	entries, err := os.ReadDir(from)
	must(err)
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) > n {
		names = names[len(names)-n:]
	}
	for _, name := range names {
		must(os.CopyFS(filepath.Join(store.Root(project), name), os.DirFS(filepath.Join(from, name))))
		_ = os.Remove(filepath.Join(store.Root(project), name, ".lock"))
	}
}

func main() {
	dir := flag.String("dir", "", "an empty directory to build the project in (required)")
	addr := flag.String("addr", "127.0.0.1:7341", "loopback address to serve on")
	from := flag.String("from", "", "a sessions directory to copy recorded sessions from")
	take := flag.Int("take", 12, "how many of the newest recorded sessions to copy")
	static := flag.String("static", "", "serve the page's files from this directory (internal/web/static) instead of the built-in ones")
	flag.Parse()
	if *dir == "" {
		fmt.Fprintln(os.Stderr, "web-fixture: -dir is required")
		os.Exit(2)
	}
	host, _, err := net.SplitHostPort(*addr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		fmt.Fprintln(os.Stderr, "web-fixture: -addr must be a loopback address")
		os.Exit(2)
	}
	for _, value := range os.Environ() {
		if key, _, _ := strings.Cut(value, "="); strings.HasPrefix(key, "EAGENT_") {
			_ = os.Unsetenv(key)
		}
	}
	_ = os.Setenv("EAGENT_FINALECHAT", "off")
	project := filepath.Join(*dir, "project")
	must(os.RemoveAll(project))
	must(os.MkdirAll(filepath.Dir(config.File(project)), 0o700))
	must(os.WriteFile(config.File(project), []byte("{\n  \"preset\": \"glm\"\n}\n"), 0o600))
	if *from != "" {
		copyRecorded(*from, project, *take)
	}
	asking, working := build(project)
	p := &player{project: project, tapes: map[string]*tape{asking.s.ID: asking, working.s.ID: working}}
	// The working session keeps moving, so the live stream has something to carry.
	go func() {
		lines := []string{"Welcome screen done. Moving to “Pick your team”.", "“Pick your team” drafted; the long team names wrap badly, fixing the layout.", "Screenshot taken. On to “You're all set”.", "All three screens drafted. Reading them once more against docs/voice.md."}
		for i := 0; ; i++ {
			time.Sleep(20 * time.Second)
			p.mu.Lock()
			alive := p.tapes[working.s.ID] != nil
			p.mu.Unlock()
			if !alive {
				return
			}
			working.now("relay.progress", "harness", m{"name": "claude", "text": lines[i%len(lines)]})
			if i%2 == 1 {
				working.now("narrator.message", "eagent", m{"text": lines[i%len(lines)]})
			}
		}
	}()
	s := web.New(project, func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) })
	fmt.Fprintf(os.Stderr, "eagent web fixture\n  http://%s/\n", *addr)
	must(http.ListenAndServe(*addr, p.serve(fromDisk(*static, s.Handler()))))
}

// fromDisk serves the page's own files from dir (the working tree's
// internal/web/static) in place of the ones built into the binary, so an
// edit shows on the next reload. The page itself still gets the server's
// token: it is read off the built-in page and written into the one on disk.
func fromDisk(dir string, next http.Handler) http.Handler {
	if dir == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		switch {
		case r.Method != http.MethodGet:
		case name == "":
			page, err := os.ReadFile(filepath.Join(dir, "index.html"))
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			token := regexp.MustCompile(`name="eagent-token" content="([^"]*)"`).FindStringSubmatch(rec.Body.String())
			if err == nil && token != nil {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				_, _ = io.WriteString(w, strings.ReplaceAll(string(page), "__EAGENT_TOKEN__", token[1]))
				return
			}
		case !strings.HasPrefix(name, "api/") && !strings.Contains(name, ".."):
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
				w.Header().Set("Cache-Control", "no-store")
				http.ServeFile(w, r, filepath.Join(dir, filepath.FromSlash(name)))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
