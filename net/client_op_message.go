package net

import (
	"fmt"
	"time"
	"websocket_server/logs"
	"websocket_server/util"

	jsoniter "github.com/json-iterator/go"
)

const loginTimeout = 10 * time.Second // 未登录连接的最大存活时间

// 消息处理
func (c *Client) OnMessage(data []byte) {
	// 解析API操作
	var message *ClientMessage = &ClientMessage{}
	var err error
	// 如果是二进制数据，则需要解析处理，第一位是op操作符，剩余的是内容
	err = jsoniter.ConfigCompatibleWithStandardLibrary.Unmarshal(data, &message)
	// 如果无法以JSON解析时，则使用二进制解析
	if err != nil {
		if len(data) == 0 {
			c.SendError(OP_ERROR, 0, "空消息")
			return
		}
		op := ClientAction(data[0])
		content := data[1:]
		message = &ClientMessage{Op: op}
		err = jsoniter.ConfigCompatibleWithStandardLibrary.Unmarshal(content, &message.Data)
	}
	if err == nil {
		if message == nil {
			c.SendError(DATA_ERROR, 0, "消息不能为空")
			return
		}
		// 大响应使用独立快照，在应用锁释放后编码，避免阻塞其他房间。
		var response *ClientMessage
		defer func() {
			if response != nil {
				c.SendToUserOp(response)
			}
		}()
		if c.app == nil {
			if message.Op != Login {
				c.SendError(LOGIN_ERROR, message.Op, "请先登录")
				return
			}
			var appID string = util.GetMapValueToString(message.Data, "appid")
			var openID string = util.GetMapValueToString(message.Data, "openid")
			var name string = util.GetMapValueToString(message.Data, "username")
			if appID == "" || openID == "" || name == "" || len(appID) > 256 || len(openID) > 512 || len(name) > 256 {
				c.SendError(LOGIN_ERROR, Login, "appid、openid或username为空或过长")
				return
			}
			c.appid = appID
			c.app = CurrentServer.getApp(appID)
			c.app.mu.Lock()
			defer c.app.mu.Unlock()
			c.MarkLoggedIn()
			c.app.users.Push(c)
			c.app.usersSQL.login(c, openID, name)
		} else {
			c.app.mu.Lock()
			defer c.app.mu.Unlock()
			if !c.Connected {
				return
			}
		}
		if message.Op == Login {
			c.SendToUserOp(&ClientMessage{Op: Login, Data: map[string]any{"uid": c.uid}})
			return
		}
		switch message.Op {
		case SwitchSeat:
			if c.room != nil {
				targetSeat := util.GetMapValueToInt(message.Data, "seat")
				err := c.room.SwitchSeat(c, targetSeat)
				if err != nil {
					c.SendError(OP_ERROR, message.Op, err.Error())
				}
			} else {
				c.SendError(OP_ERROR, message.Op, "不在房间中，无法更换座位")
			}
		case Message:
			// 接收到消息
			return
		case CreateRoom:
			if c.matchOption != nil {
				c.SendError(JOIN_ROOM_ERROR, message.Op, "正在匹配中")
				return
			}
			// 创建一个房间（客户端可传入 fps 自定义帧率，不传则默认 30）
			room := c.getApp().CreateRoom(c, RoomConfigOption{
				fps: float64(util.GetMapValueToInt(message.Data, "fps")),
			})

			if room != nil {
				// 创建成功
				c.SendToUserOp(&ClientMessage{
					Op: CreateRoom,
					Data: map[string]any{
						"id": room.id,
					},
				})
			} else {
				// 创建失败
				c.SendError(CREATE_ROOM_ERROR, message.Op, "房间已存在，无法创建")
			}
		case GetRoomData:
			// 获取房间信息
			if c.room != nil {
				response = &ClientMessage{Op: GetRoomData, Data: c.room.GetRoomData()}
			} else {
				c.SendError(GET_ROOM_ERROR, message.Op, "不存在房间信息")
			}
		case JoinRoom:
			if c.matchOption != nil {
				c.SendError(JOIN_ROOM_ERROR, message.Op, "正在匹配中")
				return
			}
			if c.room != nil {
				c.SendError(JOIN_ROOM_ERROR, message.Op, "已存在房间，无法加入")
			} else {
				id := util.GetMapValueToInt(message.Data, "id")
				password := util.GetMapValueToString(message.Data, "password")
				room, err := c.getApp().JoinRoom(c, id, password)
				if err == nil {
					c.SendToUserOp(&ClientMessage{
						Op: JoinRoom,
						Data: map[string]any{
							"id": room.id,
						}},
					)
				} else {
					c.SendError(JOIN_ROOM_ERROR, message.Op, err.Error())
				}
			}
		case ExitRoom:
			if c.room != nil {
				c.room.ExitClient(c)
				c.SendToUserOp(&ClientMessage{
					Op: ExitRoom,
				})
			} else {
				c.SendError(EXIT_ROOM_ERROR, message.Op, "退出房间失败")
			}
		case StartFrameSync:
			// 开始帧同步
			if c.room != nil {
				c.room.StartFrameSync()
				c.SendToUserOp(&ClientMessage{
					Op: StartFrameSync,
				})
			} else {
				c.SendError(START_FRAME_SYNC_ERROR, message.Op, "房间不存在，无法启动帧同步")
			}
		case StopFrameSync:
			// 开始停止帧同步
			if c.room != nil {
				c.room.StopFrameSync(false)
				c.SendToUserOp(&ClientMessage{
					Op: StopFrameSync,
				})
			} else {
				c.SendError(STOP_FRAME_SYNC_ERROR, message.Op, "房间不存在，无法停止帧同步")
			}
		case StopFrameSyncWithoutUnlock:
			if c.room != nil {
				c.room.StopFrameSync(true)
				c.SendToUserOp(&ClientMessage{
					Op: StopFrameSyncWithoutUnlock,
				})
			} else {
				c.SendError(STOP_FRAME_SYNC_ERROR, message.Op, "房间不存在，无法停止帧同步")
			}
		case UploadFrame:
			if c.room != nil && c.room.frameSync {
				// 缓存到用户数据中
				if len(c.frames) >= 128 || c.inputBytes+len(data) > 64<<10 {
					c.SendError(UPLOAD_FRAME_ERROR, message.Op, "单帧输入超限")
					return
				}
				c.inputBytes += len(data)
				c.frames = append(c.frames, message.Data)
				c.SendToUserOp(&ClientMessage{
					Op: UploadFrame,
				})
			} else {
				c.SendError(UPLOAD_FRAME_ERROR, message.Op, "上传帧同步数据错误")
			}
		case SendToUser:
			// 仅给某个玩家转发某些信息
			id := util.GetMapValueToInt(message.Data, "uid")
			data := util.GetMapValueToAny(message.Data, "data")
			user := c.app.usersSQL.online[id]
			if user != nil {
				user.SendToUserOp(&ClientMessage{
					Op: UserMessage,
					Data: map[string]any{
						"uid":  c.uid,
						"data": data,
					},
				})
			} else {
				c.SendError(OP_ERROR, message.Op, "当前用户不在线")
			}
		case RoomMessage:
			// 转发房间信息
			if c.room != nil {
				c.room.recordRoomMessage(message)

				// 处理角色选择状态同步请求
				dataMap, isMap := message.Data.(map[string]any)
				if isMap {
					msgType := util.GetMapValueToString(dataMap, "type")
					if msgType == "requestRoleSelectState" {
						// 收集房间内所有用户的状态并返回
						response := map[string]any{
							"type":   "roleSelectUpdate",
							"action": "syncState",
						}

						for uid, state := range c.room.userState {
							if state != nil && state.Data != nil {
								// 获取用户的角色选择状态
								allData := state.Data.Copy()
								selectedIndex := util.GetMapValueToInt(allData, "selectedIndex")
								groupIndex := util.GetMapValueToInt(allData, "groupIndex")
								isLocked := util.GetMapValueToInt(allData, "isLocked")
								role := util.GetMapValueToAny(allData, "role")

								// 找到对应的座位
								for _, v := range c.room.users.List {
									user := v.(*Client)
									if user.uid == uid {
										if user.seat == 1 {
											response["p1Index"] = selectedIndex
											response["p1GroupIndex"] = groupIndex
											response["p1Locked"] = isLocked
											if role != nil {
												response["p1Role"] = role
											}
										} else if user.seat == 2 {
											response["p2Index"] = selectedIndex
											response["p2GroupIndex"] = groupIndex
											response["p2Locked"] = isLocked
											if role != nil {
												response["p2Role"] = role
											}
										}
										break
									}
								}
							}
						}

						// 发送同步状态给请求者
						c.SendToUserOp(&ClientMessage{
							Op:   RoomMessage,
							Data: response,
						})
						return
					} else if msgType == "cancelRoleSelect" {
						// 角色选择取消，转发给所有成员
						c.room.SendToAllUserOp(&ClientMessage{
							Op: RoomMessage,
							Data: map[string]any{
								"uid":  c.uid,
								"data": message.Data,
							},
						}, c)
						c.SendToUserOp(&ClientMessage{
							Op: RoomMessage,
						})
						return
					}
				}

				// 需要知道是哪个用户发的数据
				c.room.SendToAllUserOp(&ClientMessage{
					Op: RoomMessage,
					Data: map[string]any{
						"uid":  c.uid,
						"data": message.Data,
					},
				}, c)
				c.SendToUserOp(&ClientMessage{
					Op: RoomMessage,
				})
			} else {
				c.SendError(SEND_ROOM_ERROR, message.Op, "房间不存在")
			}
		case CannelMatchUser:
			// 取消匹配用户
			c.getApp().matchs.cannelMatchUser(c)
			c.SendToUserOp(&ClientMessage{
				Op: CannelMatchUser,
			})
		case MatchUser:
			if c.room != nil {
				c.SendError(MATCH_ERROR, message.Op, "已在房间中，无法匹配")
				return
			}
			// 匹配用户
			num := util.GetMapValueToInt(message.Data, "number")
			if num <= 1 || num > 100 {
				c.SendError(MATCH_ERROR, message.Op, "匹配人数应为2至100人")
				return
			}
			option := &MatchOption{}
			b2 := util.SetJsonTo(&message.Data, option)
			if b2 {

				b := c.getApp().matchs.matchUser(c, option)
				if !b {
					c.SendError(MATCH_ERROR, message.Op, "已在匹配列表中")
				} else {
					c.SendToUserOp(&ClientMessage{
						Op: MatchUser,
					})
				}
			} else {
				c.SendError(MATCH_ERROR, message.Op, "匹配参数错误")
			}
		case UpdateUserData:
			// 更新用户信息
			obj, bool := message.Data.(map[string]any)
			if bool {
				if !c.mergeState(c.userData, obj, message.Op) {
					return
				}
				c.SendToUserOp(&ClientMessage{
					Op: UpdateUserData,
				})
				// 如果存在房间时，应该同步到房间中的每个人
				if c.room != nil {
					c.room.SendToAllUserOp(&ClientMessage{
						Op: UpdateRoomUserData,
						Data: map[string]any{
							"uid":  c.uid,
							"data": message.Data,
						},
					}, c)
				}
			} else {
				c.SendError(UPDATE_USER_ERROR, message.Op, "无效的操作数据")
			}
		case GetRoomOldMessage:
			// 获取房间的历史消息记录
			if c.room != nil {
				response = &ClientMessage{Op: GetRoomOldMessage, Data: map[string]any{"list": append([]any{}, c.room.oldMsgs.List...)}}
			} else {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			}
		case LockRoom:
			// 更新房间自定义信息，房主操作
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				if c.room.master == c {
					c.room.lock = true
					c.getApp().broadcastRoomListChanged()
					c.SendToUserOp(&ClientMessage{
						Op: LockRoom,
					})
				} else {
					c.SendError(ROOM_PERMISSION_DENIED, message.Op, "需要房主操作")
				}
			}
		case UnlockRoom:
			// 更新房间自定义信息，房主操作
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				if c.room.master == c {
					c.room.lock = false
					c.getApp().broadcastRoomListChanged()
					c.room.cleanZombieClients()
					c.SendToUserOp(&ClientMessage{
						Op: LockRoom,
					})
				} else {
					c.SendError(ROOM_PERMISSION_DENIED, message.Op, "需要房主操作")
				}
			}
		case UpdateRoomCustomData:
			// 更新房间自定义信息，房主操作
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				if c.room.master == c {
					patch, ok := message.Data.(map[string]any)
					if !ok {
						c.SendError(DATA_ERROR, message.Op, "房间数据格式错误")
						return
					}
					if !c.mergeState(c.room.customData, patch, message.Op) {
						return
					}
					c.SendToUserOp(&ClientMessage{
						Op: UpdateRoomCustomData,
					})
					c.room.onRoomChanged()
					c.getApp().broadcastRoomListChanged()
				} else {
					c.SendError(ROOM_PERMISSION_DENIED, message.Op, "需要房主操作")
				}
			}
		case UpdateRoomOption:
			// 更新房间的固定信息，人数、密码等
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				if c.room.master == c {
					m, b := message.Data.(map[string]any)
					if b {
						c.room.updateRoomData(RoomConfigOption{
							maxCounts: util.GetMapValueToInt(m, "maxCounts"),
							password:  util.GetMapValueToString(m, "password"),
						})
						c.SendToUserOp(&ClientMessage{
							Op: UpdateRoomOption,
						})
						c.room.onRoomChanged()
						c.getApp().broadcastRoomListChanged()
					} else {
						c.SendError(DATA_ERROR, message.Op, "数据结构错误")
					}
				} else {
					c.SendError(ROOM_PERMISSION_DENIED, message.Op, "需要房主操作")
				}
			}
		case KickOut:
			// 踢人流程
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				if c.room.master == c {
					m, b := message.Data.(map[string]any)
					if b {
						uid := util.GetMapValueToInt(m, "uid")
						if uid == c.room.master.uid {
							c.SendError(ROOM_PERMISSION_DENIED, message.Op, "无法踢出房主")
						} else {
							c.room.kickOut(uid)
						}
					} else {
						c.SendError(DATA_ERROR, message.Op, "数据结构错误")
					}
				} else {
					c.SendError(ROOM_PERMISSION_DENIED, message.Op, "需要房主操作")
				}
			}
		case GetFrameAt:
			// 获取范围帧数据 Bate
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				m, b := message.Data.(map[string]any)
				if b {
					start := util.GetMapValueToInt(m, "start")
					end := util.GetMapValueToInt(m, "end")
					frames, ok := c.room.history.query(start, end)
					if !ok {
						c.SendError(DATA_ERROR, message.Op, "帧区间无效、已过期或过大")
						return
					}
					response = &ClientMessage{Op: GetFrameAt, Data: append(frames[:0:0], frames...)}
				} else {
					c.SendError(DATA_ERROR, message.Op, "数据结构错误")
				}
			}
		case SetRoomState:
			// 同步房间状态
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				m, b := message.Data.(map[string]any)
				if b {
					if !c.mergeState(c.room.roomState.Data, m, message.Op) {
						return
					}
					// 需要把更改数据下发给其他的所有人
					c.room.SendToAllUserOp(&ClientMessage{
						Op:   RoomStateUpdate,
						Data: m,
					}, c)
					// 通知更改成功
					c.SendToUserOp(&ClientMessage{
						Op: SetRoomState,
					})
				} else {
					c.SendError(DATA_ERROR, message.Op, "数据结构错误")
				}
			}
		case SetClientState:
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				m, b := message.Data.(map[string]any)
				if b {
					u, e := c.room.userState[c.uid]
					if !e || u == nil {
						u = &ClientState{
							Data: util.CreateMap(),
						}
					}
					if !c.mergeState(u.Data, m, message.Op) {
						return
					}
					c.room.userState[c.uid] = u
					// 需要把更改数据下发给其他的所有人
					c.room.SendToAllUserOp(&ClientMessage{
						Op: ClientStateUpdate,
						Data: map[string]any{
							"uid":  c.uid,
							"data": m,
						},
					}, c)
					// 通知更改成功
					c.SendToUserOp(&ClientMessage{
						Op: SetClientState,
					})
				} else {
					c.SendError(DATA_ERROR, message.Op, "数据结构错误")
				}
			}
		case ResetRoom:
			// 重置房间状态
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				// 停止帧同步，同时清空帧缓存
				c.room.StopFrameSync(false)
				c.room.history = frameHistory{}
				// 重置房间状态
				c.room.roomState = &ClientState{
					Data: util.CreateMap(),
				}
				// 重置用户状态
				c.room.userState = map[int]*ClientState{}
				c.SendToUserOp(&ClientMessage{
					Op: ResetRoom,
				})
			}
		case SetRoomMatchOption:
			// 设置匹配参数
			if c.room == nil {
				c.SendError(ROOM_NOT_EXSIT, message.Op, "房间不存在")
			} else {
				if c.room.master == c {
					var option MatchOption
					b := util.SetJsonTo(message.Data, &option)
					if b {
						c.room.matchOption = &option
						c.SendToUserOp(&ClientMessage{Op: SetRoomMatchOption})
					} else {
						c.SendError(DATA_ERROR, message.Op, "数据结构错误")
					}
				} else {
					c.SendError(ROOM_PERMISSION_DENIED, message.Op, "需要房主操作")
				}
			}
		case MatchRoom:
			// 匹配房间
			if c.matchOption != nil {
				c.SendError(MATCH_ERROR, message.Op, "正在匹配中")
				return
			}
			var matchOption *MatchOption = &MatchOption{}
			if !util.SetJsonTo(message.Data, matchOption) || matchOption.Number < 0 || matchOption.Number > 100 {
				c.SendError(MATCH_ERROR, message.Op, "匹配配置无效")
				return
			}
			if c.room != nil {
				c.room.ExitClient(c)
			}

			c.matchOption = matchOption
			r, err := c.getApp().MatchRoom(c)
			if err == nil {
				logs.InfoM("match room success", c.name)
				c.SendToUserOp(&ClientMessage{
					Op: MatchRoom,
					Data: map[string]any{
						"id": r.id,
					}},
				)
			} else {
				// 当不存在匹配房间时，如果是自动创建房间时，则开始读取
				logs.InfoM("match room success, create new room", c.name)
				r2 := c.getApp().CreateRoom(c, RoomConfigOption{maxCounts: matchOption.Number, password: "", fps: matchOption.FPS})
				r2.matchOption = matchOption

				c.SendToUserOp(&ClientMessage{
					Op: MatchRoom,
					Data: map[string]any{
						"id": r2.id,
					}},
				)
			}
			c.matchOption = nil
		case GetRoomList:
			// 获取房间列表
			page := util.GetMapValueToInt(message.Data, "page")
			counts := util.GetMapValueToInt(message.Data, "counts")
			if counts < 1 || counts > 100 || page < 1 {
				c.SendError(DATA_ERROR, message.Op, "页码或每页数量无效")
				return
			}
			var rooms any = c.app.GetRoomList(page, counts)
			if rooms == nil {
				rooms = []RoomInfo{}
			}
			response = &ClientMessage{Op: GetRoomList, Data: map[string]any{"onlineCounts": c.app.users.Length(), "list": rooms}}
		case SendServerMsg:
			// 发送全服消息
			c.getApp().SendServerMsg(c, message)
			c.SendToUserOp(&ClientMessage{
				Op: SendServerMsg,
			})
		case ListenerServer:
			// 统一侦听服务器通知（data中可指定op，默认为EVENT_GetServerMsg）
			targetOp := ClientAction(util.GetMapValueToInt(message.Data, "op"))
			if targetOp == 0 {
				targetOp = EVENT_GetServerMsg
			}
			if targetOp != EVENT_GetServerMsg && targetOp != EVENT_RoomListChanged {
				c.SendError(OP_ERROR, message.Op, "不支持的订阅事件")
				return
			}
			c.getApp().addListener(c, targetOp)
			c.SendToUserOp(&ClientMessage{
				Op: ListenerServer,
			})
		case CannelListenerServer:
			// 统一取消侦听服务器通知（data中可指定op，默认为EVENT_GetServerMsg）
			targetOp := ClientAction(util.GetMapValueToInt(message.Data, "op"))
			if targetOp == 0 {
				targetOp = EVENT_GetServerMsg
			}
			c.getApp().removeListener(c, targetOp)
			c.SendToUserOp(&ClientMessage{
				Op: CannelListenerServer,
			})
		case GetUserDataByUID:
			// 通过UID获取用户数据
			uid := util.GetMapValueToInt(message.Data, "uid")
			userdata := c.app.usersSQL.online[uid]
			if userdata != nil {
				c.SendToUserOp(&ClientMessage{
					Op: message.Op,
					Data: map[string]any{
						"data": userdata.userData,
						"name": userdata.name,
						"uid":  uid,
					},
				})
			} else {
				c.SendError(OP_ERROR, message.Op, "用户数据无法获取")
			}
		case GetServerOldMsg:
			// 获取历史全服消息
			counts := util.GetMapValueToInt(message.Data, "counts")
			if counts > 0 {
				c.getApp().GetServerMsg(c, counts)
				c.SendToUserOp(&ClientMessage{
					Op: GetServerOldMsg,
				})
			} else {
				c.SendError(OP_ERROR, message.Op, "无效的counts数量")
			}
		case ExtendsCall:
			// 扩展方法调用
			mName := util.GetMapValueToString(message.Data, "f")
			api, b := CurrentServer.ExtendsApi[mName]
			if b {
				api.Call(c, message, util.GetMapValueToAny(message.Data, "d"))
			} else {
				c.SendError(OP_ERROR, message.Op, "无效扩展方法")
			}
		case QueryRoomList:
			roomidsRaw := util.GetMapValueToAny(message.Data, "roomids")
			roomids, ok := roomidsRaw.([]any)
			if ok && len(roomids) <= 100 && roomids != nil {
				roomInfo := c.getApp().GetQueryRoomList(roomids)
				if roomInfo == nil {
					roomInfo = []any{}
				}
				response = &ClientMessage{Op: QueryRoomList, Data: map[string]any{"list": roomInfo}}
			} else {
				c.SendError(OP_ERROR, message.Op, "roomids参数错误")
			}
		default:
			c.SendError(OP_ERROR, message.Op, "无效的操作指令："+fmt.Sprint(message.Op))
		}
	} else {
		c.SendError(DATA_ERROR, 0, "无法解析消息")
	}
}

// 同一应用的状态在业务锁内更新，避免限额校验与写入之间出现并发修改。
func (c *Client) mergeState(target *util.Map, patch map[string]any, op ClientAction) bool {
	if target.MergeLimited(patch, 1024, 64<<10) {
		return true
	}
	c.SendError(DATA_ERROR, op, "状态超过1024个键或64 KiB")
	return false
}
