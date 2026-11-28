package relay

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/config"
)

// r18Installed puts programs on PATH that stand for the ones installed on
// the machine of whoever runs the tests (tmux, screen, the agents, git):
// each writes a line to the file returned when it runs. They are made
// under the temp directory, which is then moved elsewhere, so to the code
// they are not a test's stand-ins.
func r18Installed(t *testing.T) (ran func() string) {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "ran")
	for _, name := range []string{"tmux", "screen", "claude", "codex", "pi", "agy", "git"} {
		script := "#!/bin/sh\necho " + name + " \"$@\" >> " + log + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("EAGENT_LIVE_RELAY", "")
	return func() string {
		raw, _ := os.ReadFile(log)
		return string(raw)
	}
}

// A test binary runs nothing of the person running it: not tmux on the
// live socket, not screen among their own sessions, not an agent, its
// model list, its updater or its queue, and not git. (Tests that started a
// session through the real code started a real Claude on the live socket,
// signed in, with every run, and left it there.)
func TestATestBinaryRunsNothingOfThePersonRunningIt(t *testing.T) {
	ran := r18Installed(t)
	project := t.TempDir()
	for name, run := range map[string]func() error{
		"the live socket's sessions are listed": func() error { _, err := Tmux{}.List(); return err },
		"a session is started on the live socket": func() error {
			return Tmux{}.Start(Target("1", "claude"), project, []string{"claude"}, nil)
		},
		"a session on the live socket is ended": func() error { return Tmux{}.Kill(Target("1", "claude")) },
		"tmux's default server is asked": func() error {
			cmd, cancel := bounded(time.Second, "tmux", "-L", "default", "list-sessions")
			defer cancel()
			return cmd.Run()
		},
		"a socket is named by a path": func() error {
			cmd, cancel := bounded(time.Second, "tmux", "-L", "./eagent-r18-own", "list-sessions")
			defer cancel()
			return cmd.Run()
		},
		"screen starts a session": func() error { return Screen{}.Start(Target("1", "claude"), project, []string{"claude"}, nil) },
		"an agent is launched": func() error {
			_, _, err := Launch(Spec{Session: "1", Name: "claude", Dir: project, Profile: config.BuiltinRelayProfiles()["claude"]}, "", false)
			return err
		},
		"an agent is asked for its models": func() error { _, err := catalog(time.Second, nil, "pi", "--list-models"); return err },
		"an agent's updater is run":        func() error { _, err := Upgrade("claude"); return err },
		"Codex's queue is used": func() error {
			cmd, cancel := bounded(time.Second, "codex", "queue")
			defer cancel()
			return cmd.Run()
		},
		"git pulls": func() error {
			cmd, cancel := bounded(time.Second, "git", "-C", project, "pull")
			defer cancel()
			return cmd.Run()
		},
	} {
		if err := run(); err == nil || !strings.Contains(err.Error(), "a test binary does not run") {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, _ = Screen{}.List()
	if got := ran(); got != "" {
		t.Fatalf("programs of the machine were run:\n%s", got)
	}
	// Nor is the live socket's file removed (here a stand-in for it, in a
	// folder of the test's): with the file gone, the eagent that owns the
	// server starts another server and starts every agent again.
	sockets := filepath.Join(t.TempDir(), "tmux-"+strconv.Itoa(os.Getuid()))
	if err := os.MkdirAll(sockets, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sockets, liveSocket), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_TMPDIR", filepath.Dir(sockets))
	KillSocket(liveSocket)
	if _, err := os.Stat(filepath.Join(sockets, liveSocket)); err != nil {
		t.Fatalf("the live socket's file was removed: %v", err)
	}

	// What a test names as its own does run: tmux on its socket, screen in
	// its folder, and a real agent only when the run says it is a live one
	// (and then still not on the live socket).
	old := Socket
	Socket = "eagent-r18-own"
	defer func() { Socket = old }()
	_, _ = Tmux{}.List()
	t.Setenv("SCREENDIR", t.TempDir())
	_, _ = Screen{}.List()
	if got := ran(); !strings.Contains(got, "tmux -L eagent-r18-own list-sessions") || !strings.Contains(got, "screen -ls") {
		t.Fatalf("a test's own tmux socket and screen folder were not used:\n%s", got)
	}
	t.Setenv("EAGENT_LIVE_RELAY", "1")
	Socket = old
	if _, err := Upgrade("claude"); err != nil {
		t.Errorf("a live run could not run the agent: %v", err)
	}
	if _, err := (Tmux{}).List(); err == nil {
		t.Error("a live run reached the live socket")
	}
	if got := ran(); !strings.Contains(got, "claude update") || strings.Contains(got, "-L "+liveSocket+" ") {
		t.Fatalf("a live run:\n%s", got)
	}
}

// A test binary is not eagent: no agent's hook names it, and an agent
// whose hook would is prepared without one. (Claude ran a test binary
// named eagent.test as its hook at every start and stop, which ran that
// package's tests again, which started more Claudes.)
func TestATestBinaryIsNeverAnAgentsHook(t *testing.T) {
	if exe, err := Self(); err != ErrTestBinary {
		t.Fatalf("Self() = %q, %v", exe, err)
	}
	for _, agent := range []string{"claude", "antigravity", "codex", "pi"} {
		spec := Spec{Profile: config.BuiltinRelayProfiles()[agent]}
		if err := Prepare(&spec, t.TempDir()); err != nil {
			t.Fatalf("%s: %v", agent, err)
		}
		self, _ := os.Executable()
		argv := AgentByName(agent).command(spec.Profile, "0b8f6a52-6d1e-4c8e-9f55-3f2d8b8f1a11", false, spec.Hook)
		if all := strings.Join(argv, " "); strings.Contains(all, self) || strings.Contains(all, filepath.Base(self)) {
			t.Errorf("%s is started with this test binary on its command line: %q", agent, argv)
		}
		for path, content := range spec.Files {
			if strings.Contains(content, self) {
				t.Errorf("%s: %s names this test binary", agent, path)
			}
		}
	}
}

// Every program eagent starts is started in one of the places a test
// binary is kept out of (bounded, Self), and every connection it makes
// goes through the shared transport, which a test binary cannot leave the
// machine by. A new place fails here until it is one of them.
func TestProgramsAndConnectionsStartInTheGuardedPlaces(t *testing.T) {
	t.Parallel()
	starts := regexp.MustCompile(`\bexec\.Command(Context)?\(|\bos\.StartProcess\(|\bsyscall\.(Exec|ForkExec)\(|\bhttp\.(Get|Post|PostForm|Head)\(|\bhttp\.DefaultClient\b|\bnet\.Dial\w*\(|&?\bnet\.Dialer\{|&?\bhttp\.Transport\{|&?\bhttp\.Client\{`)
	allowed := map[string]string{
		"internal/relay/host.go:exec.CommandContext(":         "bounded itself",
		"internal/netx/netx.go:net.Dialer{":                   "the shared transport's own dialer, behind its check",
		"internal/integration/session_start.go:exec.Command(": "the path is Self's",
		"cmd/eagent/relays.go:exec.Command(":                  "attaches to a session List found, by the host's own command",
		"internal/harness/phone.go:exec.CommandContext(":      "git rev-parse in the project, read-only",
	}
	root := filepath.Join("..", "..")
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			for n, line := range strings.Split(string(raw), "\n") {
				if code, _, _ := strings.Cut(line, "//"); starts.MatchString(code) {
					what := strings.TrimPrefix(starts.FindString(code), "&")
					if strings.HasPrefix(what, "http.Client{") && strings.Contains(code, "netx.Transport()") {
						continue
					}
					if _, ok := allowed[filepath.ToSlash(rel)+":"+what]; !ok {
						t.Errorf("%s:%d starts a program or makes a connection outside the guarded places: %s", rel, n+1, strings.TrimSpace(line))
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
