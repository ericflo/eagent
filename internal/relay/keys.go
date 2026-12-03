package relay

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// KeyNames turns the keys a model or a person wrote into the names tmux's
// send-keys takes, so any key or chord a terminal program asks for can be
// pressed however it is written. tmux types an argument it does not know
// as a key name as text, so "alt+m" sent as it is would put five
// characters in the agent's input instead of pressing the chord. An item
// is one of:
//
//   - a key or chord: "alt+m", "Ctrl-C", "shift+tab", "esc", "pgup",
//     "⌥m", "^C", or as tmux names it ("M-m", "C-c", "BTab", "F5");
//   - a sequence of them, as a program's hint writes it: "ctrl+x ctrl+s",
//     "C-x C-s", "^X^S", "esc, then up": every part a key, or a single
//     character beside one ("ctrl+x s");
//   - anything else, which is typed as written ("yes", "--help", ":wq",
//     "/model"). Text and keys go as items of their own: [":wq", "Enter"].
func KeyNames(items []string) []string {
	var out []string
	for _, it := range items {
		if keys, ok := keySequence(it); ok {
			out = append(out, keys...)
			continue
		}
		out = append(out, it)
	}
	return out
}

// KeyName is the tmux name of one key or chord, or k as it is when it
// names no single key.
func KeyName(k string) string {
	if keys, ok := keyOf(strings.TrimSpace(k)); ok && len(keys) == 1 {
		return keys[0]
	}
	return k
}

// keySequence reads an item as keys: one token that names keys, or
// tokens split at spaces and commas that all do ("then" and "and" between
// them are words, not keys). A lone character counts only beside a named
// key, so "y n" stays text and "ctrl+x s" is two keys.
func keySequence(item string) ([]string, bool) {
	t := strings.TrimSpace(item)
	if t == "" {
		return nil, false
	}
	tokens := strings.FieldsFunc(t, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
	var keys []string
	named := false
	for i, tok := range tokens {
		if (tok == "then" || tok == "and") && i > 0 && i < len(tokens)-1 {
			continue
		}
		if utf8.RuneCountInString(tok) == 1 && keyNames[strings.ToLower(tok)] == "" && keySymbols[tok] == "" {
			if len(tokens) == 1 {
				return nil, false // one character is text to type
			}
			keys = append(keys, tok)
			continue
		}
		k, ok := keyOf(tok)
		if !ok {
			return nil, false
		}
		named = true
		keys = append(keys, k...)
	}
	if !named || len(keys) == 0 {
		return nil, false
	}
	return keys, true
}

// keyOf reads one token as keys: a name, a chord in any spelling, or a
// run of caret chords ("^X^S"). ok is false for a token that is not keys.
func keyOf(tok string) ([]string, bool) {
	if tok == "" {
		return nil, false
	}
	if name, ok := keyNames[strings.ToLower(tok)]; ok {
		return []string{name}, true
	}
	if name, ok := keySymbols[tok]; ok {
		return []string{name}, true
	}
	if tmuxChord(tok) {
		return []string{tok}, true // tmux's own: "M-M" is alt+shift+m there
	}
	if keys, ok := caretKeys(tok); ok {
		return keys, true
	}
	if name, ok := chordName(tok); ok {
		return []string{name}, true
	}
	return nil, false
}

// chordName reads "alt+m", "Ctrl-Shift-Tab", "⌃⌥x" or "option+enter" as
// tmux names the chord.
func chordName(tok string) (string, bool) {
	// The modifier symbols of Apple's menus, written before the key.
	for sym, word := range modifierSymbols {
		tok = strings.ReplaceAll(tok, sym, word+"+")
	}
	parts := splitChord(tok)
	if len(parts) < 2 {
		return "", false
	}
	var ctrl, alt, shift bool
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(p) {
		case "ctrl", "control", "ctl", "c", "ctr":
			ctrl = true
		case "alt", "meta", "option", "opt", "m":
			alt = true
		case "shift", "s":
			shift = true
		default:
			return "", false // not a chord: "foo-bar" is typed as written
		}
	}
	last := parts[len(parts)-1]
	key, ok := keyNames[strings.ToLower(last)]
	if !ok {
		key, ok = keySymbols[last]
	}
	switch {
	case ok:
	case utf8.RuneCountInString(last) == 1:
		key = last
		if !shift {
			// "alt+M" and "ctrl+C" mean the letter's key, as on a
			// keyboard: shift is said when it is meant.
			key = strings.ToLower(key)
		}
	default:
		return "", false
	}
	if shift {
		switch {
		case key == "Tab":
			key, shift = "BTab", false
		case utf8.RuneCountInString(key) == 1:
			key, shift = strings.ToUpper(key), false
		}
	}
	prefix := ""
	if ctrl {
		prefix += "C-"
	}
	if alt {
		prefix += "M-"
	}
	if shift {
		prefix += "S-"
	}
	return prefix + key, true
}

// caretKeys reads caret notation, one chord or a run of them: "^C" is
// ctrl+c, "^X^S" is ctrl+x then ctrl+s, "^[" is Escape.
func caretKeys(tok string) ([]string, bool) {
	if len(tok) < 2 || len(tok)%2 != 0 {
		return nil, false
	}
	var keys []string
	for i := 0; i < len(tok); i += 2 {
		c := tok[i+1]
		switch {
		case tok[i] != '^':
			return nil, false
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
			keys = append(keys, "C-"+strings.ToLower(string(c)))
		case c == '[':
			keys = append(keys, "Escape")
		case c == '?':
			keys = append(keys, "BSpace")
		case c == '@', c == '\\', c == ']', c == '^', c == '_':
			keys = append(keys, "C-"+string(c))
		default:
			return nil, false
		}
	}
	return keys, true
}

// tmuxChord reports a chord already spelled as tmux spells it: one or
// more of "C-", "M-" and "S-", then the key.
func tmuxChord(s string) bool {
	n := 0
	for len(s) > 2 && (s[0] == 'C' || s[0] == 'M' || s[0] == 'S') && s[1] == '-' {
		s, n = s[2:], n+1
	}
	return n > 0 && s != ""
}

// splitChord splits "alt+m", "ctrl-shift-tab" or "C-M-x" at its joins. A
// "+" or "-" at the end is the key itself ("ctrl++", "alt+-").
func splitChord(s string) []string {
	var parts []string
	start := 0
	for i := 0; i < len(s); i++ {
		if (s[i] == '+' || s[i] == '-') && i > start && i < len(s)-1 {
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// keyNames are the spellings of keys that are not a character, by their
// lowercase form, with the name tmux gives each.
var keyNames = func() map[string]string {
	m := map[string]string{
		"enter": "Enter", "return": "Enter", "ret": "Enter", "cr": "Enter",
		"escape": "Escape", "esc": "Escape",
		"tab": "Tab", "btab": "BTab", "backtab": "BTab",
		"space": "Space", "spc": "Space", "spacebar": "Space",
		"backspace": "BSpace", "bspace": "BSpace", "bs": "BSpace",
		"delete": "DC", "del": "DC", "dc": "DC",
		"insert": "IC", "ins": "IC", "ic": "IC",
		"up": "Up", "down": "Down", "left": "Left", "right": "Right",
		"arrowup": "Up", "arrowdown": "Down", "arrowleft": "Left", "arrowright": "Right",
		"home": "Home", "end": "End",
		"pageup": "PPage", "pgup": "PPage", "ppage": "PPage", "page_up": "PPage",
		"pagedown": "NPage", "pgdn": "NPage", "npage": "NPage", "page_down": "NPage",
	}
	for i := 1; i <= 24; i++ {
		n := strconv.Itoa(i)
		m["f"+n] = "F" + n
	}
	return m
}()

// keySymbols are the signs for keys that keyboards and menus print.
var keySymbols = map[string]string{
	"⏎": "Enter", "↵": "Enter", "↩": "Enter", "⌤": "Enter",
	"⎋": "Escape", "⇥": "Tab", "⇤": "BTab", "⌫": "BSpace", "⌦": "DC", "␣": "Space",
	"↑": "Up", "↓": "Down", "←": "Left", "→": "Right",
	"⇞": "PPage", "⇟": "NPage", "↖": "Home", "↘": "End",
}

// modifierSymbols are the signs for modifiers that Apple's menus print
// before a key, with the word chordName reads.
var modifierSymbols = map[string]string{"⌃": "ctrl", "⌥": "alt", "⇧": "shift"}

// screenKey is what GNU screen's stuff types for a key named as tmux
// names it (KeyNames), or the text itself when it names no key. A
// modifier on a cursor or editing key is sent as xterm sends it.
func screenKey(k string) string {
	if seq, ok := screenKeys[k]; ok {
		return seq
	}
	base, mods := k, 0
	for len(base) > 2 && base[1] == '-' {
		switch base[0] {
		case 'S':
			mods |= 1
		case 'M':
			mods |= 2
		case 'C':
			mods |= 4
		default:
			return k
		}
		base = base[2:]
	}
	if mods == 0 {
		return k
	}
	if final, ok := xtermModified[base]; ok {
		return "\x1b[1;" + strconv.Itoa(mods+1) + final
	}
	out := base
	if mods&1 != 0 && len(base) == 1 {
		out = strings.ToUpper(base)
	} else if seq, ok := screenKeys[base]; ok {
		out = seq
	}
	if mods&4 != 0 && len(base) == 1 {
		c := base[0]
		switch {
		case c|0x20 >= 'a' && c|0x20 <= 'z':
			out = string(rune(c | 0x20 - 'a' + 1))
		case c == '@' || c == ' ':
			out = "\x00"
		case c >= '[' && c <= '_':
			out = string(rune(c - '@'))
		}
	}
	if mods&2 != 0 {
		out = "\x1b" + out
	}
	return out
}

// xtermModified are the keys xterm sends with a modifier as CSI 1;m and
// a final letter.
var xtermModified = map[string]string{"Up": "A", "Down": "B", "Right": "C", "Left": "D", "Home": "H", "End": "F"}

var screenKeys = map[string]string{
	"Enter": "\r", "Escape": "\x1b", "Tab": "\t", "BTab": "\x1b[Z", "Space": " ", "BSpace": "\x7f",
	"Up": "\x1b[A", "Down": "\x1b[B", "Right": "\x1b[C", "Left": "\x1b[D",
	"Home": "\x1b[H", "End": "\x1b[F", "IC": "\x1b[2~", "DC": "\x1b[3~", "PPage": "\x1b[5~", "NPage": "\x1b[6~",
	"F1": "\x1bOP", "F2": "\x1bOQ", "F3": "\x1bOR", "F4": "\x1bOS",
	"F5": "\x1b[15~", "F6": "\x1b[17~", "F7": "\x1b[18~", "F8": "\x1b[19~",
	"F9": "\x1b[20~", "F10": "\x1b[21~", "F11": "\x1b[23~", "F12": "\x1b[24~",
}
