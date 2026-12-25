package supervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcspawner/internal/store"
)

// Client is one connection to the supervisor. Events is closed when it ends.
type Client struct {
	Events   chan Event
	Protocol int // what the supervisor speaks, which may be older than ours
	conn     net.Conn
	mu       sync.Mutex
	nextID   int
}

// Old reports whether the supervisor is from before several worlds could run.
func (c *Client) Old() bool { return c.Protocol < several }

// Connect starts the supervisor if it isn't running yet, and replaces one left
// over from an older build if it has nothing to do.
func Connect(s store.Store) (*Client, error) {
	conn, err := dialOrStart(s)
	if err != nil {
		return nil, err
	}
	c, retired, err := greet(conn)
	if retired {
		if conn, err = dialOrStart(s); err != nil {
			return nil, err
		}
		c, _, err = greet(conn)
	}
	return c, err
}

func dialOrStart(s store.Store) (net.Conn, error) {
	conn, err := dial(s)
	if err == nil {
		return conn, nil
	}
	var started time.Time
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		// One that starts while the last is still closing gives up, so try again.
		if time.Since(started) > 2*time.Second {
			if err := startDetached("supervisor"); err != nil {
				return nil, err
			}
			started = time.Now()
		}
		if conn, err = dial(s); err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("the background supervisor didn't start; see " + s.SupervisorLog())
}

// retireID can't clash with Send's ids, which count up from 1.
const retireID = -1

// modernize makes what a supervisor from before "several" says look like today's.
// It only ever had one server, and didn't say which world its log was from.
type modernize struct {
	world string
	early *Event // the log so far, until the world is known
	ready bool
}

func (o *modernize) event(ev Event) []Event {
	switch {
	case ev.State != nil:
		o.world = ev.State.World
		out := []Event{ev}
		if o.early != nil {
			o.early.World = o.world
			out = append(out, *o.early)
			o.early = nil
		}
		if !o.ready {
			o.ready = true
			out = append(out, Event{Ready: true})
		}
		return out
	case ev.Protocol != 0:
		o.early = &Event{Reset: true, Log: ev.Log}
		return []Event{{Protocol: ev.Protocol}}
	case ev.Reply != 0:
		if strings.HasSuffix(ev.Error, "is already running") {
			ev.Error = outdated
		}
	default:
		ev.World = o.world
	}
	return []Event{ev}
}

const outdated = "an older version is still working in the background; stop any running world, close every " + store.App + " window, wait 10 seconds and reopen it"

// greet checks which build is at the other end. An older one is asked to
// retire; if it does, the connection is over and the caller should start anew.
func greet(conn net.Conn) (c *Client, retired bool, err error) {
	dec := json.NewDecoder(conn)
	var first Event
	if err := dec.Decode(&first); err != nil {
		conn.Close()
		return nil, false, errors.New("lost the connection to the supervisor")
	}
	early := []Event{first}
	if first.Protocol < Protocol {
		if err := json.NewEncoder(conn).Encode(Request{ID: retireID, Op: "retire"}); err != nil {
			conn.Close()
			return nil, true, nil
		}
		for {
			var ev Event
			if dec.Decode(&ev) != nil || ev.Reply == retireID && ev.Error == "" {
				conn.Close()
				return nil, true, nil
			}
			if ev.Reply == retireID {
				break
			}
			early = append(early, ev)
		}
	}
	if first.Protocol < compatible || first.Protocol > Protocol {
		conn.Close()
		return nil, false, errors.New("a different build of " + store.App + " is still open; stop its server and close it, and this one will take over in about 10 seconds")
	}
	c = &Client{Events: make(chan Event, 256), Protocol: first.Protocol, conn: conn}
	old := &modernize{}
	pass := func(ev Event) {
		if strings.HasPrefix(ev.Error, "unknown request") && first.Protocol < Protocol {
			ev.Error = outdated
		}
		if !c.Old() {
			c.Events <- ev
			return
		}
		for _, ev := range old.event(ev) {
			c.Events <- ev
		}
	}
	go func() {
		defer close(c.Events)
		for _, ev := range early {
			pass(ev)
		}
		for {
			var ev Event
			if dec.Decode(&ev) != nil {
				return
			}
			pass(ev)
		}
	}()
	return c, false, nil
}

// Send returns the request's id; the matching Event has Reply set to it.
func (c *Client) Send(r Request) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	r.ID = c.nextID
	return r.ID, json.NewEncoder(c.conn).Encode(r)
}

func (c *Client) Close() { c.conn.Close() }

// MemoryWarning explains if starting another world could use more memory than
// the computer has, or returns "". Each world may grow to its limit.
func MemoryWarning(s store.Store, live []State, name string) string {
	return memoryWarning(s, live, name, TotalMemory())
}

func memoryWarning(s store.Store, live []State, name string, total uint64) string {
	w, err := s.World(name)
	if err != nil || total == 0 {
		return ""
	}
	sum, others := w.MemoryMB, 0
	for _, st := range live {
		if st.Phase == Stopped || strings.EqualFold(st.World, name) {
			continue
		}
		if o, err := s.World(st.World); err == nil {
			sum, others = sum+o.MemoryMB, others+1
		}
	}
	if have := int(total >> 20); others == 0 || sum <= have {
		return ""
	}
	// Rounding apart, so that the two never look the same.
	gb := func(tenths float64) string { return strconv.FormatFloat(tenths/10, 'f', -1, 64) }
	return fmt.Sprintf("Together, the running worlds could use up to %s GB, and this computer has %s GB.",
		gb(math.Ceil(float64(sum)*10/1024)), gb(math.Floor(float64(total)*10/(1<<30))))
}
