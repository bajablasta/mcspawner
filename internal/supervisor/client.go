package supervisor

import (
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"mcspawner/internal/store"
)

// Client is one connection to the supervisor. Events is closed when it ends.
type Client struct {
	Events chan Event
	conn   net.Conn
	mu     sync.Mutex
	nextID int
}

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
	if first.Protocol < protocol {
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
	if first.Protocol < compatible || first.Protocol > protocol {
		conn.Close()
		return nil, false, errors.New("a different build of " + store.App + " is still open; stop its server and close it, and this one will take over in about 10 seconds")
	}
	c = &Client{Events: make(chan Event, 256), conn: conn}
	go func() {
		defer close(c.Events)
		for _, ev := range early {
			c.Events <- ev
		}
		for {
			var ev Event
			if dec.Decode(&ev) != nil {
				return
			}
			if first.Protocol < protocol && strings.HasPrefix(ev.Error, "unknown request") {
				ev.Error = "an older version is still working in the background; stop any running server, close every " + store.App + " window, wait 10 seconds and reopen it"
			}
			c.Events <- ev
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
