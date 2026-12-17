package net

import (
	"fmt"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// 使用真实升级入口和回环端口，等待所有已升级连接清理后再恢复单例。
func testEndpoint(t *testing.T) (string, *App) {
	var previous *Server = CurrentServer
	CurrentServer = nil
	var server Server
	server.InitServer()
	var handlers sync.WaitGroup
	var router *gin.Engine = gin.New()
	router.GET("/hxonline/v2", func(ctx *gin.Context) {
		handlers.Add(1)
		defer handlers.Done()
		upgradeToWebsocket(ctx)
	})
	var httpServer *httptest.Server = httptest.NewServer(router)
	t.Cleanup(func() { httpServer.Close(); handlers.Wait(); CurrentServer = previous })
	return "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/hxonline/v2", server.getApp("test")
}

func receiveOp(conn *websocket.Conn, op ClientAction) (any, error) {
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var msg ClientMessage
		if err := conn.ReadJSON(&msg); err != nil {
			return nil, err
		}
		if msg.Op == op {
			return msg.Data, nil
		}
		if msg.Op == Error {
			return nil, fmt.Errorf("收到错误 %v", msg.Data)
		}
	}
}

func exchange(conn *websocket.Conn, op ClientAction, data any) (any, error) {
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := conn.WriteJSON(ClientMessage{Op: op, Data: data}); err != nil {
		return nil, err
	}
	return receiveOp(conn, op)
}

func dialSession(url, id string) (*websocket.Conn, int, error) {
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		return nil, 0, err
	}
	data, err := exchange(conn, Login, map[string]string{"appid": "test", "openid": id, "username": id})
	if err != nil {
		conn.Close()
		return nil, 0, err
	}
	return conn, int(data.(map[string]any)["uid"].(float64)), nil
}

func TestWebSocketFrameAndReconnect(t *testing.T) {
	url, app := testEndpoint(t)
	connect := func(name string) (*websocket.Conn, int) {
		conn, uid, err := dialSession(url, name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn, uid
	}
	send := func(c *websocket.Conn, op ClientAction, data any) any {
		value, err := exchange(c, op, data)
		if err != nil {
			t.Fatalf("操作 %d 失败 %v", op, err)
		}
		return value
	}
	a, uid := connect("甲")
	b, _ := connect("乙")
	room := send(a, CreateRoom, map[string]int{"fps": 60})
	send(b, JoinRoom, room)
	send(a, StartFrameSync, nil)
	send(a, UploadFrame, "跳跃")
	var index int
	for i := 0; i < 60; i++ {
		frame, err := receiveOp(b, FData)
		if err != nil {
			t.Fatal(err)
		}
		data := frame.(map[string]any)
		if inputs, ok := data["d"].(map[string]any)[fmt.Sprint(uid)]; ok && fmt.Sprint(inputs) == "[跳跃]" {
			index = int(data["t"].(float64))
			break
		}
	}
	if index == 0 {
		t.Fatal("玩家没有收到另一人的输入")
	}
	history := send(b, GetFrameAt, map[string]int{"start": index - 1, "end": index})
	if !strings.Contains(fmt.Sprint(history), "跳跃") {
		t.Fatal("补帧数据与实时数据不符")
	}
	a.Close()
	var until time.Time = time.Now().Add(3 * time.Second)
	for {
		app.mu.Lock()
		var reserved bool = app.usersSQL.reserved[uid] != nil
		app.mu.Unlock()
		if reserved {
			break
		}
		if time.Now().After(until) {
			t.Fatal("未保留座位")
		}
		time.Sleep(time.Millisecond)
	}
	c, id := connect("甲")
	if id != uid {
		t.Fatal("重连后用户编号改变")
	}
	d, id := connect("甲")
	if id != uid {
		t.Fatal("顶号后用户编号改变")
	}
	if _, err := receiveOp(c, Login); err == nil {
		t.Fatal("旧连接未关闭")
	}
	send(d, StopFrameSync, nil)
	for i := 0; i < 10; i++ {
		send(d, StartFrameSync, nil)
		send(d, StopFrameSync, nil)
	}
	send(d, ExitRoom, nil)
	send(b, ExitRoom, nil)
}

func TestWebSocketChurn(t *testing.T) {
	url, app := testEndpoint(t)
	const clients = 48
	for round := 0; round < 6; round++ {
		var workers sync.WaitGroup
		for i := 0; i < clients; i++ {
			workers.Add(1)
			go func(id int) {
				defer workers.Done()
				conn, _, err := dialSession(url, fmt.Sprint(id))
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				if _, err = exchange(conn, ListenerServer, nil); err != nil {
					t.Error(err)
					return
				}
				if _, err = exchange(conn, SendServerMsg, id); err != nil {
					t.Error(err)
				}
			}(i)
		}
		workers.Wait()
		var until time.Time = time.Now().Add(5 * time.Second)
		for {
			app.mu.Lock()
			var clean bool = app.users.Length() == 0 && len(app.usersSQL.online) == 0 && len(app.usersSQL.reserved) == 0 && app.rooms.Length() == 0 && len(app.usersSQL.users) == clients
			for _, arr := range app.listeners {
				clean = clean && arr.Length() == 0
			}
			app.mu.Unlock()
			if clean {
				break
			}
			if t.Failed() || time.Now().After(until) {
				t.Fatal("断开后集合未恢复预期状态")
			}
			time.Sleep(time.Millisecond)
		}
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		t.Logf("第%d轮 GC 后堆 %d KiB，协程 %d", round+1, stats.HeapAlloc/1024, runtime.NumGoroutine())
	}
}

// 持续发送控制帧也不能延长未登录连接的存活时间。
func TestWebSocketLoginDeadline(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过真实登录超时等待")
	}
	url, _ := testEndpoint(t)
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var start time.Time = time.Now()
	conn.SetReadDeadline(start.Add(loginTimeout + 3*time.Second))
	var stop chan struct{} = make(chan struct{})
	defer close(stop)
	go func() {
		var ticker *time.Ticker = time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if conn.WriteControl(websocket.PongMessage, nil, time.Now().Add(time.Second)) != nil {
					return
				}
			}
		}
	}()
	_, _, err = conn.ReadMessage()
	var elapsed time.Duration = time.Since(start)
	if err == nil || elapsed < loginTimeout-time.Second || elapsed > loginTimeout+2*time.Second {
		t.Fatalf("未按时断开，耗时 %v，结果 %v", elapsed, err)
	}
	t.Logf("未登录连接在 %v 后关闭", elapsed)
}
