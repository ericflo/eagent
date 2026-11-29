package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ericflo/eagent/internal/config"
	"github.com/ericflo/eagent/internal/relay"
	"github.com/ericflo/eagent/internal/settings"
	"github.com/ericflo/eagent/internal/store"
)

// SessionStart reports a session started on behalf of a remote request.
type SessionStart struct {
	ID string
	// Host says where the session runs: "in_process" (an eagent server or
	// connector that keeps it interactive) or "detached" (a batch process of
	// its own that ends when the work is done).
	Host        string
	Interactive bool
	Message     string
}

// SessionRequest is what a remote start asks for: the first message, the
// agent the session runs, and optionally where it starts (the project root
// by default).
type SessionRequest struct {
	Prompt string
	Dir    string
	// Relay names a relay profile ("claude", "codex", "antigravity", "pi",
	// or one the project defines): the session starts that agent in Dir and
	// relays the user's messages to it. Empty means the project's default.
	Relay string
	// RelayModel and RelayEffort are that agent's model and reasoning
	// effort ("" for the profile's, else the agent's own configuration).
	RelayModel, RelayEffort string
	// Config names the configuration eagent itself runs the session on
	// (config.Chosen: a preset, or bundle:NAME); "" for the host's own.
	Config string
}

// RelayPicks reads the relayed agent's model and effort from a
// session.start's parameters (relay_<profile>_model and _effort; see
// settings.RelayInput).
func RelayPicks(params map[string]any, profile string) (model, effort string) {
	if profile == "" {
		return "", ""
	}
	text := func(key string) string { v, _ := params[key].(string); return strings.TrimSpace(v) }
	return text(settings.RelayInput(profile, "model")), text(settings.RelayInput(profile, "effort"))
}

// SessionStarter starts a new session in the project and returns its id once
// the session exists on disk.
type SessionStarter func(ctx context.Context, project string, req SessionRequest) (SessionStart, error)

// AnnounceEnv names a file a freshly started eagent process writes its
// session id to, so the process that spawned it can report the id.
const AnnounceEnv = "EAGENT_ANNOUNCE_SESSION"

var (
	starterMu sync.Mutex
	starter   SessionStarter = spawnDetachedSession
)

// SetSessionStarter makes phone-initiated sessions run through fn (an eagent
// server hosts them in-process), and on cfg's configuration when given (an
// eagent server's own: its bundle and preset over the project's), which
// settings.Service.Runs then gives every reader of what the phone may start
// or delete. It returns a function that restores the previous starter.
func SetSessionStarter(fn SessionStarter, cfg ...func(project string) (config.Config, error)) func() {
	starterMu.Lock()
	defer starterMu.Unlock()
	var hostConfig func(project string) (config.Config, error)
	if len(cfg) > 0 {
		hostConfig = cfg[0]
	}
	previous, previousConfig := starter, settings.SetHost(hostConfig)
	starter = fn
	return func() {
		starterMu.Lock()
		defer starterMu.Unlock()
		starter = previous
		settings.SetHost(previousConfig)
	}
}

func startSession(ctx context.Context, project string, req SessionRequest) (SessionStart, error) {
	starterMu.Lock()
	fn := starter
	starterMu.Unlock()
	return fn(ctx, project, req)
}

// spawnCommand builds the detached eagent process; tests substitute it.
var spawnCommand = func(project string, req SessionRequest, announce string) (*exec.Cmd, error) {
	exe, err := relay.Self()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, spawnArgs(project, req)...)
	cmd.Env = append(os.Environ(), AnnounceEnv+"="+announce)
	return cmd, nil
}

// spawnArgs is the detached session's command line.
func spawnArgs(project string, req SessionRequest) []string {
	args := []string{"-C", project, "-p"}
	if req.Dir != "" {
		args = append(args, "--cwd", req.Dir)
	}
	if req.Relay != "" {
		args = append(args, "--relay", req.Relay)
		if req.RelayModel != "" {
			args = append(args, "--relay-model", req.RelayModel)
		}
		if req.RelayEffort != "" {
			args = append(args, "--relay-effort", req.RelayEffort)
		}
	}
	// "--": the prompt is the session's first message, word for word, even
	// when it starts with "-" or is the name of a command.
	return append(args, "--", req.Prompt)
}

// spawnDetachedSession is the starter when no long-lived host registered
// one: a terminal session that happens to hold the project's connector. The
// new session gets a process of its own (its own session group, so it
// survives this process ending) and runs as a batch session with the phone
// mirror on; it reports its id through AnnounceEnv.
func spawnDetachedSession(ctx context.Context, project string, req SessionRequest) (SessionStart, error) {
	// A configuration is picked only where a host offers it
	// (settings.ConfigInput); a batch process runs the project's own.
	if req.Config != "" {
		return SessionStart{}, fmt.Errorf("no eagent server is running here to start a session on %s", req.Config)
	}
	dir := filepath.Join(stateDir(project), "spawned")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return SessionStart{}, err
	}
	id := randomID()
	announce := filepath.Join(dir, id+".session")
	logPath := filepath.Join(dir, id+".log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return SessionStart{}, err
	}
	cmd, err := spawnCommand(project, req, announce)
	if err != nil {
		logFile.Close()
		return SessionStart{}, err
	}
	cmd.Dir = project
	cmd.Stdout, cmd.Stderr = logFile, logFile
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return SessionStart{}, fmt.Errorf("start eagent: %w", err)
	}
	logFile.Close()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.After(20 * time.Second)
	for {
		if raw, err := os.ReadFile(announce); err == nil && strings.TrimSpace(string(raw)) != "" {
			_ = os.Remove(announce)
			return SessionStart{ID: strings.TrimSpace(string(raw)), Host: "detached", Interactive: false,
				Message: "Started as a batch session in its own process; it runs until the work is done. Continue it later from eagent's web UI or with eagent -c."}, nil
		}
		select {
		case err := <-exited:
			return SessionStart{}, fmt.Errorf("eagent exited before starting a session (%v): %s", err, logTail(logPath))
		case <-ctx.Done():
			return SessionStart{}, ctx.Err()
		case <-deadline:
			return SessionStart{}, errors.New("the new eagent process did not report a session within 20 seconds; see " + logPath)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func logTail(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return "(no output)"
	}
	text := strings.TrimSpace(string(raw))
	if len(text) > 600 {
		text = "…" + text[len(text)-600:]
	}
	return text
}

// checkStartDir accepts an empty directory (the project root) or an absolute
// path to a directory a shell can start in.
func checkStartDir(dir string) error {
	if dir == "" {
		return nil
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("the start directory must be an absolute path (or ~/…)")
	}
	if err := relay.CheckDir(dir); err != nil {
		return fmt.Errorf("the start directory: %w", err)
	}
	return nil
}

// builtinOrder is the order a session tries the built-in agents in when no
// default is set (harness defaultProfile).
var builtinOrder = []string{"claude", "codex", "antigravity", "pi"}

// agentInstalled reports whether an agent's program is on this machine;
// tests replace it.
var agentInstalled = relay.Installed

// relayProfiles describes the agents a session started from the phone may
// relay to, for the app's agent picker: name, program, and a label.
func relayProfiles(project string) []map[string]any {
	// The configuration a phone-started session runs on: its host's, else
	// the project's.
	cfg := (&settings.Service{Project: project}).Runs()
	out := []map[string]any{}
	profiles := cfg.Relay.RelayProfiles()
	// The built-in agents in the order a session prefers them, then the
	// project's own profiles.
	names := []string{}
	for _, name := range append(append([]string{}, builtinOrder...), cfg.Relay.RelayProfileNames()...) {
		if _, ok := profiles[name]; ok && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	// The agent a session starts when it is not told which comes first, as
	// the harness picks it (relay.default, else the first installed): a
	// client that sends no choice gets it, and a picker that preselects the
	// first entry agrees.
	def := strings.TrimSpace(cfg.Relay.Default)
	if def == "" {
		for _, name := range names {
			if agentInstalled(profiles[name].Agent) {
				def = name
				break
			}
		}
	}
	if i := slices.Index(names, def); i > 0 {
		names = append([]string{names[i]}, append(names[:i:i], names[i+1:]...)...)
	}
	for _, name := range names {
		p := profiles[name]
		// What it runs when nothing is picked: the profile's model and
		// effort, else the agent's own configured ones.
		model, effort := relay.ProfileDefaults(p.Agent, p.Model, p.Effort)
		label := p.Label
		if p.Model == "" {
			label = relay.Label(p.Agent, project, model, effort)
		}
		out = append(out, map[string]any{"name": name, "agent": p.Agent, "label": label, "model": model, "effort": effort})
	}
	return out
}

// runningRelays lists the relays of this project's running sessions, for the
// app's "running now" list. A relay's terminal can outlive its session by
// days (the agent sits idle at its prompt); those are not "running now", so
// only relays whose eagent session is alive are listed. Only stable fields,
// so the published snapshot changes only when a relay starts, stops or exits.
func runningRelays(live []string) []map[string]any {
	out := []map[string]any{}
	alive := map[string]bool{}
	for _, sid := range live {
		alive[sid] = true
	}
	if len(alive) == 0 {
		return out
	}
	for _, h := range []relay.Host{relay.Tmux{}, relay.Screen{}} {
		if _, err := exec.LookPath(h.Name()); err != nil {
			continue
		}
		listed, _ := h.List()
		for _, l := range listed {
			session := relay.SessionOf(l.Name)
			if !alive[session] {
				continue
			}
			name := strings.TrimPrefix(strings.TrimPrefix(l.Name, relay.Prefix), session+"-")
			agent := relay.AgentOf(name)
			if agent == "" {
				agent = name
			}
			state := "running"
			if l.Dead {
				state = "exited"
			}
			item := map[string]any{"name": name, "target": l.Name, "session": session, "thread": "ext:eagent:" + session, "dir": l.Dir, "agent": agent, "state": state}
			if !l.Created.IsZero() {
				item["created"] = l.Created.UTC().Format(time.RFC3339)
			}
			out = append(out, item)
		}
	}
	return out
}

// projectDirectories lists where a new session may start: the project root,
// directories recent sessions moved to, the project's own subdirectories, and
// its siblings. Names starting with a dot and dependency trees are skipped.
func projectDirectories(project string) map[string]any {
	root, err := filepath.Abs(project)
	if err != nil {
		root = project
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	list := func(dir string, skip string) []string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return []string{}
		}
		out := []string{}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "target" || name == "__pycache__" {
				continue
			}
			full := filepath.Join(dir, name)
			if full == skip {
				continue
			}
			out = append(out, full)
			if len(out) >= 40 {
				break
			}
		}
		sort.Strings(out)
		return out
	}
	recent := []string{}
	seen := map[string]bool{root: true}
	if infos, err := store.List(store.Root(project)); err == nil {
		if len(infos) > 10 {
			infos = infos[len(infos)-10:]
		}
		for i := len(infos) - 1; i >= 0 && len(recent) < 10; i-- {
			for _, dir := range recentDirs(infos[i].Path) {
				if seen[dir] {
					continue
				}
				if st, err := os.Stat(dir); err == nil && st.IsDir() {
					seen[dir] = true
					recent = append(recent, dir)
				}
			}
		}
	}
	return map[string]any{"root": root, "recent": recent, "children": list(root, ""), "siblings": list(filepath.Dir(root), root)}
}

// recentDirs returns the directories a session moved to, newest first,
// reading only the lines that can hold a move.
func recentDirs(sessionPath string) []string {
	entries, err := os.ReadDir(sessionPath)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(sessionPath, e.Name()))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if !strings.Contains(line, `"cwd.change"`) {
				continue
			}
			var ev struct {
				Type  string `json:"type"`
				Actor string `json:"actor"`
				Task  string `json:"task"`
				Data  struct {
					Path string `json:"path"`
				} `json:"data"`
			}
			if json.Unmarshal([]byte(line), &ev) == nil && ev.Type == "cwd.change" && ev.Task == "" && ev.Data.Path != "" {
				out = append(out, ev.Data.Path)
			}
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
