package relay

import (
	"strings"
	"testing"
	"time"
)

// A key is written the way the model or the user writes it, and reaches
// tmux as tmux names it. Anything that is not a key stays text.
func TestKeyNameTakesTheSpellingsPeopleUse(t *testing.T) {
	for in, want := range map[string]string{
		// The chord the model sent as text, in its spellings.
		"alt+m": "M-m", "Alt+M": "M-m", "ALT-m": "M-m", "option+m": "M-m", "meta+m": "M-m", "m-m": "M-m",
		"ctrl+c": "C-c", "Ctrl-C": "C-c", "control+c": "C-c", "c-c": "C-c", "ctrl+alt+x": "C-M-x",
		"shift+tab": "BTab", "Shift+Tab": "BTab", "shift+a": "A", "shift+up": "S-Up", "alt+enter": "M-Enter",
		"ctrl++": "C-+", "alt+-": "M--",
		// Names.
		"enter": "Enter", "Return": "Enter", "esc": "Escape", "ESC": "Escape", "up": "Up", "DOWN": "Down",
		"left": "Left", "pgup": "PPage", "PageDown": "NPage", "backspace": "BSpace", "delete": "DC", "f5": "F5", "space": "Space",
		// tmux's own spellings pass as they are; "M-M" is alt+shift+m.
		"Enter": "Enter", "C-c": "C-c", "M-m": "M-m", "M-M": "M-M", "C-M-x": "C-M-x", "S-Up": "S-Up", "BTab": "BTab", "F12": "F12",
		// Text.
		"yes": "yes", "--help": "--help", "foo-bar": "foo-bar", "e-mail": "e-mail", "ctrl+foo": "ctrl+foo",
		"c-section": "c-section", "a+b": "a+b", "-": "-", "+": "+", "1": "1", "": "", "/model sonnet": "/model sonnet",
	} {
		if got := KeyName(in); got != want {
			t.Errorf("KeyName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A program's hint names a sequence of chords in one breath, as Claude
// Code's "ctrl+x ctrl+s to send now" does; the model passes it as one item.
// Each part is pressed in turn. What is not all keys is typed as text.
func TestKeyNamesPressesASequenceWrittenAsOneItem(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{"ctrl+x ctrl+s"}, "C-x|C-s"},
		{[]string{"Ctrl+X Ctrl+S"}, "C-x|C-s"},
		{[]string{"C-x C-s"}, "C-x|C-s"},
		{[]string{"^X^S"}, "C-x|C-s"},
		{[]string{"ctrl+x, ctrl+s"}, "C-x|C-s"},
		{[]string{"ctrl+x then ctrl+s"}, "C-x|C-s"},
		{[]string{"ctrl+x s"}, "C-x|s"},
		{[]string{"esc", "esc"}, "Escape|Escape"},
		{[]string{"down down enter"}, "Down|Down|Enter"},
		{[]string{"⌃⌥x", "⇧⇥", "⏎", "↑"}, "C-M-x|BTab|Enter|Up"},
		{[]string{"^C", "^["}, "C-c|Escape"},
		{[]string{":wq", "Enter"}, ":wq|Enter"},
		{[]string{"alt+m"}, "M-m"},
		// Text.
		{[]string{"y n"}, "y n"},
		{[]string{"q"}, "q"},
		{[]string{"yes, please"}, "yes, please"},
		{[]string{"esc then :wq"}, "esc then :wq"},
		{[]string{"use ctrl+x ctrl+s to send now"}, "use ctrl+x ctrl+s to send now"},
		{[]string{"/model sonnet high"}, "/model sonnet high"},
	} {
		if got := strings.Join(KeyNames(c.in), "|"); got != c.want {
			t.Errorf("KeyNames(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// GNU screen types bytes, not key names: each name, with its modifiers,
// becomes the bytes a terminal sends for it.
func TestScreenTypesTheBytesOfANamedKey(t *testing.T) {
	for in, want := range map[string]string{
		"Enter": "\r", "Escape": "\x1b", "C-c": "\x03", "C-a": "\x01", "M-m": "\x1bm", "M-Enter": "\x1b\r",
		"BTab": "\x1b[Z", "Up": "\x1b[A", "C-[": "\x1b", "hello": "hello",
		"S-Up": "\x1b[1;2A", "C-Left": "\x1b[1;5D", "C-M-x": "\x1b\x18", "M-M": "\x1bM", "ctrl+x": "\x18",
	} {
		if got := screenKey(KeyName(in)); got != want {
			t.Errorf("screenKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// What the user asked for in thread 1796259298185: "use alt+m to send
// those last messages sooner". The model sent "alt+m", tmux typed the five
// characters into Antigravity's input box, and the model told the user it
// cannot press a chord at all. The seat presses it.
func TestASeatPressesAnAltChordWrittenAsPeopleWriteIt(t *testing.T) {
	privateTmux(t, "keys")
	host := Tmux{}
	name := Target("1", "keys")
	// Flow control off, as an agent's raw-mode terminal has it: ^S would
	// otherwise stop the output.
	if err := host.Start(name, t.TempDir(), []string{"sh", "-c", "stty -ixon; exec cat -v"}, nil); err != nil {
		t.Fatal(err)
	}
	s := &Seat{host: host, target: name}
	time.Sleep(200 * time.Millisecond)
	if err := s.Keys("alt+m", "ctrl+a", "shift+tab", "up", "^X^S", "typed"); err != nil {
		t.Fatal(err)
	}
	var screen string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		screen, _ = host.Capture(name, 0)
		if strings.Contains(screen, "typed") {
			break
		}
	}
	// cat -v shows ESC as ^[ and ctrl+a as ^A.
	if !strings.Contains(screen, "^[m^A^[[Z^[[A^X^Styped") {
		t.Fatalf("the terminal got %q, want alt+m, ctrl+a, shift+tab, up, ctrl+x and ctrl+s pressed, then the text", strings.TrimSpace(screen))
	}
	if strings.Contains(screen, "alt+m") {
		t.Fatal("alt+m was typed as text")
	}
}
