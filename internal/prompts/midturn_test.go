package prompts

import (
	"strings"
	"testing"
)

// eagent is told that a long message from the agent mid-turn reaches a
// phone user in full (so it gives the short version), and to put a
// question the agent asks while it keeps working to the user then.
func TestEagentIsToldAboutLongMessagesAndQuestionsMidTurn(t *testing.T) {
	set, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const full = "reaches the user in full as a message of its own, folded under yours, as its report does"
	const ask = "If it asks the user something or offers choices and keeps working, ask with `ask_user` then"
	phone := set.Render("EAGENT.md", EagentData{Project: "/p", Phone: "The user reads this on their phone."})
	terminal := set.Render("EAGENT.md", EagentData{Project: "/p", Interactive: true})
	if !strings.Contains(phone, full) || !strings.Contains(phone, ask) {
		t.Errorf("a session on the phone is not told:\n%s", phone)
	}
	if strings.Contains(terminal, full) || !strings.Contains(terminal, ask) {
		t.Errorf("a session at a terminal: told of the phone's message %v, told to ask %v", strings.Contains(terminal, full), strings.Contains(terminal, ask))
	}
	const textOnly = "never image attachments"
	const foldedPaths = "the folded report carries only paths as text"
	if !strings.Contains(phone, textOnly) || !strings.Contains(phone, foldedPaths) {
		t.Errorf("a session on the phone is not told the folded report carries text/paths only:\n%s", phone)
	}
	if strings.Contains(terminal, textOnly) || strings.Contains(terminal, foldedPaths) {
		t.Errorf("a session at a terminal should not be told about the phone's folded report")
	}
}
