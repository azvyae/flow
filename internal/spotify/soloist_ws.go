package spotify

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// maxSoloistFrame bounds one message from Soloist. A full queue answer
// (up to 80 upcoming tracks with metadata) is far below this.
const maxSoloistFrame = 8 << 20

// loopbackHTTP dials Soloist directly: no proxy, whatever the environment
// says, because the socket is on this machine.
var loopbackHTTP = &http.Client{
	Transport: &http.Transport{
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		MaxIdleConns:        1,
		IdleConnTimeout:     10 * time.Second,
		TLSHandshakeTimeout: 3 * time.Second,
	},
}

// pendingCommand is the one command waiting for its answer.
type pendingCommand struct {
	command string
	reply   string           // event type that answers a query; "" for a control command
	accept  func(Event) bool // optional: tells the answer from a broadcast of the same type
	done    chan struct{}
	event   Event
	err     error
}

// soloistConn is one WebSocket connection to Soloist.
//
// The protocol has no request IDs: an accepted control command is answered
// by {"type":"command_result","command":NAME}, a query by its own event
// type, and a failure by {"type":"error","message":...} sent only to the
// client that caused it. Answers are therefore matched by order, which
// works because this connection sends one command at a time. When an answer
// does not come in time the order is lost, so the connection is closed and
// a new one is made.
type soloistConn struct {
	ws      *websocket.Conn
	onEvent func(Event) // called on the reader goroutine, in order
	ctx     context.Context
	cancel  context.CancelFunc
	closed  chan struct{} // closed when the reader has ended

	cmdMu sync.Mutex // held for the whole exchange of one command

	mu      sync.Mutex
	pending *pendingCommand
	broken  bool
}

// dialSoloist connects to ws://addr. addr is always a loopback address.
func dialSoloist(ctx context.Context, addr string, onEvent func(Event)) (*soloistConn, error) {
	ws, _, err := websocket.Dial(ctx, "ws://"+addr, &websocket.DialOptions{HTTPClient: loopbackHTTP})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(maxSoloistFrame)
	rctx, cancel := context.WithCancel(context.Background())
	return &soloistConn{ws: ws, onEvent: onEvent, ctx: rctx, cancel: cancel, closed: make(chan struct{})}, nil
}

// start begins reading. It is separate from dialling so that the owner can
// publish the connection first: the first event Soloist sends (auth_state)
// may make a listener send a command, which needs the connection in place.
func (c *soloistConn) start() { go c.readLoop(c.ctx) }

func (c *soloistConn) readLoop(ctx context.Context) {
	defer close(c.closed)
	defer c.ws.CloseNow()
	for {
		typ, data, err := c.ws.Read(ctx)
		if err != nil {
			c.fail()
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var m wireMessage
		if err := json.Unmarshal(data, &m); err != nil {
			continue // not a message this version understands
		}
		switch m.Type {
		case msgCommandResult:
			c.resolve(func(p *pendingCommand) bool {
				return p.reply == "" && p.command == m.Command
			}, nil, "")
		case msgError:
			// Errors go only to the client that caused them, and this client
			// has at most one command outstanding.
			c.resolve(func(*pendingCommand) bool { return true }, nil, cmp.Or(m.Message, "unknown error"))
		default:
			ev := m.event()
			if ev == nil {
				continue
			}
			// Listeners first, so that whoever sent a query sees its answer
			// already applied when the call returns.
			c.onEvent(ev)
			c.resolve(func(p *pendingCommand) bool {
				return p.reply == m.Type && (p.accept == nil || p.accept(ev))
			}, ev, "")
		}
	}
}

// resolve completes the pending command when match accepts it. A non-empty
// failure is Soloist's error text and makes the answer a CommandError.
func (c *soloistConn) resolve(match func(*pendingCommand) bool, ev Event, failure string) {
	c.mu.Lock()
	p := c.pending
	if p == nil || !match(p) {
		c.mu.Unlock()
		return
	}
	c.pending = nil
	c.mu.Unlock()
	p.event = ev
	if failure != "" {
		p.err = &CommandError{Command: p.command, Message: failure}
	}
	close(p.done)
}

// fail ends a pending command when the connection is lost.
func (c *soloistConn) fail() {
	c.mu.Lock()
	c.broken = true
	p := c.pending
	c.pending = nil
	c.mu.Unlock()
	if p != nil {
		p.err = ErrSoloistNotRunning
		close(p.done)
	}
}

// close drops the connection. The reader notices and ends.
func (c *soloistConn) close() {
	c.mu.Lock()
	c.broken = true
	c.mu.Unlock()
	c.cancel()
}

// do sends one command and waits for its answer: command_result for a
// control command, the event type named by reply for a query.
//
// A query is answered with the same event type Soloist also broadcasts, and
// nothing marks which is which. The first event of that type after the
// command is therefore taken as the answer, unless accept rejects it. If it
// was a broadcast, it is still the state of a moment ago, and the real
// answer follows as an ordinary event.
func (c *soloistConn) do(ctx context.Context, cmd wireCommand, reply string, accept func(Event) bool, timeout time.Duration) (Event, error) {
	cmd.Type = "command"
	data, err := json.Marshal(cmd)
	if err != nil {
		return nil, fmt.Errorf("spotify: encode soloist command: %w", err)
	}

	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()

	p := &pendingCommand{command: cmd.Command, reply: reply, accept: accept, done: make(chan struct{})}
	c.mu.Lock()
	if c.broken {
		c.mu.Unlock()
		return nil, ErrSoloistNotRunning
	}
	c.pending = p
	c.mu.Unlock()

	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := c.ws.Write(wctx, websocket.MessageText, data); err != nil {
		c.close()
		c.mu.Lock()
		c.pending = nil
		c.mu.Unlock()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", ErrSoloistNotRunning, err)
	}

	select {
	case <-p.done:
		return p.event, p.err
	case <-wctx.Done():
		// The answer may still arrive later and would then be taken for the
		// answer to the next command, so this connection is finished.
		c.close()
		c.mu.Lock()
		c.pending = nil
		c.mu.Unlock()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w (%s)", ErrCommandTimeout, cmd.Command)
	}
}
