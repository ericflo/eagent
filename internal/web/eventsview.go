package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/projection"
	"github.com/ericflo/eagent/internal/prompts"
	"github.com/ericflo/eagent/internal/state"
	"github.com/ericflo/eagent/internal/store"
)

// A session's log can run to a hundred megabytes and a hundred thousand
// events, nearly all of them eagent's own calls and what its tools
// answered. The page never needs them all at once. It asks for what it is
// about to draw (view=chat, view=usage, a page of view=timeline) and reads
// one event whole when a row is opened; the server reads a log once for the
// requests a click makes, and folds a session for the list only when its
// files have changed.

// logKey is what a session's files measured when they were read: a log
// that still measures the same has not changed.
type logKey struct {
	size int64
	mod  time.Time
	subs int
}

func keyOf(info store.Info) logKey {
	return logKey{size: info.Size, mod: info.Modified, subs: info.Subsessions}
}

// logCache keeps the events of the session read last, for the handful of
// requests that opening it makes one after another. It is let go a minute
// after its last use.
type logCache struct {
	mu   sync.Mutex
	path string
	key  logKey
	evs  []event.Event
	drop *time.Timer
}

// logKept is how long a read log is kept after its last use. A variable so
// that a test need not wait it out.
var logKept = time.Minute

// readLog reads a session's events, from the copy kept if its files have
// not changed since. The events are shared: callers do not change them.
func (s *Server) readLog(info store.Info) ([]event.Event, error) {
	c := &s.logs
	c.mu.Lock()
	defer c.mu.Unlock()
	info = store.Refresh(info)
	key := keyOf(info)
	if c.evs == nil || c.path != info.Path || c.key != key {
		evs, err := store.Read(info.Path)
		if err != nil {
			return nil, err
		}
		c.path, c.key, c.evs = info.Path, key, evs
	}
	if c.drop != nil {
		c.drop.Stop()
	}
	path := info.Path
	c.drop = time.AfterFunc(logKept, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.path == path {
			c.path, c.evs = "", nil
		}
	})
	return c.evs, nil
}

// listed is what the session list shows of one session, kept while its
// files measure the same: the folded summary, and the three things the
// running status is worked out from.
type listed struct {
	key      logKey
	sum      SessionSummary
	question bool
	ended    bool
	idle     bool
	at       time.Time     // when it was folded
	cost     time.Duration // how long that took
}

// foldShare bounds what the list spends folding a session that keeps
// growing: a log is folded again only once this many times its last fold
// has passed. A running session of a hundred megabytes takes most of a
// second to fold, and the list is asked for every few seconds by every
// open page; its line is then some seconds behind, and the page that has
// it open follows its stream, not the list.
const foldShare = 10

// foldCheap is the fold below which a session is simply folded again: the
// bound is for the long logs.
const foldCheap = 50 * time.Millisecond

type listCache struct {
	mu  sync.Mutex
	by  map[string]listed
	big sync.Mutex // one large log is folded at a time
}

// bigLog is the size from which logs are folded one at a time: several at
// once would hold several of them in memory.
const bigLog = 24 << 20

// listSummary is a session's line in the list. Folding a log is the
// costly part (the whole of it is read), so it is done once for as long as
// the files measure the same; what depends on the moment (is it running,
// is eagent busy) is worked out each time.
func (s *Server) listSummary(info store.Info) (SessionSummary, error) {
	c := &s.sums
	key := keyOf(info)
	c.mu.Lock()
	e, ok := c.by[info.Path]
	c.mu.Unlock()
	if ok && e.key != key && e.cost >= foldCheap && time.Since(e.at) < foldShare*e.cost {
		// Grown since it was folded, too recently to fold again: the
		// line as folded, with what the files measure now.
		e.sum.Modified, e.sum.Size, e.sum.Subsessions = info.Modified, info.Size, info.Subsessions
	} else if !ok || e.key != key {
		began := time.Now()
		if info.Size >= bigLog {
			c.big.Lock()
			defer c.big.Unlock()
		}
		evs, err := store.Read(info.Path)
		if err != nil {
			return SessionSummary{}, err
		}
		st := state.Replay(evs)
		if set, err := prompts.Load(s.Project); err == nil {
			st.SetPrompts(set)
		}
		e = listed{key: key, sum: projection.Summary(projectionInfo(info), st), question: st.Question != nil, ended: st.Ended, idle: projection.Idle(st)}
		e.at, e.cost = time.Now(), time.Since(began)
		c.mu.Lock()
		if c.by == nil {
			c.by = map[string]listed{}
		}
		c.by[info.Path] = e
		c.mu.Unlock()
	}
	sum := e.sum
	sum.Hosted = s.hostedBusy(info.ID) != nil
	sum.Alive = sum.Hosted || alive(info.Path)
	busy := false
	if b := s.hostedBusy(info.ID); b != nil {
		busy = *b
	}
	switch {
	case sum.Alive && e.question:
		sum.Status = "awaiting-input"
	case sum.Alive && e.idle && !busy:
		sum.Status = "idle"
	case sum.Alive:
		sum.Status = "running"
	case !e.ended:
		sum.Status = "interrupted"
	}
	return sum, nil
}

// listSummaries folds the sessions that need it a few at a time and
// returns their lines newest first. Sessions that cannot be read are left
// out, as before.
func (s *Server) listSummaries(infos []store.Info) []SessionSummary {
	sums := make([]*SessionSummary, len(infos))
	workers := runtime.GOMAXPROCS(0)
	if workers > 6 {
		workers = 6
	}
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				if sum, err := s.listSummary(infos[i]); err == nil {
					sums[i] = &sum
				}
			}
		}()
	}
	for i := range infos {
		next <- i
	}
	close(next)
	wg.Wait()
	// Forget sessions that are gone.
	s.sums.mu.Lock()
	if len(s.sums.by) > len(infos) {
		have := make(map[string]bool, len(infos))
		for _, info := range infos {
			have[info.Path] = true
		}
		for path := range s.sums.by {
			if !have[path] {
				delete(s.sums.by, path)
			}
		}
	}
	s.sums.mu.Unlock()
	out := make([]SessionSummary, 0, len(infos))
	for i := len(infos) - 1; i >= 0; i-- { // newest first
		if sums[i] != nil {
			out = append(out, *sums[i])
		}
	}
	return out
}

// What the chat draws. chatCore is drawn (or looked up: a receipt's send)
// whatever the reader has switched on; chatActivity only with "show
// activity". app.js names the same two lists (CHAT_CORE, CHAT_ACTIVITY).
var chatCore = typeSet("user.message user.answer user.dismiss narrator.message narrator.question phone.thread thread.title cwd.change " +
	"session.start session.resume session.end subsession.start relay.start relay.end relay.turn relay.send relay.moved relay.delivered relay.state relay.limit relay.autopilot inbox.taken error")
var chatActivity = typeSet("route dossier schedule.create schedule.fire schedule.cancel tool.result relay.progress harness.message " +
	"note task.create task.start task.end yield proc.start proc.exit narrator.trim")

// chatWhole are the events whose words the chat shows in full.
var chatWhole = typeSet("user.message user.answer narrator.message narrator.question relay.turn harness.message")

func typeSet(names string) map[string]bool {
	set := map[string]bool{}
	for _, name := range strings.Fields(names) {
		set[name] = true
	}
	return set
}

// eventsPage is the answer to a view of a session's events.
type eventsPage struct {
	Events []EventView `json:"events"`
	// LastSeq is the last event of the log as read: the live stream is
	// followed from there.
	LastSeq int64 `json:"last_seq"`
	// Total counts the log's events; Matched those the filter let through.
	Total   int `json:"total"`
	Matched int `json:"matched"`
	// Next is where the following page starts (from=), 0 when this is the
	// last.
	Next   int64    `json:"next"`
	Actors []string `json:"actors,omitempty"`
}

// isMain says an event is eagent's own, or in an old session the
// orchestrator's outside any task.
func isMain(ev event.Event) bool {
	return ev.Actor == event.ActorEagent || (ev.Actor == "orchestrator" && ev.Task == "")
}

func view(ev event.Event) EventView {
	return EventView{Event: ev, File: ev.Source.File, Line: ev.Source.Line}
}

// chatView is what the chat draws of a log: the conversation, the notices,
// and with activity the rows between. Long strings outside the words
// themselves are cut; a tool's answer is kept only for its pictures.
func chatView(evs []event.Event, activity bool) []EventView {
	out := make([]EventView, 0, 256)
	for _, ev := range evs {
		if !chatCore[ev.Type] && !(activity && chatActivity[ev.Type]) {
			continue
		}
		switch ev.Type {
		case event.CwdChange:
			if ev.Task != "" {
				continue
			}
		case event.ToolResult:
			var d struct {
				Images []json.RawMessage `json:"images"`
			}
			if !bytes.Contains(ev.Data, []byte(`"images"`)) || json.Unmarshal(ev.Data, &d) != nil || len(d.Images) == 0 {
				continue
			}
		}
		v := view(ev)
		if !chatWhole[ev.Type] {
			v.Data, v.Cut = clipData(ev.Data, 2000)
		}
		out = append(out, v)
	}
	return out
}

// usageView is what the Usage tab draws: when eagent and each agent
// worked, the size of each of eagent's prompts, the schedules, and how the
// agents' turns went. The words are left out.
func usageView(evs []event.Event) []EventView {
	out := make([]EventView, 0, 256)
	for i, ev := range evs {
		v := view(ev)
		switch {
		case (ev.Type == event.TurnStart || ev.Type == event.TurnEnd) && isMain(ev):
			v.Data = nil
		case ev.Type == event.Assistant && isMain(ev):
			var d struct {
				Usage     json.RawMessage `json:"usage,omitempty"`
				ElapsedMS json.RawMessage `json:"elapsed_ms,omitempty"`
			}
			if json.Unmarshal(ev.Data, &d) != nil || len(d.Usage) == 0 {
				if i != 0 && i != len(evs)-1 {
					continue
				}
				v.Data = nil
				break
			}
			v.Data, _ = json.Marshal(d)
		case ev.Type == event.RelayTurn:
			var d map[string]json.RawMessage
			if json.Unmarshal(ev.Data, &d) != nil {
				if i != 0 && i != len(evs)-1 {
					continue
				}
				v.Data = nil
				break
			}
			delete(d, "text")
			v.Data, _ = json.Marshal(d)
		case ev.Type == event.RelayState || ev.Type == event.SubsessionStart || strings.HasPrefix(ev.Type, "schedule."):
			v.Data, v.Cut = clipData(ev.Data, 400)
		case i == 0 || i == len(evs)-1:
			// The first and last events are the span of the chart,
			// whatever they are.
			v.Data = nil
		default:
			continue
		}
		out = append(out, v)
	}
	return out
}

// timelineView is one page of every event, in order (or newest first),
// through the reader's filter: actors, and words looked for in the type,
// the task and the data as written. Each event is cut to what a row shows.
func timelineView(evs []event.Event, q map[string][]string) eventsPage {
	get := func(key string) string {
		if v := q[key]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	limit, _ := strconv.Atoi(get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 300
	}
	from, _ := strconv.ParseInt(get("from"), 10, 64)
	desc := get("order") == "desc"
	var actors map[string]bool
	for _, a := range strings.Split(get("actor"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			if actors == nil {
				actors = map[string]bool{}
			}
			actors[a] = true
		}
	}
	words := []byte(strings.ToLower(strings.TrimSpace(get("q"))))
	page := eventsPage{Events: make([]EventView, 0, limit), Total: len(evs)}
	seen := map[string]bool{}
	for i := range evs {
		ev := evs[i]
		if desc {
			ev = evs[len(evs)-1-i]
		}
		if ev.Actor != "" && !seen[ev.Actor] {
			seen[ev.Actor] = true
			page.Actors = append(page.Actors, ev.Actor)
		}
		if actors != nil && !actors[ev.Actor] {
			continue
		}
		if len(words) > 0 && !containsFold([]byte(ev.Type), words) && !containsFold([]byte(ev.Task), words) && !containsFold(ev.Data, words) {
			continue
		}
		page.Matched++
		if from > 0 && ((!desc && ev.Seq <= from) || (desc && ev.Seq >= from)) {
			continue
		}
		if len(page.Events) == limit {
			if page.Next == 0 {
				page.Next = page.Events[limit-1].Seq
			}
			continue
		}
		v := view(ev)
		v.Data, v.Cut = clipData(ev.Data, 320)
		page.Events = append(page.Events, v)
	}
	sort.Strings(page.Actors)
	return page
}

// containsFold reports whether s holds sub, which is lower case, whatever
// the case of s's ASCII letters.
func containsFold(s, sub []byte) bool {
	n := len(sub)
	if n == 0 {
		return true
	}
	lower := func(c byte) byte {
		if c >= 'A' && c <= 'Z' {
			return c + 'a' - 'A'
		}
		return c
	}
	for i := 0; i+n <= len(s); i++ {
		if lower(s[i]) != sub[0] {
			continue
		}
		j := 1
		for j < n && lower(s[i+j]) == sub[j] {
			j++
		}
		if j == n {
			return true
		}
	}
	return false
}

// clipData cuts every string in an event's data to max characters and
// every list to its first fifty, and says whether anything was cut. Data
// shorter than max holds nothing to cut and is returned as it is.
func clipData(raw json.RawMessage, max int) (json.RawMessage, bool) {
	if len(raw) <= max {
		return raw, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return raw, false
	}
	cut := false
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			if len(x) > max && utf8.RuneCountInString(x) > max {
				cut = true
				return string([]rune(x)[:max]) + "…"
			}
		case []any:
			if len(x) > 50 {
				cut = true
				x = x[:50]
			}
			for i := range x {
				x[i] = walk(x[i])
			}
			return x
		case map[string]any:
			for k := range x {
				x[k] = walk(x[k])
			}
		}
		return v
	}
	v = walk(v)
	if !cut {
		return raw, false
	}
	out, err := json.Marshal(v)
	if err != nil {
		return raw, false
	}
	return out, true
}

// getEvent is one event whole: what a row of the timeline opens to.
func (s *Server) getEvent(w http.ResponseWriter, r *http.Request) {
	info, err := s.resolve(r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, err)
		return
	}
	seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	evs, err := s.readLog(info)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	// Sequence numbers rise through a log; one where they do not is
	// looked through.
	i := sort.Search(len(evs), func(i int) bool { return evs[i].Seq >= seq })
	if i == len(evs) || evs[i].Seq != seq {
		i = -1
		for j := range evs {
			if evs[j].Seq == seq {
				i = j
				break
			}
		}
	}
	if i < 0 {
		http.Error(w, `{"error":"no such event"}`, 404)
		return
	}
	writeJSON(w, view(evs[i]))
}

// eventsView answers a view of a session's events (getEvents with view=).
func (s *Server) eventsView(w http.ResponseWriter, r *http.Request, info store.Info, name string) {
	evs, err := s.readLog(info)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	page := eventsPage{Total: len(evs)}
	switch name {
	case "chat":
		page.Events = chatView(evs, r.URL.Query().Get("activity") == "1")
	case "usage":
		page.Events = usageView(evs)
	case "timeline":
		page = timelineView(evs, r.URL.Query())
	default:
		http.Error(w, `{"error":"unknown view"}`, 400)
		return
	}
	if name != "timeline" {
		page.Matched = len(page.Events)
	}
	if len(evs) > 0 {
		page.LastSeq = evs[len(evs)-1].Seq
	}
	writeJSON(w, page)
}
