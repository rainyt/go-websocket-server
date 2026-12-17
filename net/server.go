package net

import (
	"fmt"
	"net/http"
	"reflect"
	"sync"
	"time"
	"websocket_server/logs"
	"websocket_server/util"
	"websocket_server/websocketv2"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	jsoniter "github.com/json-iterator/go"
)

var CurrentServer *Server

// 空数据
type EmptyData struct{}

// 扩展方法绑定
type CallFunc struct {
	Api    any
	Method reflect.Method
}

// 调用接口
func (c *CallFunc) Call(client *Client, message *ClientMessage, data any) {
	if data == nil {
		data = EmptyData{}
	}
	args := []reflect.Value{
		reflect.ValueOf(c.Api),
		reflect.ValueOf(client),
		reflect.ValueOf(data),
	}
	v := c.Method.Func.Call(args)
	r := v[0].Interface()
	e := v[1].Interface()
	if e != nil {
		client.SendError(OP_ERROR, message.Op, e.(error).Error())
	} else if r != nil {
		client.SendToUserOp(&ClientMessage{
			Op:   message.Op,
			Data: r,
		})
	}
}

// 服务器方法
type Server struct {
	appsMu           sync.Mutex
	apps             map[string]*App      // 所有应用的管理网
	ConnectCounts    int                  // 当前连接数
	MaxConnectCounts int                  // 当前服务器最大连接数
	ExtendsApi       map[string]*CallFunc // 扩展方法
	OnClosedApi      map[string]*CallFunc // 客户端关闭扩展方法
}

// 扩展注册
func (s *Server) Register(extendsApi any) {
	// 反射类型值
	val := reflect.ValueOf(extendsApi)
	// 反射类型
	t := reflect.TypeOf(extendsApi)
	if val.Kind() == reflect.Ptr {
		val = val.Elem()
		t = t.Elem()
	}
	// 获得类型名称
	tName := t.Name()
	// 遍历所有方法
	for i := 0; i < val.NumMethod(); i++ {
		method := t.Method(i)
		id := tName + "." + method.Name
		logs.InfoM("Register:", id)
		switch method.Name {
		case "OnClosed":
			// 特定接口
			s.OnClosedApi[tName] = &CallFunc{
				Api:    extendsApi,
				Method: method,
			}
		default:
			// 注册方法
			s.ExtendsApi[id] = &CallFunc{
				Api:    extendsApi,
				Method: method,
			}
		}

	}
}

// 初始化服务器（全局单例，仅允许初始化一次）
func (s *Server) InitServer() {
	if CurrentServer != nil {
		logs.ErrorF("Server已初始化，忽略重复初始化")
		return
	}
	CurrentServer = s
	s.ExtendsApi = map[string]*CallFunc{}
	s.OnClosedApi = map[string]*CallFunc{}
	s.apps = make(map[string]*App)
}

// 开始侦听WebSocket服务器（ws）
func (s *Server) Listen(ip string, port int) {
	if CurrentServer == nil {
		s.InitServer()
	}
	fmt.Println("[WS]Server start:" + ip + ":" + fmt.Sprint(port))

	httpServer := gin.Default()
	httpServer.Any("/", upgradeToWebsocket)
	httpServer.GET("/hxonline", upgradeToWebsocket)
	httpServer.GET("/hxonline/v2", upgradeToWebsocket)
	httpServer.GET("/hello", healthCheck)
	// 使用自定义 http.Server 设置超时，防止慢客户端占用 goroutine
	svr := &http.Server{
		Addr:              ip + ":" + fmt.Sprint(port),
		Handler:           httpServer,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	if err := svr.ListenAndServe(); err != nil {
		logs.FatalF("服务器启动失败: %v", err)
	}
}

// 开始侦听TLS协议WebSocket服务器（wss）
func (s *Server) ListenTLS(ip string, port int) {
	if CurrentServer == nil {
		s.InitServer()
	}
	fmt.Println("[WS]Server start:" + ip + ":" + fmt.Sprint(port))

	httpServer := gin.Default()
	httpServer.Any("/", upgradeToWebsocket)
	httpServer.GET("/hxonline", upgradeToWebsocket)
	httpServer.GET("/hxonline/v2", upgradeToWebsocket)
	httpServer.GET("/hello", healthCheck)
	svr := &http.Server{
		Addr:              ip + ":" + fmt.Sprint(port),
		Handler:           httpServer,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	if err := svr.ListenAndServeTLS("tls.pem", "tls.key"); err != nil {
		logs.FatalF("服务器TLS启动失败: %v", err)
	}
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	// 解决跨域问题
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

// 健康检查接口
func healthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "ok",
		"msg":    "hello",
	})
}

// 将请求升级为WebSocket
func upgradeToWebsocket(c *gin.Context) {
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		// 记录详细上下文，方便定位是谁在发非 WebSocket 请求
		logs.ErrorF("WebSocket升级失败: %v, method=%s, path=%s, remote=%s, user-agent=%s, connection=%s, upgrade=%s",
			err, c.Request.Method, c.Request.URL.Path,
			c.Request.RemoteAddr, c.Request.Header.Get("User-Agent"),
			c.Request.Header.Get("Connection"), c.Request.Header.Get("Upgrade"))
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "this endpoint requires websocket upgrade",
		})
		return
	}

	client := websocketv2.CreateWebSocketClient(conn)
	CreateClient(client)
	client.Run(loginTimeout)
}

// 追加用户
func (s *Server) PushUser(c *Client) {
	c.getApp().users.Push(c)
}

// 获取App对象
func (s *Server) getApp(appid string) *App {
	s.appsMu.Lock()
	defer s.appsMu.Unlock()
	var app *App = s.apps[appid]
	if app == nil {
		app = &App{}
		app.initApp()
		s.apps[appid] = app
	}
	return app
}

type App struct {
	// 串行提交同一应用的指令、离线清理与帧事件，禁止在持锁时等待其他业务协程。
	mu           sync.Mutex
	users        *util.Array                  // 用户列表
	rooms        *util.Array                  // 房间列表
	matchs       *Matchs                      // 匹配管理
	usersSQL     *UserDataSQL                 // 用户数据库，管理已注册、登陆的用户基础信息
	msglist      *util.Array                  // 全服消息列表
	listeners    map[ClientAction]*util.Array // 统一通知侦听表（按OP分组）
	nextRoomId   int64                        // 下一个新房间ID（无复用ID时使用）
	freedRoomIds []int                        // 可复用的已释放房间ID栈
}

// 初始化App
func (s *App) initApp() {
	s.matchs = &Matchs{
		matchUsers:      util.CreateArray(),
		matchUsersGroup: util.CreateArray(),
	}
	s.users = util.CreateArray()
	s.rooms = util.CreateArray()
	s.msglist = util.CreateArray()
	s.listeners = map[ClientAction]*util.Array{}
	s.usersSQL = &UserDataSQL{
		users:    map[string]*RegisterUserData{},
		online:   make(map[int]*Client),
		reserved: make(map[int]*Client),
	}
}

// allocateRoomId 分配房间ID（优先复用已释放的ID，无可用时自增新ID）
func (s *App) allocateRoomId() int {
	if len(s.freedRoomIds) > 0 {
		// 复用最近释放的房间编号
		id := s.freedRoomIds[len(s.freedRoomIds)-1]
		s.freedRoomIds = s.freedRoomIds[:len(s.freedRoomIds)-1]
		return id
	}
	s.nextRoomId++
	return int(s.nextRoomId)
}

// recycleRoomId 回收房间ID供后续复用
func (s *App) recycleRoomId(id int) {
	s.freedRoomIds = append(s.freedRoomIds, id)
}

// removeRoom 从房间列表中移除房间并回收其ID（幂等，重复调用安全）
func (s *App) removeRoom(room *Room) {
	if room.removed {
		return
	}
	room.removed = true
	room.stopLoop()

	s.rooms.Remove(room)
	s.recycleRoomId(room.id)
	s.broadcastRoomListChanged()
}

// 发送全服消息
func (s *App) SendServerMsg(user *Client, message *ClientMessage) {
	// 动态类型使用Object引用
	serMsg := map[string]any{
		"uid":  user.uid,
		"data": message.Data,
	}
	s.msglist.Push(util.CreateObject(serMsg))
	// 全服消息仅保留100条消息
	if s.msglist.Length() > 100 {
		s.msglist.Remove(s.msglist.List[0])
	}
	s.notifyListeners(EVENT_GetServerMsg, serMsg, user)
}

// 添加侦听（按OP订阅服务器通知）
func (s *App) addListener(user *Client, op ClientAction) {
	arr, ok := s.listeners[op]
	if !ok {
		arr = util.CreateArray()
		s.listeners[op] = arr
	}
	if arr.IndexOf(user) == -1 {
		arr.Push(user)
	}
}

// 移除指定OP的侦听
func (s *App) removeListener(user *Client, op ClientAction) {
	arr, ok := s.listeners[op]
	if ok {
		arr.Remove(user)
	}
}

// 移除用户的所有侦听（断线时调用）
func (s *App) removeAllListeners(user *Client) {
	for _, arr := range s.listeners {
		arr.Remove(user)
	}
}

// 获取全部服消息列表
func (s *App) GetServerMsg(user *Client, newCounts int) {
	if newCounts > s.msglist.Length() {
		newCounts = s.msglist.Length()
	}

	if newCounts == 0 {
		// 返回空消息
		return
	}
	startIndex := s.msglist.Length() - newCounts
	for i := startIndex; i < s.msglist.Length(); i++ {
		o := s.msglist.List[i].(*util.Object)
		user.SendToUserOp(&ClientMessage{
			Op:   EVENT_GetServerMsg,
			Data: o.Data,
		})
	}

}

// 统一通知（按OP向所有订阅者推送）
func (s *App) notifyListeners(op ClientAction, data any, excludeUser ...*Client) {
	arr, ok := s.listeners[op]
	if !ok || arr.Length() == 0 {
		return
	}
	packet, err := jsoniter.ConfigCompatibleWithStandardLibrary.Marshal(ClientMessage{Op: op, Data: data})
	if err != nil {
		return
	}
	for _, v := range arr.List {
		u := v.(*Client)
		skip := false
		for _, ex := range excludeUser {
			if u == ex {
				skip = true
				break
			}
		}
		if !skip {
			u.SendToUser(packet)
		}
	}
}

// 广播房间列表变更通知（notifyListeners的便捷封装）
func (s *App) broadcastRoomListChanged() {
	s.notifyListeners(EVENT_RoomListChanged, map[string]any{
		"type": "roomListChanged",
	})
}

// 创建房间
func (s *App) CreateRoom(user *Client, option RoomConfigOption) *Room {
	if user.room != nil {
		return nil
	}

	create_uid := s.allocateRoomId()

	// 帧率：默认 30 FPS，允许客户端自定义（最低 1，最高 120，0 使用默认值）
	var fps float64 = normalizedFPS(option.fps)
	interval := float64(time.Second) / fps

	// 如果房间没有定义最大人数，则默认为10个
	if option.maxCounts <= 0 {
		option.maxCounts = 10
	} else if option.maxCounts > 100 {
		option.maxCounts = 100
	}

	room := Room{app: s,
		id:        create_uid,
		master:    user,
		interval:  time.Duration(interval),
		option:    &option,
		users:     util.CreateArray(),
		oldMsgs:   util.CreateArray(),
		userState: map[int]*ClientState{},
		roomState: &ClientState{
			Data: util.CreateMap(),
		},
		customData: util.CreateMap(),
	}
	s.rooms.Push(&room)
	room.JoinClient(user)
	return &room
}

// 加入房间
func (s *App) JoinRoom(user *Client, roomid int, password string) (*Room, error) {
	// 如果用户已经在房间中，则无法继续加入
	if user.room != nil {
		return nil, fmt.Errorf("已存在房间")
	}
	for _, v := range s.rooms.List {
		room := v.(*Room)
		if room.id == roomid {
			// 逐一校验加入条件，返回明确的错误信息
			if room.lock {
				return nil, fmt.Errorf("房间已锁定，无法进入")
			}
			if room.users.Length() >= room.option.maxCounts {
				return nil, fmt.Errorf("房间已满，无法进入")
			}
			if room.option.password != password {
				return nil, fmt.Errorf("房间密码错误，无法进入")
			}
			room.JoinClient(user)
			return room, nil
		}
	}
	return nil, fmt.Errorf("无法找到" + fmt.Sprint(roomid) + "房间")
}

// 退出房间
func (s *App) ExitRoom(c *Client) {
	if c.room != nil {
		room := c.room
		c.room.ExitClient(c)
		if room.users == nil || room.users.List == nil || room.users.Length() == 0 {
			s.removeRoom(room)
		}
	}
}

// 匹配房间
func (s *App) MatchRoom(c *Client) (*Room, error) {
	if c.room == nil {
		for _, v := range s.rooms.List {
			r := v.(*Room)
			if r.matchOption != nil && r.matchOption.matchClient(c) {
				// 匹配房间不会去匹配带密码的房间
				r2, err := s.JoinRoom(c, r.id, "")
				if err == nil {
					return r2, nil
				}
			}
		}
	}
	return nil, fmt.Errorf("已在房间内")
}

// 房间的基础信息
type RoomInfo struct {
	Id        int    `json:"id"`        // 房间id
	Counts    int    `json:"counts"`    // 当前人数
	MaxCounts int    `json:"maxCounts"` // 最大人数
	Password  bool   `json:"password"`  // 是否存在密码
	Master    string `json:"master"`    // 房主名称
	Lock      bool   `json:"lock"`      // 房间是否已锁定
	Data      any    `json:"data"`      // 对应customData数据
}

// 获取指定范围的房间列表状态（仅返回房间当前人数、房间ID、是否有密码等基础信息）
func (s *App) GetRoomList(page int, counts int) any {
	if counts <= 0 || page <= 0 {
		return nil
	}
	len := s.rooms.Length()
	allpage := (len-1)/counts + 1

	roomLen := s.rooms.Length()
	if page > 0 && page <= allpage && roomLen > 0 {
		// 开始截取的位置
		startIndex := (page - 1) * counts
		// 最后截取的位置
		endIndex := startIndex + counts
		if endIndex > roomLen {
			endIndex = roomLen
		}
		list := s.rooms.List[startIndex:endIndex]
		if list != nil {
			arr := []RoomInfo{}
			for _, v := range list {
				r := v.(*Room)
				arr = append(arr, RoomInfo{
					Id:        r.id,
					Counts:    r.users.Length(),
					MaxCounts: r.option.maxCounts,
					Password:  r.option.password != "",
					Master:    r.master.name,
					Lock:      r.lock,
					Data:      r.customData.Copy(),
				})
			}
			return arr
		}
	}
	return nil
}

// 根据房间ID查询房间列表
func (s *App) GetQueryRoomList(roomids []any) any {
	var ids map[int]bool = make(map[int]bool, len(roomids))
	for _, v := range roomids {
		switch n := v.(type) {
		case float64:
			if n == float64(int(n)) {
				ids[int(n)] = true
			}
		case int:
			ids[n] = true
		case int64:
			ids[int(n)] = true
		}
	}
	list := s.rooms.List
	if list != nil {
		arr := []RoomInfo{}
		for _, v := range list {
			r := v.(*Room)
			if ids[r.id] {
				arr = append(arr, RoomInfo{
					Id:        r.id,
					Counts:    r.users.Length(),
					MaxCounts: r.option.maxCounts,
					Password:  r.option.password != "",
					Master:    r.master.name,
					Lock:      r.lock,
					Data:      r.customData.Copy(),
				})
			}
		}
		return arr
	}
	return nil
}
