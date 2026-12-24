package supervisor

import (
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"

	"mcspawner/internal/store"
)

// Client is one connection to the supervisor. Events is closed when it ends.
type Client struct {
	Events chan Event
	conn   net.Conn
	mu     sync.Mutex
	nextID int
}

// Connect starts the supervisor if it isn't running yet.
func Connect(s store.Store) (*Client, error) {
	name := pipeName(s)
	short := 500 * time.Millisecond
	conn, err := winio.DialPipe(name, &short)
	if err != nil {
		if err := startDetached("supervisor"); err != nil {
			return nil, err
		}
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if conn, err = winio.DialPipe(name, &short); err == nil {
				break
			}
		}
		if err != nil {
			return nil, errors.New("the background supervisor didn't start; see " + s.SupervisorLog())
		}
	}
	dec := json.NewDecoder(conn)
	var first Event
	if err := dec.Decode(&first); err != nil {
		conn.Close()
		return nil, errors.New("lost the connection to the supervisor")
	}
	if first.Protocol < compatible || first.Protocol > protocol {
		conn.Close()
		return nil, errors.New("a different build of " + store.App + " is still open; stop its server and close it, and this one will take over in about 10 seconds")
	}
	c := &Client{Events: make(chan Event, 256), conn: conn}
	c.Events <- first
	go func() {
		defer close(c.Events)
		for {
			var ev Event
			if dec.Decode(&ev) != nil {
				return
			}
			if first.Protocol < protocol && strings.HasPrefix(ev.Error, "unknown request") {
				ev.Error = "the app was updated while this server was running; stop the server and reopen the app to use this"
			}
			c.Events <- ev
		}
	}()
	return c, nil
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
