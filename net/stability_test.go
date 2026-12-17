package net

import (
	"encoding/json"
	"testing"
	"websocket_server/util"
)

// 在不创建套接字的情况下构造业务会话。
func newSession(app *App, id string) *Client {
	var c *Client = &Client{app: app, Connected: true, userData: util.CreateMap()}
	app.users.Push(c)
	app.usersSQL.login(c, id, id)
	return c
}

func TestLockedRoomReconnect(t *testing.T) {
	var app App
	app.initApp()
	app.mu.Lock()
	defer app.mu.Unlock()
	var first *Client = newSession(&app, "甲")
	var second *Client = newSession(&app, "乙")
	var room *Room = app.CreateRoom(first, RoomConfigOption{})
	room.JoinClient(second)
	room.lock = true
	first.detach()
	if app.usersSQL.online[first.uid] != nil || first.room != nil || room.master == first {
		t.Fatal("离线后仍引用旧会话")
	}
	var next *Client = newSession(&app, "甲")
	first.detach()
	if next.uid != first.uid || room.master != next || next.seat != 1 || room.users.Length() != 2 || app.usersSQL.online[next.uid] != next {
		t.Fatal("重连后房主、座位或在线索引错误")
	}
	second.detach()
	next.detach()
	if app.rooms.Length() != 0 || len(app.usersSQL.reserved) != 0 || len(app.freedRoomIds) != 1 {
		t.Fatal("房间及离线座位未正确回收")
	}
}

func TestMatchCleanup(t *testing.T) {
	var app App
	app.initApp()
	for _, name := range []string{"甲", "乙", "丙", "丁"} {
		var c *Client = newSession(&app, name)
		app.matchs.matchUser(c, &MatchOption{Number: 4})
	}
	if app.rooms.Length() != 1 || app.matchs.matchUsers.Length() != 0 || app.matchs.matchUsersGroup.Length() != 0 {
		t.Fatal("匹配组没有清空")
	}
	for _, v := range app.users.List {
		var c *Client = v.(*Client)
		if c.room == nil || c.matchOption != nil {
			t.Fatal("玩家状态未切换到房间")
		}
	}
}

func TestFrameWindow(t *testing.T) {
	var history frameHistory
	for i := 0; i < maxHistoryFrames; i++ {
		history.push(emptyFrame)
	}
	history.push(json.RawMessage(`{"1":[1]}`))
	for _, bounds := range [][2]int{{0, 1}, {-1, 2}, {2, 1}, {1, maxHistoryFrames + 2}} {
		if _, ok := history.query(bounds[0], bounds[1]); ok {
			t.Fatal("错误地接受了无效区间", bounds)
		}
	}
	frames, ok := history.query(maxHistoryFrames, 0)
	if !ok || len(frames) != 1 || string(frames[0]) != `{"1":[1]}` {
		t.Fatal("窗口滚动后帧号发生偏移")
	}
}

func TestOldFrameCannotCommit(t *testing.T) {
	var app App
	app.initApp()
	var room *Room = app.CreateRoom(newSession(&app, "甲"), RoomConfigOption{})
	var old chan struct{} = make(chan struct{})
	room.done = old
	room.stopLoop()
	room.done = make(chan struct{})
	defer room.stopLoop()
	if room.commitFrame(old, 1, emptyFrame, nil) || room.cacheId != 0 {
		t.Fatal("旧局写入了新局")
	}
}

func TestStateLimit(t *testing.T) {
	var state *util.Map = util.CreateMap()
	if !state.MergeLimited(map[string]any{"a": 1}, 1, 16) {
		t.Fatal("首次写入失败")
	}
	if state.MergeLimited(map[string]any{"a": 2, "b": 3}, 1, 16) || state.MergeLimited(map[string]any{"a": "01234567890123456"}, 1, 16) {
		t.Fatal("允许了超限更新")
	}
	if state.GetData("a", nil) != 1 {
		t.Fatal("拒绝更新时发生了部分写入")
	}
}
