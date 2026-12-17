package websocketv2

import (
	"sync"
	"time"
	"websocket_server/runtime"

	"github.com/gorilla/websocket"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = 25 * time.Second
	maxMessageSize = 64 * 1024
	MaxPacketBytes = 16 << 20
	maxQueuedBytes = MaxPacketBytes + (1 << 20)
)

// WebSocket 的读协程负责业务生命周期，写协程只消费不可变消息。
type WebSocket struct {
	conn              *websocket.Conn
	send              chan []byte
	done              chan struct{}
	mu                sync.Mutex
	queued            int
	closed            bool
	loginDeadline     time.Time
	loggedIn          bool
	OnUserOutCallback func()
	OnWorkData        func([]byte)
}

func CreateWebSocketClient(conn *websocket.Conn) *WebSocket {
	return &WebSocket{conn: conn, send: make(chan []byte, 256), done: make(chan struct{})}
}

// Run 在回调绑定后由请求协程调用。断线清理与最后一条业务指令顺序执行。
func (c *WebSocket) Run(timeout time.Duration) {
	defer runtime.GoRecover()
	defer c.OnUserOutCallback()
	defer c.Close()
	c.loginDeadline = time.Now().Add(timeout)
	c.conn.SetReadLimit(maxMessageSize)
	c.conn.SetReadDeadline(c.loginDeadline)
	c.conn.SetPongHandler(func(string) error {
		if !c.loggedIn {
			return nil
		}
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	go c.writeMessage()
	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil || (!c.loggedIn && !time.Now().Before(c.loginDeadline)) {
			return
		}
		c.OnWorkData(data)
		select {
		case <-c.done:
			return
		default:
		}
	}
}

// 仅由处理登录的读协程调用。
func (c *WebSocket) MarkLoggedIn() {
	c.loggedIn = true
	c.conn.SetReadDeadline(time.Now().Add(pongWait))
}

// 队列超限时终止慢连接，避免丢帧后继续参与同步。
func (c *WebSocket) SendBytes(data []byte) bool {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	if len(data) <= maxQueuedBytes-c.queued {
		select {
		case c.send <- data:
			c.queued += len(data)
			c.mu.Unlock()
			return true
		default:
		}
	}
	c.mu.Unlock()
	c.Close()
	return false
}

func (c *WebSocket) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	close(c.done)
	c.mu.Unlock()
	c.conn.Close()
}

func (c *WebSocket) writeMessage() {
	defer runtime.GoRecover()
	defer c.Close()
	var ticker *time.Ticker = time.NewTicker(pingPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case data := <-c.send:
			c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if c.conn.WriteMessage(websocket.TextMessage, data) != nil {
				return
			}
			c.mu.Lock()
			c.queued -= len(data)
			c.mu.Unlock()
		case <-ticker.C:
			if c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeWait)) != nil {
				return
			}
		}
	}
}
