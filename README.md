# hxonline-server
> 原名 `go-websocket-server`，现已更名为 `hxonline-server`。

Golang 编写的 WebSocket 实时联机游戏服务器，提供通用的房间管理、帧同步、状态同步、匹配、座位等实时对战支持，与 Haxe 客户端 SDK [hxonline](https://github.com/rainyt/hxonline) 配套使用。

# WebSocket 底层
从 2.0 版本开始，底层使用 `gorilla/websocket`，不再使用自开发的 WebSocket 包。
`websocketv2` 中读写分为独立协程，写操作通过发送通道串行投递，支持带缓冲与超时的写入控制。

# 启动服务器

## 本地开发运行（debug 模式）
```shell
go run ./main.go --port 8888 --ip 0.0.0.0 --wss 0 --model debug
```

## 生产模式（日志写入文件）
```shell
go run ./main.go --port 8888 --ip 0.0.0.0 --wss 0 --model product
```

## 启动参数
| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `--port` | `8888` | 监听端口 |
| `--ip` | `0.0.0.0` | 监听地址 |
| `--wss` | `0` | 是否开启 WSS，`1` 开启，`0` 关闭 |
| `--model` | `debug` | 日志模式：`debug` / `product` |

## 构建与部署
```shell
make build     # 交叉编译 Linux amd64 二进制
make upload    # 上传到远程服务器
make run       # 远程启动服务
make stop      # 停止远程服务
make log       # 查看远程日志
```

Go 版本要求：1.19+。

# WSS
如果要使用 `wss` 协议，把 tls 证书（pem/key）放到根目录，命名为 `tls.pem` / `tls.key`，命令行 `--wss 1` 开启。
当前版本在 `tls.pem` / `tls.key` 不存在时，会自动生成一份 ECDSA 自签名证书（仅适合本地调试，生产环境请替换为正式证书）。

# 连接与健康检查
- WebSocket 升级路由：`/`、`/hxonline`、`/hxonline/v2`
- 健康检查：`GET /hello`，返回 `{"status":"ok","msg":"hello"}`
- 消息格式：`{op: int, data: any}`，JSON 编码

# 登录方式
连接后需先发送 `Login`（op=8），携带 `openid`、`username`、`appid`：
- 使用自定义唯一标识 + 用户名即可登录，不强制依赖服务端用户表
- 同一 `openid` 重复登录会踢掉旧连接（下发 `LOGIN_OUT_ERROR`），旧连接所在房间会无缝转移给新连接
- 不同 `appid` 之间用户、房间、匹配、全服消息完全隔离

# HaxeAPI
https://github.com/rainyt/hxonline

# 当前功能现状
- [x] 应用区分处理
    - [x] 根据 `appid` 将用户完全隔离（用户、房间、匹配、全服消息互不影响）
- [x] 用户管理
    - [x] 登录（`openid` + `username`，无需依赖用户数据）
    - [x] 更新自定义用户数据
    - [x] 通过 UID 获取用户数据
    - [x] 给指定用户发送独立消息
    - [x] 同账号重登顶号，并将房间状态无缝转移
- [x] 房间管理
    - [x] 创建房间
    - [x] 加入房间
    - [x] 退出房间
    - [x] 踢出房间（房主操作）
    - [x] 房间锁定 / 解锁
    - [x] 发送房间消息
    - [x] 获取房间信息
    - [x] 房间动态消息（离线、离开、加入、变更等）
    - [x] 房间密码、人数限制（上限 100）
    - [x] 更新房间自定义数据（房主操作）
    - [x] 更新房间信息（房主操作）
    - [x] 房间历史聊天记录
    - [x] 快速加入房间（匹配快速加入房间，满人或无法加入时自动创建新房间）
    - [x] 获取房间列表 / 按房间 ID 批量查询房间信息
    - [x] 房间列表变更通知（`EVENT_RoomListChanged`）
    - [x] 座位系统：加入自动分配座位，支持客户端换位并广播座位更新
    - [x] 僵尸房间与离线成员清理
- [x] 帧同步
    - [x] 上传帧数据
    - [x] 房间下发帧数据
    - [x] 启动帧同步 / 停止帧同步
    - [x] 停止帧同步但不解锁房间（适用于结算阶段）
    - [x] 支持自定义帧同步 FPS（1~120，默认 30，并作为匹配条件）
    - [x] 获取指定区域的帧数据
- [x] 状态同步
    - [x] 房间状态同步（全局数据同步，所有用户共享修改）
    - [x] 用户状态同步（单个用户数据同步）
    - [x] 状态数据大小限制（最多 1024 个键、64 KiB）
- [x] 匹配
    - [x] 根据规则匹配
        - [x] 字符串匹配验证
        - [x] 整数范围匹配验证
        - [x] 匹配所需人数
        - [x] 匹配帧率（FPS）
    - [x] 匹配用户 / 匹配房间
    - [x] 取消匹配用户
    - [x] 匹配成功自动创建房间
- [x] 全服消息
    - [x] 发送全服消息
    - [x] 开始侦听 / 取消侦听全服消息
    - [x] 获取全服历史消息（保留最近 100 条）
- [x] 扩展
    - [x] 扩展服务 API（`Server.Register`，客户端通过 `ExtendsCall` 调用，支持 `OnClosed` 断开回调）
- [ ] 待完善
    - [ ] 扩展 WebSocket 类型
    - [ ] 服务器总人数限制配置（默认 5000 人）
