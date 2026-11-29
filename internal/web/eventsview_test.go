package web

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/store"
	webstatic "github.com/ericflo/eagent/internal/web/static"
)

// viewSession writes a session whose log holds what a long one does: the
// conversation, eagent's own calls and what its tools answered, a task's
// events, and long words in each.
func viewSession(t *testing.T, project string) (store.Info, *store.Session) {
	t.Helper()
	sess := newSession(t, project)
	long := strings.Repeat("word ", 1000) // 5000 characters
	for _, ev := range []event.Event{
		event.New(event.SessionStart, event.ActorHarness, event.SessionStartData{Session: sess.ID, Cwd: project}),
		event.New(event.UserMessage, "user", event.UserMessageData{Text: "start " + long}),
		event.New(event.TurnStart, event.ActorEagent, map[string]any{"reason": "user message"}),
		event.New(event.Assistant, event.ActorEagent, event.AssistantData{Model: "m", Text: "thinking " + long, Usage: event.Usage{Input: 1200, Output: 30, Cached: 900}, ElapsedMS: 2100}),
		event.New(event.ToolResult, event.ActorEagent, event.ToolResultData{Name: "bash", Output: long}),
		event.New(event.ToolResult, event.ActorEagent, event.ToolResultData{Name: "view_image", Output: long, Images: []event.Attachment{{Path: "attachments/a.png", Name: "a.png", ContentType: "image/png", Kind: "image"}}}),
		event.New("note", event.ActorEagent, map[string]any{"text": "noted " + long}),
		event.New(event.CwdChange, event.ActorEagent, event.CwdChangeData{Path: "/tmp/elsewhere"}).WithTask("t1"),
		event.New(event.Assistant, "task", event.AssistantData{Model: "m", Text: "a task's call", Usage: event.Usage{Input: 5}}).WithTask("t1"),
		event.New(event.RelaySend, event.ActorEagent, event.RelaySendData{Name: "claude", ID: "s1", From: "user", Mode: "queue", Text: "to the agent " + long}),
		event.New(event.RelayTurn, event.ActorHarness, event.RelayTurnData{Name: "claude", Text: "report " + long, DurationMS: 4000, Tools: 3}),
		event.New("narrator.message", event.ActorEagent, map[string]any{"text": "Done. " + long}),
		event.New(event.TurnEnd, event.ActorEagent, map[string]any{"reason": "yield"}),
	} {
		if _, err := sess.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	info, err := store.Resolve(store.Root(project), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	return info, sess
}

func viewPage(t *testing.T, s *Server, path string) eventsPage {
	t.Helper()
	w := do(s, "GET", path, nil, nil)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	var page eventsPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return page
}

func viewTypes(page eventsPage) []string {
	var out []string
	for _, ev := range page.Events {
		out = append(out, ev.Type)
	}
	return out
}

func viewText(t *testing.T, ev EventView, key string) string {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(ev.Data, &d); err != nil {
		t.Fatalf("#%d %s: %v", ev.Seq, ev.Type, err)
	}
	text, _ := d[key].(string)
	return text
}

// The chat is sent what it draws: the conversation and the notices, and
// with activity the rows between. eagent's own calls and what its tools
// answered, most of a long log, stay on the server; the stream is followed
// from the end of the log, not from the last event sent.
func TestTheChatViewSendsWhatTheChatDrawsAndSaysWhereTheLogEnds(t *testing.T) {
	s, project := newTestServer(t)
	info, sess := viewSession(t, project)
	defer sess.Close()

	page := viewPage(t, s, "/api/sessions/"+info.ID+"/events?view=chat")
	want := []string{"session.start", "user.message", "relay.send", "relay.turn", "narrator.message"}
	if got := viewTypes(page); !reflect.DeepEqual(got, want) {
		t.Fatalf("chat view:\n got %v\nwant %v", got, want)
	}
	if page.Total != 13 || page.LastSeq != 13 {
		t.Fatalf("the log has 13 events ending at #13; the view says %d ending at #%d", page.Total, page.LastSeq)
	}
	for _, ev := range page.Events {
		switch ev.Type {
		case "user.message", "relay.turn", "narrator.message":
			// The words of the conversation are whole.
			if got := len(viewText(t, ev, "text")); got < 5000 || ev.Cut {
				t.Fatalf("%s arrived cut: %d characters, cut=%v", ev.Type, got, ev.Cut)
			}
		case "relay.send":
			// Looked up for a receipt, drawn only as a row of activity.
			if got := viewText(t, ev, "text"); len([]rune(got)) != 2001 || !ev.Cut {
				t.Fatalf("relay.send: %d characters, cut=%v; want its head and cut", len([]rune(got)), ev.Cut)
			}
		}
		if ev.File == "" || ev.Line == 0 {
			t.Fatalf("#%d has no place in the log: %q:%d", ev.Seq, ev.File, ev.Line)
		}
	}

	page = viewPage(t, s, "/api/sessions/"+info.ID+"/events?view=chat&activity=1")
	want = []string{"session.start", "user.message", "tool.result", "note", "relay.send", "relay.turn", "narrator.message"}
	if got := viewTypes(page); !reflect.DeepEqual(got, want) {
		t.Fatalf("chat view with activity:\n got %v\nwant %v", got, want)
	}
	for _, ev := range page.Events {
		switch ev.Type {
		case "tool.result":
			// Only an answer that brought pictures is drawn, for them.
			if !strings.Contains(string(ev.Data), "a.png") || len(ev.Data) > 3000 {
				t.Fatalf("the tool result with a picture: %d bytes: %.200s", len(ev.Data), ev.Data)
			}
		case "note":
			if !ev.Cut || len(ev.Data) > 3000 {
				t.Fatalf("a long note arrived whole: %d bytes, cut=%v", len(ev.Data), ev.Cut)
			}
			// Opening its row reads it whole.
			w := do(s, "GET", fmt.Sprintf("/api/sessions/%s/events/%d", info.ID, ev.Seq), nil, nil)
			var whole EventView
			if err := json.Unmarshal(w.Body.Bytes(), &whole); err != nil || w.Code != 200 {
				t.Fatalf("the note whole: %d %v", w.Code, err)
			}
			if got := len(viewText(t, whole, "text")); got < 5000 || whole.Cut {
				t.Fatalf("the note read by its number: %d characters, cut=%v", got, whole.Cut)
			}
		}
	}
}

// A page of the timeline is a few hundred rows however long the log, each
// cut to what a row shows; the filter is the server's; the next page is
// asked for by where this one ended, in either order.
func TestATimelinePageIsFilteredCutAndFollowedByTheNext(t *testing.T) {
	s, project := newTestServer(t)
	sess := newSession(t, project)
	defer sess.Close()
	for i := 1; i <= 25; i++ {
		actor, typ, data := event.ActorEagent, "note", map[string]any{"text": fmt.Sprintf("step %d", i)}
		if i%5 == 0 {
			actor, typ, data = "user", event.UserMessage, map[string]any{"text": fmt.Sprintf("Please DEPLOY number %d %s", i, strings.Repeat("x", 3000))}
		}
		if _, err := sess.Append(event.New(typ, actor, data)); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/sessions/" + sess.ID + "/events?view=timeline&limit=10"
	seqs := func(page eventsPage) []int64 {
		var out []int64
		for _, ev := range page.Events {
			out = append(out, ev.Seq)
		}
		return out
	}
	first := viewPage(t, s, base)
	if got := seqs(first); !reflect.DeepEqual(got, []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}) || first.Next != 10 || first.Total != 25 || first.Matched != 25 {
		t.Fatalf("first page: %v next=%d total=%d matched=%d", got, first.Next, first.Total, first.Matched)
	}
	if !reflect.DeepEqual(first.Actors, []string{"eagent", "user"}) {
		t.Fatalf("actors: %v", first.Actors)
	}
	if ev := first.Events[4]; !ev.Cut || len(ev.Data) > 600 {
		t.Fatalf("a long event in a row: %d bytes, cut=%v", len(ev.Data), ev.Cut)
	}
	second := viewPage(t, s, base+"&from=10")
	third := viewPage(t, s, base+"&from=20")
	if got := seqs(second); !reflect.DeepEqual(got, []int64{11, 12, 13, 14, 15, 16, 17, 18, 19, 20}) || second.Next != 20 {
		t.Fatalf("second page: %v next=%d", got, second.Next)
	}
	if got := seqs(third); !reflect.DeepEqual(got, []int64{21, 22, 23, 24, 25}) || third.Next != 0 {
		t.Fatalf("last page: %v next=%d", got, third.Next)
	}
	newest := viewPage(t, s, base+"&order=desc")
	if got := seqs(newest); !reflect.DeepEqual(got, []int64{25, 24, 23, 22, 21, 20, 19, 18, 17, 16}) || newest.Next != 16 {
		t.Fatalf("newest first: %v next=%d", got, newest.Next)
	}
	if got := seqs(viewPage(t, s, base+"&order=desc&from=6")); !reflect.DeepEqual(got, []int64{5, 4, 3, 2, 1}) {
		t.Fatalf("newest first, last page: %v", got)
	}
	// The words are looked for in the data as written, whatever their case.
	found := viewPage(t, s, base+"&q=deploy+number")
	if got := seqs(found); !reflect.DeepEqual(got, []int64{5, 10, 15, 20, 25}) || found.Matched != 5 || found.Total != 25 {
		t.Fatalf("search: %v matched=%d total=%d", got, found.Matched, found.Total)
	}
	if got := seqs(viewPage(t, s, base+"&actor=user&from=10")); !reflect.DeepEqual(got, []int64{15, 20, 25}) {
		t.Fatalf("by actor, after #10: %v", got)
	}
	if got := seqs(viewPage(t, s, base+"&q=user.message&actor=eagent")); len(got) != 0 {
		t.Fatalf("a type no event of that actor has: %v", got)
	}
	if w := do(s, "GET", "/api/sessions/"+sess.ID+"/events/99", nil, nil); w.Code != 404 {
		t.Fatalf("an event that is not there: %d %s", w.Code, w.Body)
	}
	if w := do(s, "GET", "/api/sessions/"+sess.ID+"/events?view=everything", nil, nil); w.Code != 400 {
		t.Fatalf("a view that is not one: %d %s", w.Code, w.Body)
	}
	// Without a view the listing is what it always was: whole events.
	w := do(s, "GET", "/api/sessions/"+sess.ID+"/events?after=4&limit=1", nil, nil)
	var plain []EventView
	if err := json.Unmarshal(w.Body.Bytes(), &plain); err != nil || len(plain) != 1 || plain[0].Seq != 5 || len(plain[0].Data) < 3000 || plain[0].Cut {
		t.Fatalf("the plain listing: %d %v %.120s", w.Code, err, w.Body)
	}
}

// The Usage tab is sent the numbers it charts and none of the words.
func TestTheUsageViewKeepsTheNumbersAndLeavesTheWords(t *testing.T) {
	s, project := newTestServer(t)
	info, sess := viewSession(t, project)
	defer sess.Close()
	w := do(s, "GET", "/api/sessions/"+info.ID+"/events?view=usage", nil, nil)
	if w.Code != 200 || w.Body.Len() > 4000 {
		t.Fatalf("usage view: %d, %d bytes", w.Code, w.Body.Len())
	}
	page := viewPage(t, s, "/api/sessions/"+info.ID+"/events?view=usage")
	want := []string{"session.start", "turn.start", "assistant", "relay.turn", "turn.end"}
	if got := viewTypes(page); !reflect.DeepEqual(got, want) {
		t.Fatalf("usage view:\n got %v\nwant %v", got, want)
	}
	for _, ev := range page.Events {
		switch ev.Type {
		case "assistant":
			var d event.AssistantData
			if err := json.Unmarshal(ev.Data, &d); err != nil || d.Usage.Input != 1200 || d.Usage.Cached != 900 || d.ElapsedMS != 2100 || d.Text != "" {
				t.Fatalf("eagent's call: %v %s", err, ev.Data)
			}
		case "relay.turn":
			var d event.RelayTurnData
			if err := json.Unmarshal(ev.Data, &d); err != nil || d.Name != "claude" || d.DurationMS != 4000 || d.Tools != 3 || d.Text != "" {
				t.Fatalf("the agent's turn: %v %s", err, ev.Data)
			}
		}
	}
}

// The session list folds a log once, and again only when its files have
// changed: it is asked for every few seconds by every open page, and a
// project's logs run to hundreds of megabytes.
func TestTheSessionListFoldsALogOnceAndAgainWhenItGrows(t *testing.T) {
	s, project := newTestServer(t)
	info, sess := viewSession(t, project)
	defer sess.Close()
	list := func() SessionSummary {
		t.Helper()
		w := do(s, "GET", "/api/sessions", nil, nil)
		var out []SessionSummary
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out) != 1 {
			t.Fatalf("list: %d %v %s", w.Code, err, w.Body)
		}
		return out[0]
	}
	folded := func() time.Time {
		s.sums.mu.Lock()
		defer s.sums.mu.Unlock()
		return s.sums.by[info.Path].at
	}
	first := list()
	at := folded()
	if first.Events != 13 || at.IsZero() || !strings.HasPrefix(first.FirstMessage, "start word") {
		t.Fatalf("first listing: %d events, folded at %v, %q", first.Events, at, first.FirstMessage)
	}
	if again := list(); !folded().Equal(at) || again.Events != 13 {
		t.Fatalf("an unchanged log was folded again (%v then %v)", at, folded())
	}
	if _, err := sess.Append(event.New("narrator.message", event.ActorEagent, map[string]any{"text": "one more"})); err != nil {
		t.Fatal(err)
	}
	if grown := list(); grown.Events != 14 || folded().Equal(at) {
		t.Fatalf("a log that grew kept its old line: %d events", grown.Events)
	}
	// A session that is gone is forgotten.
	_ = sess.Close()
	if err := os.RemoveAll(info.Path); err != nil {
		t.Fatal(err)
	}
	w := do(s, "GET", "/api/sessions", nil, nil)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("list after the session went: %s", w.Body)
	}
	s.sums.mu.Lock()
	left := len(s.sums.by)
	s.sums.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d lines kept for sessions that are gone", left)
	}
}

// Opening a session asks for its detail, its chat and its stream one after
// another: the log is read once for them, again when it has grown, and let
// go when nobody has asked for a while.
func TestTheLogReadLastServesTheRequestsOfAClickAndIsLetGo(t *testing.T) {
	old := logKept
	logKept = 40 * time.Millisecond
	t.Cleanup(func() { logKept = old })
	s, project := newTestServer(t)
	info, sess := viewSession(t, project)
	defer sess.Close()
	a, err := s.readLog(info)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.readLog(info)
	if len(a) != 13 || &a[0] != &b[0] {
		t.Fatalf("the second request read the log again (%d events)", len(a))
	}
	if _, err := sess.Append(event.New("narrator.message", event.ActorEagent, map[string]any{"text": "one more"})); err != nil {
		t.Fatal(err)
	}
	c, _ := s.readLog(info)
	if len(c) != 14 {
		t.Fatalf("a log that grew was served as it was: %d events", len(c))
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.logs.mu.Lock()
		kept := s.logs.evs != nil
		s.logs.mu.Unlock()
		if !kept {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the log was never let go")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if d, err := s.readLog(info); err != nil || len(d) != 14 {
		t.Fatalf("read after it was let go: %d %v", len(d), err)
	}
}

// A stream opened at the end of a log sends only what follows, with each
// event's place in its file, and never half a line.
func TestAStreamOpenedAtTheEndOfALogSendsOnlyWhatFollows(t *testing.T) {
	s, project := newTestServer(t)
	_ = s
	info, sess := viewSession(t, project)
	defer sess.Close()
	tail := newTailer(info.Path, 13)
	if got := tail.next(); len(got) != 0 {
		t.Fatalf("a stream at the end of the log replayed %d events", len(got))
	}
	if _, err := sess.Append(event.New("narrator.message", event.ActorEagent, map[string]any{"text": "after"})); err != nil {
		t.Fatal(err)
	}
	got := tail.next()
	if len(got) != 1 || got[0].Seq != 14 || got[0].Source.Line != 14 || got[0].Source.File == "" {
		t.Fatalf("what followed: %+v", got)
	}
	if got := tail.next(); len(got) != 0 {
		t.Fatalf("sent twice: %+v", got)
	}
	// From the start it is the whole log, in order.
	all := newTailer(info.Path, 0).next()
	if len(all) != 14 || all[0].Seq != 1 || all[13].Source.Line != 14 {
		t.Fatalf("from the start: %d events", len(all))
	}
	// A line still being written is left for the next look.
	files, _ := filepath.Glob(filepath.Join(info.Path, "*.jsonl"))
	sort.Strings(files)
	f, err := os.OpenFile(files[len(files)-1], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	line := `{"seq":15,"ts":"2026-01-02T03:04:05Z","type":"note","actor":"eagent","data":{"text":"torn"}}`
	if _, err := f.WriteString(line[:40]); err != nil {
		t.Fatal(err)
	}
	if got := tail.next(); len(got) != 0 {
		t.Fatalf("half a line was sent: %+v", got)
	}
	if _, err := f.WriteString(line[40:] + "\n"); err != nil {
		t.Fatal(err)
	}
	if got := tail.next(); len(got) != 1 || got[0].Seq != 15 || got[0].Source.Line != 15 {
		t.Fatalf("the line once whole: %+v", got)
	}
	for line, want := range map[string]int64{`{"seq":7,"ts":"x"}`: 7, `{"seq":150960,"type":"a"}`: 150960} {
		if got, ok := leadingSeq([]byte(line)); !ok || got != want {
			t.Fatalf("leadingSeq(%s) = %d, %v", line, got, ok)
		}
	}
	for _, line := range []string{`{"ts":"x","seq":7}`, `{"seq":}`, `{"seq":7}`, `{"seq":"7",`, ``} {
		if got, ok := leadingSeq([]byte(line)); ok {
			t.Fatalf("leadingSeq(%s) = %d: only a line the store wrote is passed over unread", line, got)
		}
	}
}

// Cutting an event's data keeps its shape and its short values, and leaves
// short data alone.
func TestCuttingAnEventKeepsItsShape(t *testing.T) {
	short := json.RawMessage(`{"text":"hello","n":1}`)
	if got, cut := clipData(short, 320); cut || string(got) != string(short) {
		t.Fatalf("short data was touched: %s", got)
	}
	long := json.RawMessage(`{"id":"q1","n":12345678901234567890,"text":"` + strings.Repeat("é", 500) + `","list":[` + strings.TrimSuffix(strings.Repeat(`"x",`, 80), ",") + `],"in":{"deep":"` + strings.Repeat("y", 400) + `","ok":true}}`)
	got, cut := clipData(long, 100)
	var d struct {
		ID   string      `json:"id"`
		N    json.Number `json:"n"`
		Text string      `json:"text"`
		List []string    `json:"list"`
		In   struct {
			Deep string `json:"deep"`
			OK   bool   `json:"ok"`
		} `json:"in"`
	}
	if err := json.Unmarshal(got, &d); err != nil || !cut {
		t.Fatalf("cut=%v err=%v: %s", cut, err, got)
	}
	if d.ID != "q1" || d.N != "12345678901234567890" || !d.In.OK || len(d.List) != 50 {
		t.Fatalf("short values changed: %+v", d)
	}
	if []rune(d.Text)[100] != '…' || len([]rune(d.Text)) != 101 || len([]rune(d.In.Deep)) != 101 {
		t.Fatalf("long strings: %d and %d characters", len([]rune(d.Text)), len([]rune(d.In.Deep)))
	}
	if got, cut := clipData(json.RawMessage(strings.Repeat("{", 400)), 100); cut || len(got) != 400 {
		t.Fatalf("data that does not parse is sent as it is")
	}
}

// The page and the server name the same events for the chat, and every
// event the chat draws is among them: one the server did not send would
// never be drawn.
func TestThePageAndTheServerAgreeOnWhatTheChatDraws(t *testing.T) {
	src, err := webstatic.Files.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	page := func(name string) map[string]bool {
		m := regexp.MustCompile(`const ` + name + ` = new Set\('([^']*)'\.split\(' '\)\);`).FindSubmatch(src)
		if m == nil {
			t.Fatalf("app.js has no %s", name)
		}
		return typeSet(string(m[1]))
	}
	core, activity := page("CHAT_CORE"), page("CHAT_ACTIVITY")
	if !reflect.DeepEqual(core, chatCore) {
		t.Fatalf("CHAT_CORE in app.js and chatCore in eventsview.go differ:\n%v\n%v", core, chatCore)
	}
	if !reflect.DeepEqual(activity, chatActivity) {
		t.Fatalf("CHAT_ACTIVITY in app.js and chatActivity in eventsview.go differ:\n%v\n%v", activity, chatActivity)
	}
	body := regexp.MustCompile(`(?s)\nfunction chatNode\(ev\) \{.*?\n\}\n`).Find(src)
	if body == nil {
		t.Fatal("app.js has no chatNode")
	}
	for _, m := range regexp.MustCompile(`case '([a-z.]+)':`).FindAllSubmatch(body, -1) {
		typ := string(m[1])
		if typ == "proc.pid" { // named to say it draws nothing
			continue
		}
		if !core[typ] && !activity[typ] {
			t.Errorf("the chat draws %s, which the server does not send it", typ)
		}
	}
	for typ := range chatWhole {
		if !core[typ] && !activity[typ] {
			t.Errorf("%s is sent whole but is not sent", typ)
		}
	}
}
