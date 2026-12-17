package net

// 账号资料不持有连接，保证掉线后可以回收整个传输层。
type RegisterUserData struct {
	uid        int
	userName   string
	CustomData any
}

// 所有索引在所属应用的业务锁下更新。
type UserDataSQL struct {
	create_uid_index int
	users            map[string]*RegisterUserData
	online           map[int]*Client
	reserved         map[int]*Client
}

func (u *UserDataSQL) login(c *Client, openID string, name string) {
	var account *RegisterUserData = u.users[openID]
	if account == nil {
		u.create_uid_index++
		account = &RegisterUserData{uid: u.create_uid_index}
		u.users[openID] = account
	}
	account.userName = name
	c.account = account
	c.uid = account.uid
	c.name = name
	var old *Client = u.online[c.uid]
	if old == nil {
		old = u.reserved[c.uid]
	}
	u.online[c.uid] = c
	if old == nil {
		return
	}
	if old.expiry != nil {
		old.expiry.Stop()
		delete(u.reserved, c.uid)
	}
	if r := old.room; r != nil && !r.removed {
		// 原位交接，避免唯一成员短暂离房导致房间编号被回收。
		for i, v := range r.users.List {
			if v == old {
				r.users.List[i] = c
				c.room, c.seat, c.userData, c.frames, c.inputBytes = r, old.seat, old.userData, old.frames, old.inputBytes
				old.room = nil
				if r.master == old {
					r.master = c
				}
				c.SendToUserOp(&ClientMessage{Op: GetRoomData, Data: r.GetRoomData()})
				r.onRoomChanged()
				break
			}
		}
	}
	if old.WebSocket != nil {
		old.SendError(LOGIN_OUT_ERROR, Login, "用户已在其他地方登录")
		old.detach()
		old.Close()
	}
}
