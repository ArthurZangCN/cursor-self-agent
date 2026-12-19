# cursor-wsl-phone

用手机查看并继续电脑上的 Cursor 会话。手机和节点都连到你自己部署的中继。中继地址和令牌由使用者填写，仓库里不保存这些值。

## 作用

- 手机列出这台电脑上的工作区和会话，并阅读会话内容。
- 在已有会话里发送消息后，节点把消息送进原来的 Cursor 会话，由该会话继续处理。
- 手机不指定模型时，沿用这个会话当前的模型和参数。指定模型时，只允许 Grok 和 Composer。
- 新建会话仍调用本机 `cursor-agent`。
- 会话页展示用户消息、思考、回复和工具调用。打开会话时会带上最近一次回复，避免只看到折叠的工具记录。

手机、中继、节点是三部分：

1. 中继 `bridge-server`：转发手机和节点之间的消息，校验令牌。
2. 节点 `bridge-node`：跑在 Cursor 所在的机器上，读取会话并执行手机发来的操作。
3. iOS App：填写中继地址和令牌后使用。

## 准备

- Go 1.24 或更新版本，用来编译中继和节点。
- 节点机器上已安装 Cursor，并且本机 Cursor 会话服务可用。新建会话还需要已登录的 `cursor-agent`。
- 自己生成一串足够长的随机令牌，中继、节点、手机使用同一串。不要把令牌写进仓库、聊天记录或安装包。

生成令牌示例：

```bash
openssl rand -hex 16
```

## 设置中继

在一台手机和节点都能访问的机器上运行。先只在内网验证，公网入口放在 TLS 后面。

```bash
export BRIDGE_TOKEN='自己生成的令牌'
go build -o dist/bridge-server ./cmd/server
./dist/bridge-server -listen :8080 -token "$BRIDGE_TOKEN"
```

可选参数：

- `-devices FILE`：绑定一台手机。第一次带登录标记的连接会写入该文件，之后只接受这台设备。
- `-app-dir DIR`：目录里放 `app.json` 和 `WSLBridge.ipa`，供 App 检查更新。
- `-tls-cert`、`-tls-key`：中继自己提供 HTTPS / WSS。

健康检查不需要令牌：`GET /health`。状态和 WebSocket 需要 `Authorization: Bearer <令牌>`。

交叉编译：

```bash
GOOS=linux GOARCH=amd64 go build -o dist/bridge-server-amd64 ./cmd/server
GOOS=linux GOARCH=arm64 go build -o dist/bridge-server-arm64 ./cmd/server
```

## 设置节点

在 Cursor 所在的机器上运行。`-server` 填中继的 WebSocket 地址，内网可用 `ws://`，公网用 `wss://`。

```bash
export BRIDGE_TOKEN='同一串令牌'
go build -o dist/bridge-node ./cmd/node
./dist/bridge-node \
  -server 'wss://relay.example/v1/ws' \
  -token "$BRIDGE_TOKEN"
```

可选：

- `-search DIR`：可重复，指定到哪里找 `.code-workspace`。默认只查当前用户主目录。
- `-agent PATH`：`cursor-agent` 路径，默认从 `PATH` 查找。
- `-install-hooks=false`：不改 `~/.cursor/hooks.json`。

节点默认会把 `hooks/bridge_hook.py` 合并进 `~/.cursor/hooks.json`，用来把正在运行的过程推到手机。节点没启动时，这个 hook 连不上会立刻返回。

已有会话通过本机 Cursor 会话服务继续。该服务的套接字默认在 `~/.grok/agent-host-daemon/daemon.sock`，会话库在 `~/.grok/agent-host-daemon/sessions/`。可用环境变量 `GROK_DAEMON_SOCK` 和 `GROK_DAEMON_SESSIONS` 改路径。

## 设置手机

1. 编译或取得安装包，按自己的方式签名后安装。
2. 打开 App，填写名称、中继地址和同一串令牌。
3. 地址示例：内网 `ws://中继地址:8080/v1/ws`，公网 `wss://你的域名/v1/ws`。
4. 连上后进入工作区和会话。底部输入框直接发送。模型保持「当前默认」时，沿用该会话正在使用的模型。

未签名包需要自行签名。App 把令牌放在系统钥匙串，不写进普通配置文件。

编译：

```bash
cd ios
xtool dev build --configuration release --ipa
```

## 本机检查协议

Linux 上的 URLSession 没有 WebSocket，所以先把中继帧存下来，再交给检查程序：

```bash
cd core && swift test
export BRIDGE_URL='ws://127.0.0.1:8080/v1/ws?role=phone'
export BRIDGE_TOKEN='自己的令牌'
export BRIDGE_FRAMES=/tmp/bridge-frames
go run ./cmd/frametap
cd core && swift run BridgeCheck
```

Go 测试：

```bash
go test ./...
```

需要核对某条本机会话的 daemon 历史时，再设置 `GROK_TEST_SESSION` 为该会话 ID。不设置时，这些用例会跳过。

## 安全注意

- 令牌只放在运行环境或手机钥匙串里，不要提交到 git。
- 公网必须使用 TLS。明文 `ws://` 只适合可信网络。
- 中继能把消息送进本机 Cursor 会话，拿到令牌的人就能继续这些会话。令牌泄露后立即更换，并重启中继和节点。
- 不要把本机 Cursor 登录态、会话库或中继令牌文件放进这个仓库。
