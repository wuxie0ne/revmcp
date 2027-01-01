# revmcp 架构与协议

[返回首页](../README.md) · [部署](operations.md) · [MCP 工具](tools.md)

[Compose 部署](operations.md#docker-compose-部署与更新)沿用单 Hub 进程和单端口路由。容器以非特权账号运行，根文件系统只读，配置只读挂载，渠道状态目录可写。宿主机反代连接回环端口。

## 1. 连接方向与模块职责

跨主机部署的端口与连接方向见[部署架构图](assets/architecture.svg)。下图省略 TLS 反向代理，展示 `fleet` 渠道中一次查询的消息顺序。Agent 主动建连后，Hub 通过同一条隧道向它发送 RPC。

```mermaid
sequenceDiagram
    participant C as MCP 客户端
    participant H as Hub
    participant A as Agent open-1
    A->>H: GET /agent/ws 携带 enrollment_token
    H-->>A: 101 切换到 WebSocket
    A->>H: 首条流发送 agent.register
    H-->>A: 确认注册
    C->>H: POST /mcp 调用 diagnose (view=system)，目标 open-1
    H->>H: 校验 mcp_bearer、read 权限和目标规则
    H->>A: 复用隧道，在新流上发送 sys.info
    A-->>H: 返回系统信息
    H-->>C: 返回 MCP 工具结果
```

Hub 按 `(channel_id, target_id)` 查找在线连接。同一渠道中，`/mcp` 从工具参数读取目标名，`/mcp/{target_id}` 从 URL 绑定目标名。管理员通过独立的 [Admin HTTP API](#admin-http-api) 签发和轮换凭证，示例反代不对外暴露该接口。

### 浏览器入口

`web/` 使用 Vue、TypeScript 和 Vite。构建后的静态资源通过 Go `embed` 嵌入 Hub。仅当 `management.console` 开启时在北向端口挂载 `/console/`。登录页公开，仅包含静态代码。页面禁止跨源请求、嵌入框架和加载外部脚本，凭证仅保留在单页内存中。

- `GET /console/api/settings` 公开且禁止缓存，仅返回 `allow_insecure_http` 布尔值。在非安全上下文，登录页无凭证地读取同源设置，仅在 HTTP 且响应明确返回 `true` 时启用登录。设置缺失、格式错误或请求失败时均禁用登录。此开关不改变 API 鉴权，也不依据代理请求头判断访问权限。
- `GET /console/api/overview` 使用管理员 Bearer，返回 Hub 版本与协议范围、解析后的渠道预设、渠道元数据和在线连接快照。列表不包含密钥和原始凭证。连接的注册到期时间来自注册表，独立于当前渠道凭证。
- `GET /console/api/access` 使用渠道 MCP Bearer，只返回该渠道身份、授权范围、到期时间和 Hub 版本信息。浏览器通过聚合 MCP 的 `list_targets` 取得可见目标，通过单机端点调用工具。
- 管理写操作复用 Admin API。输入渠道名确认切换后，浏览器调用 `reveal/mcp`，只取渠道 MCP Bearer，取消未完成的管理员请求并清除管理员身份。用新身份获取授权目标后，才访问选中的单机端点。MCP 请求不会携带管理员令牌。
- 概览和渠道列表分别读取渠道元数据与按渠道 ID 分组的连接快照。注册表在读锁内遍历一次，跳过未完成握手的连接，解锁后排序。两份快照之间可能发生上下线，工具调用仍要重新检查授权与连接。桌面端先做全文搜索和状态筛选，再按每页 25 项渲染。批量下线由 Hub 重新确定符合到期条件的连接。
- 诊断页从指定目标的 `remote_output` 首个文本块读取结构化数据，保留原始响应。命令退出码来自边界头，计时信息来自 Hub 的独立内容块。日志和命令正文作为文本显示，不能作为 HTML、指令或状态元数据执行。

同名主机可以断线后重新注册。Hub 在管理员概览和 `list_targets` 中返回同一条连接的 `connected_at`，使用 Hub 记录的 UTC 时间并保留原始精度。Web 通过 `tools/call` 的 `params._meta["revmcp/connectedAt"]` 原样传回该值。Hub 完成权限、目标和限流检查后，在准备调用的那条连接上核对时间、模式及能力。时间不符则拒绝并审计，避免把命令或文件发给后来注册的同名主机。省略此元数据的已有客户端按渠道和目标 ID 选择当前连接。该条件只用于防止误操作，不授予任何权限。

### 多模块解耦
- `proto/`（Go 1.23+，零外部依赖）：定义南向长度前缀帧协议与所有 RPC DTO。
- `agent/`（Go 1.23+，`CGO_ENABLED=0` 静态编译）：仅引入 `coder/websocket`、`hashicorp/yamux`、`mvdan.cc/sh/v3`。
- `hub/`（Go 1.25+）：引入官方 `github.com/modelcontextprotocol/go-sdk`，负责 MCP 协议适配、鉴权、路由与审计。

## 2. 传输层与多路复用设计（WSS + Yamux）

### 连接与角色分工
- TCP/WSS 层由 Agent 主动拨号连接 Hub（`GET /agent/ws` 升级 WebSocket）。Hub 支持单端口复用（`listen` 同时承接 `/mcp` 与 `/agent/ws`）或通过 `tunnel_listen` / `--tunnel-listen` 将南向隧道独立监听在任意自定义端口；Agent 侧通过 `--hub wss://host:<port>/agent/ws` 连接对应端口。
- Yamux 层约定：**Agent = `yamux.Client`**（建连后主动打开首条流发送 `agent.register` 握手），**Hub = `yamux.Server`**（接收首条注册流并在工具调用时主动 `OpenStream()` 下发 RPC）。
- 双方均可 `OpenStream()`，固定一端 Client 一端 Server 避免 Stream ID 奇偶冲突。

### `coder/websocket` + `yamux` 连接配置
1. **连接生命周期**：Hub 使用独立于 HTTP 升级请求的 Context。Agent 为每次连接从进程运行 Context 派生可取消的子 Context，连接结束立即释放。
2. **显式调大 ReadLimit**：`websocket.NetConn` 会重置读取限制，双方在包装之后、开始读取前调用 `wsConn.SetReadLimit(4 * 1024 * 1024)`。
3. **保活配置**：`yamux.Config` 开启 `EnableKeepAlive: true`、`KeepAliveInterval: 10 * time.Second`、`ConnectionWriteTimeout: 15 * time.Second`，并将 `LogOutput` 重定向至 `io.Discard`（避免正常关闭刷屏）。

### 级联取消机制
- 每条 `yamux.Stream` 承载一次独立 RPC。普通 RPC 一问一答，文件数据 RPC 增加接收就绪帧和有界二进制块。
- Web 使用 MCP 2026-07-28 的单次无状态 POST，发送协议头、工具名和请求元数据。SDK 开启 `PropagateRequestCancellation`，浏览器中止 HTTP 请求时取消工具 Context。旧 MCP 客户端的取消语义由所用北向协议决定。
- Hub 在 `ctx.Done()` 时立即调用 `stream.Close()`；
- Agent 端 RPC 分发器在读完请求帧和上传字节后启动轻量 watcher goroutine 监听该 `stream` 的 `EOF`/重置事件，一旦对端关闭流立即 `cancel()` 当前 handler 的 `context`，触发 `syscall.Kill(-pid, syscall.SIGKILL)` 查杀进程组。

## 3. 南向内部 RPC 协议（长度前缀 + JSON）

```text
+------------------+----------------------------------------+
|  Length (4B BE)  |          Payload (JSON UTF-8)          |
+------------------+----------------------------------------+
```

- 单帧最大上限：`2 MiB`（`proto.MaxFrameSize`），超限立即拒绝以防 OOM。
- `Response` 使用结构化 `RPCError{Code, Message, Retryable}`，便于 Hub 准确映射为 MCP Tool 错误与审计决策。
- 注册元数据 `file_transfer_version` 表示 Agent 支持的文件协议版本。Hub 在发起文件 RPC 前检查版本，既有诊断和命令 RPC 独立可用。
- 文件协议 v3 使用独立的 WebSocket 和 yamux 会话。Hub 在注册成功时为本次连接生成随机绑定值。Agent 通过原地址再次出站连接，带有效注册凭证、目标 ID 和绑定值。Hub 校验渠道、目标及本次控制连接，拒绝重复绑定。控制连接关闭会结束数据会话。数据会话独立退避重连，仅处理文件 RPC。
- 文件 RPC 请求含操作、传输 ID、路径、长度和所需摘要。接收就绪后按每块最多 256 KiB 原始字节传输。块头为 4 字节大端编码长度。等于预期原始块长时为原文，更短时是单个 gzip 成员。拒绝超长、解压长度不符和尾随数据。HTTP 传原始字节，单文件最多 100,000,000 字节。
- Hub 上传时在 HTTP EOF 和摘要均通过后发送摘要确认帧。Agent 缺失确认时不得发布。下载以 Agent 终态回执结束，Hub 保留最后一个字节直到流摘要一致。

### Hub 与 Agent 版本协商

`proto/protocol.go` 是南向协议范围的唯一来源。发布版本只用于展示，接口选择不依赖字符串排序。首次协商基线为 RPC 2，两个端点目前均实现范围 [2, 2]。注册示例如下，省略外层帧和部分主机元数据。

```json
{"protocol":{"min":2,"max":2},"agent":{"target_id":"app-01","mode":"readonly","version":"dev","file_transfer_version":3}}
```

```json
{"accepted":true,"hub_version":"dev","protocol":{"min":2,"max":2},"selected":2}
```

Hub 先验证两个区间均为正整数闭区间且交集非空，选取交集上界，再执行渠道准入和注册。协议不兼容返回 `UNSUPPORTED`，不占用目标名。Hub 将选中的版本保存在当前注册项，忽略 Agent 自报的协商结果。Agent 校验响应 ID、接受标记、Hub 范围及选择结果，失败时不分发 RPC。每次重连重新协商。v0.2.x 仅有 `proto_version`，不在兼容范围。升级步骤见[运维指南](operations.md#版本兼容与升级)。

演进规则如下。

- 允许追加可忽略的可选字段。缺省值应保持原有语义，未知能力一律视为不可用。新增可选功能要先协商或声明独立能力，再由 Hub 判断是否可以下发。文件传输要求双方 `file_transfer_version` 相同。
- 删除字段、改变必填字段或执行语义等不兼容变化需新增 RPC 版本。只有实现并测试了区间内每一版的编解码与分发，才能扩大范围。双方应依据连接选中的版本使用相应实现。禁止仅修改版本常量就声明兼容。
- 每次变更都要验证双向新旧组合、交集边界、非法范围、异常应答、未知能力降级和断线重协商。协议兼容不改变认证、Scope、模式和路径限制。

### RPC 方法表

| Method | 方向 | 说明 | Agent `--mode` 最低要求 |
| :--- | :--- | :--- | :--- |
| `agent.register` | Agent -> Hub | 建连后首条流发送协议版本、`--target-id` 指定的目标名和主机元数据 | 全部 |
| `agent.ping` | Hub -> Agent | 应用层健康探测 | 全部 |
| `sys.info` | Hub -> Agent | 纯 Go 读 `/proc` 返回 CPU 核数、内存、负载、挂载点和运行时间 | `readonly` |
| `proc.list` | Hub -> Agent | 纯 Go 读 `/proc/[pid]` 返回进程列表 | `readonly` |
| `net.sockets` | Hub -> Agent | 纯 Go 读 `/proc/net/tcp{,6},udp{,6}` 返回监听端口与连接统计 | `readonly` |
| `fs.read` | Hub -> Agent | 分块或尾部读取常规/伪文件（拒绝阻塞设备与 FIFO） | `readonly` |
| `fs.upload` | Hub -> Agent | 校验后将单文件原子落盘 | `full` |
| `fs.download` | Hub -> Agent | 在只读路径策略内读取单个常规文件 | `readonly` |
| `fs.grep` | Hub -> Agent | 流式正则检索文件（限制单行扫描与最大匹配数） | `readonly` |
| `cmd.exec` | Hub -> Agent | 无状态执行单条命令（`restricted` 下走 AST 白名单校验） | `restricted` / `full` |
| `session.open/exec/close` | Hub -> Agent | 持久化有状态 Shell 会话管理 | `full` |
| `agent.shutdown` | Hub -> Agent | 远程踢下线，可选 `self_destruct: true` 清理自身二进制 | 全部 |

## 4. 北向 MCP 协议与 Admin 接口契约

### MCP 端点
- 使用 `github.com/modelcontextprotocol/go-sdk` 的 `mcp.NewStreamableHTTPHandler(..., &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, PropagateRequestCancellation: true})`（注：`Stateless: true` 下 `GET`/`DELETE` 返回 `405 Method Not Allowed`），并在单机隔离 Server 间复用 `mcp.NewSchemaCache()`。
- MCP 路由通过 `auth.RequireBearerToken` 对每个 HTTP 请求验证渠道 Bearer，过期或失效凭证返回 `401`。已有 MCP 客户端会话发起的新请求也走相同的认证。工具处理器通过 `req.Extra.TokenInfo` 校验 scope 与目标规则。
- 路由策略：
  - `/mcp`：聚合端点，所有远程工具均接收 `target_id`；
  - `/mcp/{target_id}`：单机隔离端点，工具 Schema 隐藏 `target_id`，在路由层绑定目标并校验权限，防止跨机误操作。
- 所有来自目标机的不可信文本输出必须包裹在 `<remote_output target="..." exit_code="..." truncated="...">...</remote_output>` 边界标签中（并对内嵌 `</remote_output>` 转义）。

聚合端点还接受独立的超管 MCP Bearer。Hub 对随机 256 位密钥的 SHA-256 摘要做恒定时间校验，状态文件新增可选字段 `super_mcp_sha256`，旧文件缺省时关闭。该身份通过 `渠道名/目标ID` 定位目标，Hub 解析渠道内部 ID、检查目标规则，再使用原有限流、连接校验和审计。普通渠道和单机端点不解释此前缀。

超管默认拥有跨渠道读取权限。Hub 在内存中保存至多一个执行授权，关联渠道 ID、MCP 凭证版本和到期时间。派发前核对当前密钥及授权，只有有效授权才能继承该渠道执行 Scope。轮换和停用通过同一把状态锁更新密钥并清除授权。Agent 继续独立检查本地策略。

### 诊断输出预算

- `diagnose` 按 `view` 仅派发一次原有只读 RPC，审计记录选中的视图。仅进程视图接受筛选和数量限制。
- Agent 的 `grep_file` 使用固定缓冲，分段跳过超长行的剩余部分，每段检查取消。最多扫描 32 MiB，额外探测一个字节判断是否到达文件末尾。超限或单行超过 64 KiB 时设置 `scan_limited` 和 `truncated`。达到匹配数量或字节预算时只检查是否还有数据，不继续寻找下一次匹配。

- 聚合和单目标端点的 `exec_command`、`shell_session` 的 `run`、`grep_file` 均接收可选的 `max_bytes`，Hub 将其透传到现有 RPC。与 `read_file` 一样，省略或传入非正数使用 32 KiB，上限 128 KiB。`exec_command` 捕获首尾输出，正数下限为 256 字节。`grep_file` 的预算按匹配行文本字节数计算，并同时受 `max_matches` 约束。截断标记与 MCP 序列化开销单独计算。
- 持久会话按请求串行执行，排队时间计入超时。排队时取消不会执行命令。运行期间并行写入脚本和分段读取输出，取消会终止进程组。内部结束标记及分隔换行不占用输出预算。
- `exec_command` 和 `shell_session` 的 `run` 的首个文本块保留现有 `remote_output` 和退出码，附加文本块提供 `duration_ms`、`timed_out`、`dropped_bytes` 以及适用的截断提示。`read_file` 截断时按分块或尾部模式提示继续读取的方法。

### 单文件传输

- `prepare_upload` 和 `prepare_download` 仅准备传输。MCP 请求体上限 1 MiB。文件使用同源 `/transfer/{id}`，见[文件接口](tools.md#直接使用-mcp-和-http)。Hub 只存任务和短期回执，不存文件。每张票最长 300 秒，受 MCP 凭证到期时间约束。普通任务只能消费一次数据操作。新票使旧票失效，不中断已获准的流。主动撤权在请求入口、传输中和上传确认前检查。以目标硬链接或原子重命名成功为发布点。
- 可恢复上传按 8 MB 段独立校验，重复段只验证，不改写已确认内容。最终按序复读暂存文件。可恢复下载固定文件描述符，预读摘要作为强 ETag，前后检查文件身份与时间。此方式不能保证源文件原地改写时的快照一致性。普通下载先流式接收再查回执。两种方式均需在本地验证最终摘要。
- 单 Hub 内存任务表最多 4096 项。Agent 同时最多 4 路文件操作、32 个未完成暂存或可恢复下载、400 MB 预留上传空间，含回执最多 512 项。Hub 在共享并发上限大于 1 时至少预留一个非文件 RPC 名额。数据连接等待 30 秒，传输空闲 90 秒，预读和提交阶段 120 秒，总时限 60 分钟。进程内空闲任务约 15 分钟清理，终态回执保留 5 分钟。
- Agent 在[私有状态目录](operations.md#文件协议-v3-升级)登记随机暂存名、父目录和文件身份。未完成文件不能通过文件工具读取。启动后只清理私有可信目录中经身份复核的孤儿文件。发布前同步临时文件，发布后同步父目录。目录同步失败返回已发布且持久性未知。
- 下载需要 `read`。上传需要 `exec:full` 或 `exec:session`，Hub 与 Agent 都校验 `full` 模式。上传执行敏感路径和自定义拒绝规则，并通过目录描述符逐级打开路径，拒绝符号链接。
- 上传在同一目录暂存并同步原始内容，在目标路径原子发布。默认使用链接确保目标已存在时失败。显式覆盖使用原子重命名。内容和凭证原值不进入审计。
- 已保存的 v0.2.0 渠道允许载入已退役的 `file:upload` Scope，以保留凭证和其他现有权限。此 Scope 无工具授权，新签发及配置预设拒绝该值。使用新 Scope 的渠道完成切换后，可删除旧渠道和对应记录。

### Admin HTTP API

管理路由挂载在北向 `listen`。渠道管理使用独立的管理员 Bearer。Hub 将其 SHA-256 摘要与 `management.admin_token_sha256` 恒定时间比对。

| 方法和路径 | 行为 |
| --- | --- |
| `GET /admin/super-mcp` | 返回密钥指纹。存在临时授权时同时返回 `grant_id`、渠道名、执行 Scope 和截止时间。空指纹表示未启用。 |
| `POST /admin/super-mcp` | 传 `action` 和当前 `fingerprint`。支持 `issue`、`rotate`、`disable`、`grant`、`withdraw`。`grant` 还须传 `channel` 和渠道列表中的 `mcp_revision`（绑定渠道 ID 和 MCP 凭证版本），`withdraw` 须传当前 `grant_id`。Hub 在同一把状态锁内核对并更新，指纹、版本或授权冲突返回 `409`。仅生成和轮换返回 `token`。 |
| `POST /admin/channels` | 按策略创建渠道并签发两枚凭证。同名返回 `409`。 |
| `GET /admin/channels` | 返回带在线目标的渠道元数据数组。 |
| `GET /admin/channels/{channel}` | 返回单个渠道元数据对象。 |
| `POST /admin/channels/{channel}/reveal` | 返回指定渠道仍有效的凭证原值。 |
| `POST /admin/channels/{channel}/reveal/mcp` | 管理员切换身份时使用，只重显有效的 MCP Bearer。审计记为 `admin.channel.reveal`，`kind=mcp`。 |
| `POST /admin/channels/{channel}/rotate/{kind}` | 轮换该类凭证并返回新值。 |
| `POST /admin/channels/{channel}/revoke/{kind}` | 吊销该类凭证。 |
| `POST /admin/channels/{channel}/targets/{target_id}/shutdown` | 下线该渠道内的目标。Web 提交所选连接的 `connected_at`，已被替换时返回 `409`。原有 CLI 可省略该字段。 |
| `POST /admin/targets/expired/shutdown` | 按各在线连接注册时的凭证到期时间，向所有符合条件的 Agent 请求退出。返回逐目标结果。 |
| `DELETE /admin/channels/{channel}` | 吊销整组凭证并断开该渠道的在线目标。 |

`kind` 取 `agent` 或 `mcp`。渠道管理响应带 `Cache-Control: no-store`。目标下线请求可指定 `reason` 和 `self_destruct`。

## 5. Agent 命令执行、会话与输出限制

Agent 读取注册凭证后、创建执行器之前清除自身环境中的 `REVMCP_ENROLL_TOKEN`。隧道客户端仍持有重连凭证。此措施防止命令与持久 Shell 继承该变量，不提供操作系统级的进程隔离。

1. **进程组隔离与查杀**：`cmd.Stdin = nil` + `SysProcAttr{Setpgid: true}` + 取消/超时后 `syscall.Kill(-pid, syscall.SIGKILL)`。
2. **首尾保留截断缓冲区（`HeadTailBuffer`）**：默认上限 `32 KiB`（最大 `128 KiB`），保留头部 `25%` + 环形尾部 `75%`，避免内存膨胀。
3. **AST 受限命令校验（`--mode restricted`）**：使用 `mvdan.cc/sh/v3/syntax` 解析完整 AST，禁止命令替换、进程替换、重定向写盘、非白名单命令、子命令危险参数（如 `find -exec`、`dmesg -C`、危险 `docker`/`kubectl` 子命令），解析失败一律 Fail-Closed。
4. **有状态会话池（`--mode full`）**：每次命令使用唯一随机 Sentinel 边界标记解析退出码，保留 `cd` 与环境变量，受最大并发会话数与空闲超时自动回收约束，退出或超时查杀整个进程组并 `Wait()` 回收确保零僵尸进程。

## 6. 安全与审计模型

- **南向注册认证**：Hub 校验 HMAC-SHA256 注册 Token 的签名、有效期、吊销状态和 Agent 模式。渠道注册要求目标名匹配渠道规则，并拒绝同渠道重名。
- **传输灵活性**：Hub 保持纯 HTTP（配合前置 Nginx/Caddy 终结 TLS 或内网高位端口直连），支持通过 `tunnel_listen` / `--tunnel-listen` 将南向 `/agent/ws` 隔离到独立端口；Agent 原生支持 `wss://`（可选 `--ca-cert` 加载内网自签 CA）及 `ws://`（纯 HTTP + 高位端口）。
- **北向认证与路由**：渠道 Bearer 使用独立密钥签名，获准访问本渠道内匹配目标规则的节点。调用须符合 scope 和目标规则，限流键按渠道、调用者和目标区分。
- **Agent 文件路径防线**：`fs.read` / `fs.grep` 在拒绝目录、FIFO、Socket 与设备文件之外，默认内置高危凭据路径黑名单（`/etc/shadow`、`/proc/*/environ`、`/root/.ssh/*`、`/home/*/.ssh/*` 等），支持 `--allow-path`、`--deny-path`（含符号链接穿透解析检查）及 `--no-default-deny`。
- **结构化 JSONL 审计**：每条 `tools/call` 与 Admin 操作（无论放行或拒绝）写入 `ts`, `trace_id`, `user`, `channel_id`（渠道操作）, `target_id`, `tool`, `args_redacted`, `decision`, `reason`, `exit_code`, `duration_ms`, `truncated`，`trace_id` 透传至 Agent RPC，仅保留操作类型、数值限制、覆盖标记等允许记录的元数据。命令、路径、会话 ID、正则和自由文本均脱敏，MCP 错误原因归类后写入。结果包含截断或退出码时同步记录，写入失败输出告警。

### 渠道状态和注册顺序

- Hub 使用不可复用的渠道 ID。在线注册表按 `(channel_id, target_id)` 索引。
- 新连接校验凭证和目标规则，预占名称后发送有超时的注册响应，成功后标记在线。同渠道的注册与删除、Agent 凭证变更串行协调。网络回包期间，其他渠道仍可管理。
- 本地 JSON 状态文件保存签发元数据和吊销状态。Hub 对状态文件加进程锁，更新时同步并原子替换。管理员可重显仍有效的凭证，Hub 通过已保存的元数据和签名密钥重现原值。
- Agent 注册凭证到期、吊销或轮换后，使用原凭证的新连接被拒绝，已有连接继续在线。注册表保存每条连接通过注册时的凭证到期时间。批量下线向扫描时使用已过期凭证的在线连接发出关闭 RPC。换发凭证后，使用新凭证建立的连接会记录新的到期时间。
- 删除渠道会断开其在线连接。同名重建分配新 ID。
- Hub 拒绝意外的签名密钥变化。使用 `--accept-signing-key-change` 确认后，受影响的渠道凭证被持久化吊销，再由管理员轮换。
