package core

import (
	"encoding/json"
	"log"
	"sync"
)

// Client is one connected app instance (one WebSocket).
type Client struct {
	ID     string
	Device string // device name
	Peer   string // paired device id
	send   chan []byte
	mu     sync.Mutex
	subs   map[string]bool
	// windows holds, for a session the client follows only the latest part of, how many items it asked for.
	windows map[string]int
	closed  bool
	OnClose func()
	// view is set for the holder of a share link, who is no app: every event
	// for them passes through it, and what it does not know is dropped.
	view *GuestView
}

// NewGuestClient creates the client of someone who opened a share link.
func NewGuestClient(id string, view *GuestView) *Client {
	c := NewClient(id)
	c.view = view
	return c
}

// Guest returns the view of a share link's holder, nil for an app.
func (c *Client) Guest() *GuestView { return c.view }

// NewClient creates a client with a bounded send queue.
func NewClient(id string) *Client {
	return &Client{ID: id, send: make(chan []byte, 2048), subs: map[string]bool{}, windows: map[string]int{}}
}

// Outbox is the channel the transport drains.
func (c *Client) Outbox() <-chan []byte { return c.send }

// SendBytes enqueues a frame; a client that can't keep up is disconnected
// (it will reconnect and resync from sequence numbers).
func (c *Client) SendBytes(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.send <- b:
	default:
		log.Printf("client %s (%s) too slow; dropping connection", c.ID, c.Device)
		c.closed = true
		close(c.send)
		if c.OnClose != nil {
			go c.OnClose()
		}
	}
}

// Event sends a server event.
func (c *Client) Event(name string, data any) {
	if c.view != nil {
		var ok bool
		if data, ok = c.view.Filter(name, data); !ok {
			return
		}
	}
	b, err := json.Marshal(map[string]any{"event": name, "data": data})
	if err != nil {
		return
	}
	c.SendBytes(b)
}

// Close stops delivery to this client.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.send)
	}
}

// Subscribe marks interest in a session's transcript ops.
func (c *Client) Subscribe(id string, on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if on {
		c.subs[id] = true
	} else {
		delete(c.subs, id)
		delete(c.windows, id)
	}
}

// SetWindow says that the client follows only the latest n items of a session (n > 0), or all of it.
func (c *Client) SetWindow(id string, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n > 0 {
		c.windows[id] = n
	} else {
		delete(c.windows, id)
	}
}

// Window is how many of a session's latest items the client follows, 0 for all of them.
func (c *Client) Window(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.windows[id]
}

// Subscribed reports whether the client follows a session.
func (c *Client) Subscribed(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.subs[id]
}

// Hub tracks connected clients.
type Hub struct {
	mu      sync.RWMutex
	clients map[*Client]bool
	// guests are the holders of share links that are connected. They are kept
	// apart from the apps: they do not count as the owner looking at a session,
	// are not listed as devices, and get nothing that is not sent through
	// their view.
	guests map[*Client]bool
}

// NewHub creates an empty hub.
func NewHub() *Hub { return &Hub{clients: map[*Client]bool{}, guests: map[*Client]bool{}} }

// AddGuest registers the client of a share link's holder.
func (h *Hub) AddGuest(c *Client) {
	h.mu.Lock()
	if h.guests == nil {
		h.guests = map[*Client]bool{}
	}
	h.guests[c] = true
	h.mu.Unlock()
}

// RemoveGuest unregisters it.
func (h *Hub) RemoveGuest(c *Client) {
	h.mu.Lock()
	delete(h.guests, c)
	h.mu.Unlock()
}

// Guests returns the connected holders of links to a session, or all of them
// when sessionID is empty.
func (h *Hub) Guests(sessionID string) []*Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []*Client
	for c := range h.guests {
		if sessionID == "" || (c.view != nil && c.view.SessionID == sessionID) {
			out = append(out, c)
		}
	}
	return out
}

// GuestCount is the number of connections through links to a session; with a
// link's id, through that link.
func (h *Hub) GuestCount(sessionID, linkID string) int {
	n := 0
	for _, c := range h.Guests(sessionID) {
		if linkID == "" || c.view.LinkID == linkID {
			n++
		}
	}
	return n
}

// Add registers a client.
func (h *Hub) Add(c *Client) {
	h.mu.Lock()
	h.clients[c] = true
	h.mu.Unlock()
}

// Remove unregisters a client.
func (h *Hub) Remove(c *Client) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

// Count returns the number of connected clients.
func (h *Hub) Count() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// Clients returns a snapshot.
func (h *Hub) Clients() []*Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		out = append(out, c)
	}
	return out
}

// Broadcast sends an event to every client.
func (h *Hub) Broadcast(name string, data any) {
	b, err := json.Marshal(map[string]any{"event": name, "data": data})
	if err != nil {
		return
	}
	for _, c := range h.Clients() {
		c.SendBytes(b)
	}
	// Each guest gets what its view makes of it: of nearly everything, nothing.
	for _, g := range h.Guests("") {
		g.Event(name, data)
	}
}

// ToSubscribers sends an event to clients following a session.
func (h *Hub) ToSubscribers(sessionID, name string, data any) {
	h.ToSubscribersWindowed(sessionID, name, data, nil)
}

// ToSubscribersWindowed is ToSubscribers for an event that clients following only the latest part of the
// session get in another version: windowed makes it for a client's window (once per window size, when there
// is such a client; nil when all get data).
func (h *Hub) ToSubscribersWindowed(sessionID, name string, data any, windowed func(window int) any) {
	var b []byte
	var wb map[int][]byte
	for _, c := range h.Clients() {
		if !c.Subscribed(sessionID) {
			continue
		}
		if n := c.Window(sessionID); windowed != nil && n > 0 {
			if wb == nil {
				wb = map[int][]byte{}
			}
			if wb[n] == nil {
				m, err := json.Marshal(map[string]any{"event": name, "data": windowed(n)})
				if err != nil {
					continue
				}
				wb[n] = m
			}
			c.SendBytes(wb[n])
			continue
		}
		if b == nil {
			var err error
			b, err = json.Marshal(map[string]any{"event": name, "data": data})
			if err != nil {
				return
			}
		}
		c.SendBytes(b)
	}
	for _, g := range h.Guests(sessionID) {
		if g.Subscribed(sessionID) {
			g.Event(name, data)
		}
	}
}

// HasSubscribers reports whether anyone follows a session.
func (h *Hub) HasSubscribers(sessionID string) bool {
	for _, c := range h.Clients() {
		if c.Subscribed(sessionID) {
			return true
		}
	}
	return false
}
