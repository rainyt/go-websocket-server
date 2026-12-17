package net

import (
	"time"

	"websocket_server/runtime"
	"websocket_server/util"
	"websocket_server/websocketv2"

	jsoniter "github.com/json-iterator/go"
)

type ClientAction int

const (
	Error                      ClientAction = -1 // 通用错误，发生错误时，Data请传递`ClientError`结构体
	Message                    ClientAction = 0  // 普通消息
	CreateRoom                 ClientAction = 1  // 创建房间
	JoinRoom                   ClientAction = 2  // 加入房间
	ChangedRoom                ClientAction = 3  // 房间信息变更
	GetRoomData                ClientAction = 4  // 获取房间信息
	StartFrameSync             ClientAction = 5  // 开启帧同步
	StopFrameSync              ClientAction = 6  // 停止帧同步
	UploadFrame                ClientAction = 7  // 上传帧同步数据
	Login                      ClientAction = 8  // 登陆用户
	FData                      ClientAction = 9  // 帧数据
	RoomMessage                ClientAction = 10 // 发送房间消息
	JoinRoomClient             ClientAction = 11 // 加入房间的客户端信息
	ExitRoomClient             ClientAction = 12 // 退出房间的客户端信息
	OutOnlineRoomClient        ClientAction = 13 // 在房间中离线的客户端信息，请注意，只有开启了帧同步的情况下收到
	ExitRoom                   ClientAction = 14 // 退出房间
	MatchUser                  ClientAction = 15 // 匹配用户
	UpdateUserData             ClientAction = 16 // 更新用户数据
	GetRoomOldMessage          ClientAction = 17 // 获取房间的历史消息
	UpdateRoomCustomData       ClientAction = 18 // 更新自定义房间信息（房主操作）
	UpdateRoomOption           ClientAction = 19 // 更新房间的配置，如人数、密码等（房主操作）
	KickOut                    ClientAction = 20 // 踢出用户（房主操作）
	SelfKickOut                ClientAction = 21 // 自已被踢出房间
	GetFrameAt                 ClientAction = 22 // 获取指定帧范围的帧事件
	SetRoomState               ClientAction = 23 // 设置房间状态数据
	RoomStateUpdate            ClientAction = 24 // 房间状态更新
	SetClientState             ClientAction = 25 // 设置用户状态
	ClientStateUpdate          ClientAction = 26 // 用户状态发生变化
	FrameSyncReady             ClientAction = 27 // 帧同步准备传输
	ResetRoom                  ClientAction = 28 // 重置房间状态
	Matched                    ClientAction = 29 // 匹配成功，匹配成功后，可通过GetRoomData获取房间信息
	LockRoom                   ClientAction = 30 // 锁定房间
	UnlockRoom                 ClientAction = 31 // 取消锁定房间
	MatchRoom                  ClientAction = 32 // 匹配房间
	SetRoomMatchOption         ClientAction = 33 // 设置房间的匹配参数
	UpdateRoomUserData         ClientAction = 34 // 更新房间用户中的数据
	GetRoomList                ClientAction = 35 // 获取房间列表
	SendServerMsg              ClientAction = 36 // 发送全服消息
	EVENT_GetServerMsg         ClientAction = 37 // 接收到全服消息
	ListenerServer             ClientAction = 38 // 侦听服务器通知（data中可指定op，默认为EVENT_GetServerMsg）
	CannelListenerServer       ClientAction = 39 // 取消侦听服务器通知（data中可指定op，默认为EVENT_GetServerMsg）
	GetUserDataByUID           ClientAction = 40 // 通过UID获取用户数据
	GetServerOldMsg            ClientAction = 41 // 获取全服历史消息
	ExtendsCall                ClientAction = 42 // 调用扩展方法
	CannelMatchUser            ClientAction = 43 // 取消匹配用户
	SendToUser                 ClientAction = 44 // 发送消息给用户
	UserMessage                ClientAction = 45 // 接收到用户独立消息内容
	QueryRoomList              ClientAction = 46 // 查询房间列表
	StopFrameSyncWithoutUnlock ClientAction = 47 // 停止帧同步但不解锁房间（适用于游戏结束后，等待玩家结算的情况
	SwitchSeat                 ClientAction = 48 // 更换座位
	SeatUpdate                 ClientAction = 49 // 座位更新通知
	EVENT_RoomListChanged      ClientAction = 50 // 房间列表变更通知
)

type ClientMessage struct {
	Op   ClientAction `json:"op"`   // 客户端行为
	Data any          `json:"data"` // 客户端数据
}

type ClientError struct {
	Code ClientErrorCode `json:"code"` // 错误码
	Op   ClientAction    `json:"op"`   // 错误操作
	Msg  string          `json:"msg"`  // 错误信息
}

type ClientErrorCode int

const (
	CREATE_ROOM_ERROR      ClientErrorCode = 1001 // 创建房间信息错误
	GET_ROOM_ERROR         ClientErrorCode = 1002 // 获取房间信息错误
	START_FRAME_SYNC_ERROR ClientErrorCode = 1003 // 启动帧同步错误
	STOP_FRAME_SYNC_ERROR  ClientErrorCode = 1004 // 停止帧同步错误
	UPLOAD_FRAME_ERROR     ClientErrorCode = 1005 // 上传帧同步数据错误
	LOGIN_ERROR            ClientErrorCode = 1006 // 登陆失败
	LOGIN_OUT_ERROR        ClientErrorCode = 1007 // 在别处登陆事件
	OP_ERROR               ClientErrorCode = 1008 // 无效的操作指令
	SEND_ROOM_ERROR        ClientErrorCode = 1009 // 发送房间消息错误
	JOIN_ROOM_ERROR        ClientErrorCode = 1010 // 加入房间错误
	EXIT_ROOM_ERROR        ClientErrorCode = 1011 // 退出房间错误
	MATCH_ERROR            ClientErrorCode = 1012 // 匹配错误
	UPDATE_USER_ERROR      ClientErrorCode = 1013 // 更新用户数据错误
	ROOM_NOT_EXSIT         ClientErrorCode = 1014 // 房间不存在
	ROOM_PERMISSION_DENIED ClientErrorCode = 1015 // 房间权限不足
	DATA_ERROR             ClientErrorCode = 1016 // 数据结果错误
)

type Client struct {
	*websocketv2.WebSocket // WebSocket基础类
	app                    *App
	account                *RegisterUserData
	expiry                 *time.Timer
	inputBytes             int
	Connected              bool
	room                   *Room        // 房间（每个用户只会进入到一个房间中）
	userData               *util.Map    // 用户自定义数据
	frames                 []any        // 用户帧同步缓存操作
	uid                    int          // 用户ID
	name                   string       // 用户名称
	seat                   int          // 房间座位号（1~maxCounts，0=未分配）
	matchOption            *MatchOption // 房间匹配参数
	appid                  string       // 绑定的AppId
}

// 发送数据给所有人
func (c *Client) SendToAllUser(data []byte) {
	if c.app == nil {
		return
	}
	for _, v := range c.app.users.Snapshot() {
		v.(*Client).SendToUser(data)
	}
}

// 获取App
func (c *Client) getApp() *App {
	return c.app
}

// 单独发送数据到当前用户（直接投递到发送通道，由writeMessage协程消费）
func (c *Client) SendToUser(data []byte) {
	if c.WebSocket != nil {
		c.SendBytes(data)
	}
}

// 发送客户端数据到当前用户
func (c *Client) SendToUserOp(data *ClientMessage) {
	if data == nil || c.WebSocket == nil {
		return
	}
	packet, err := jsoniter.ConfigCompatibleWithStandardLibrary.Marshal(data)
	if err != nil || len(packet) > websocketv2.MaxPacketBytes {
		if data.Op != Error {
			c.SendError(DATA_ERROR, data.Op, "响应无法编码或超过大小限制")
		}
		return
	}
	c.SendToUser(packet)
}

// 仅在所属应用的锁内调用。旧连接的迟到清理不能覆盖新会话。
func (c *Client) detach() {
	if !c.Connected {
		return
	}
	c.Connected = false
	var app *App = c.app
	if app.usersSQL.online[c.uid] == c {
		delete(app.usersSQL.online, c.uid)
	}
	app.users.Remove(c)
	app.removeAllListeners(c)
	app.matchs.cannelMatchUser(c)
	var r *Room = c.room
	if r == nil {
		return
	}
	if !r.lock || r.isInvalidRoom() {
		r.ExitClient(c)
		return
	}
	// 锁房仅保留座位和业务资料，避免引用已关闭的套接字和积压的消息。
	var seat *Client = &Client{app: app, uid: c.uid, name: c.name, room: r, seat: c.seat, userData: c.userData, frames: c.frames, inputBytes: c.inputBytes}
	for i, v := range r.users.List {
		if v == c {
			r.users.List[i] = seat
			break
		}
	}
	if r.master == c {
		r.master = seat
	}
	c.room = nil
	app.usersSQL.reserved[seat.uid] = seat
	seat.expiry = time.AfterFunc(2*time.Minute, func() {
		defer runtime.GoRecover()
		app.mu.Lock()
		defer app.mu.Unlock()
		if app.usersSQL.reserved[seat.uid] == seat {
			r.ExitClient(seat)
		}
	})
	r.SendToAllUserOp(&ClientMessage{Op: OutOnlineRoomClient, Data: seat.GetUserData()}, seat)
}

func (c *Client) OnUserOut() {
	if c.app == nil {
		return
	}
	func() {
		c.app.mu.Lock()
		defer c.app.mu.Unlock()
		c.detach()
	}()
	for _, cf := range CurrentServer.OnClosedApi {
		cf.Call(c, &ClientMessage{}, nil)
	}
}

func (c *Client) SendError(errCode ClientErrorCode, op ClientAction, data string) {
	c.SendToUserOp(&ClientMessage{
		Op: Error,
		Data: ClientError{
			Code: errCode,
			Op:   op,
			Msg:  data,
		},
	})
}

// 获取用户数据
func (c *Client) GetUserData() any {
	data := map[string]any{}
	data["uid"] = c.uid
	data["name"] = c.name
	data["seat"] = c.seat
	data["data"] = c.userData.Copy()
	return data
}

// 获取注册数据
func (c *Client) GetRegisterUserData() *RegisterUserData {
	return c.account
}

// 创建客户端对象
func CreateClient(c *websocketv2.WebSocket) *Client {
	client := &Client{
		userData: util.CreateMap(),
	}
	client.WebSocket = c
	client.Connected = true
	// 创建Handle绑定

	client.OnUserOutCallback = client.OnUserOut
	client.OnWorkData = client.OnMessage
	return client
}
