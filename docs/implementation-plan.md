# revmcp 阶段交付与验收

## 1. 分阶段实施与验收状态（DoD）

| 阶段 | 状态 | 交付物 | 核心验收标准（Definition of Done） |
| :--- | :---: | :--- | :--- |
| **Phase 0: 项目初始化** | ✅ 已完成 | 多模块仓库骨架、`mise` 工具链锁定、`proto` 帧与 DTO、`agent` 执行器/AST Guard 基础与单测、`hub` 配置/鉴权/审计/MCP 装配骨架、部署示例 | 1. `proto`/`agent`/`hub` 均通过 `go test -race`、`go vet`、`golangci-lint`；<br>2. `agent` 静态编译 `linux/amd64` 与 `linux/arm64` 成功且 `ldd` 为静态二进制；<br>3. `agent` 与 `proto` 零 MCP SDK 依赖。 |
| **Phase 1: 最小闭环（MVP）** | ✅ 已完成 | WSS/WS + Yamux 隧道双向通信、`/proc/mounts` 挂载点采集、自定义 `--ca-cert`、断线指数退避重置、`TraceID` 贯通、隧道重连与级联取消集成测试 | 1. Agent 支持 `wss://`（含私有 CA）与 `ws://` 自定义端口；<br>2. 断连后自动重连无重复节点；<br>3. `ldd revmcp-agent` 输出 `not a dynamic executable`。 |
| **Phase 2: 受控执行与安全** | ✅ 已完成 | Agent 文件路径黑白名单与默认高危路径保护（含符号链接防逃逸）、令牌桶限流、`/mcp/{target_id}` 隔离 Schema 与纵深防御测试 | 1. 前端取消后远端进程组 1 秒内无残留孤儿；<br>2. 大输出由 `HeadTailBuffer` 稳定截断；<br>3. `restricted` 模式拒绝全部 AST 绕过，默认拒绝 `/etc/shadow` 等敏感文件。 |
| **Phase 3: 会话与运维完善** | ✅ 已完成 | `shell_session` 持久化会话池（保留 `cd`/环境变量、随机 Sentinel 退出码、上限与空闲回收、零僵尸进程）、Hub Admin HTTP API 和 `revmcp-hub target` CLI、真实静态二进制自毁与 `--ttl` E2E 测试 | 会话保留工作目录与环境变量，空闲超时自动回收。远程自毁后进程退出，磁盘上的二进制已删除。 |
| **Phase 4: 渠道凭证管理** | ✅ 已完成 | 渠道签发、状态持久化、重显、轮换和吊销。统一使用渠道凭证接入，独立管理员认证，支持 `target kick --expired`。 | 并发同名拒绝、跨渠道同名隔离、吊销持久化、换钥后旧凭证拒绝、已有 MCP 会话的下一次调用在 Bearer 到期后收到 401。轮换后，批量下线仍按旧连接使用的凭证到期时间判断。 |
| **Phase 5: 单文件传输** | ✅ 已完成 | MCP 单文件上传和下载，10 MB 上限，上传复用执行权限，gzip 自适应编码，CLI 和部署示例 | 真实 Agent 可往返传输 10,000,000 字节。超限、摘要不符、无授权、敏感路径、符号链接和默认覆盖均拒绝。 |

## 2. Phase 4 验收记录

- 阶段交付见 `bf259d9` 和 `5a84e9e`。后者移除旧版静态认证、离线签发和按 JTI 管理的接口。部署配置使用 `management.admin_token_sha256`，Agent 启动须提供 `--target-id`。
- 在 `5a84e9e` 提交前通过 `make test`、`make test-e2e`、`make vet`、`make lint`、`make build` 和 `make verify-static`。这一轮未重跑 Docker 兼容性镜像。
- [MCP 回归测试](../hub/internal/mcpserver/server_test.go)验证同一客户端会话跨过 Bearer 到期点后的拒绝行为。[真实 Agent 端到端测试](../hub/internal/e2e/channels_test.go)验证轮换以后只下线使用已过期凭证的连接。

## 3. Phase 5 验收记录

- [使用命令](tools.md#单文件传输)和[协议](design.md#单文件传输)覆盖聚合及单机隔离端点。
- `make test`、`make test-e2e`、`make vet`、`make lint`、`make build` 和 `make verify-static` 通过。CLI 使用真实 Hub 与 Agent 往返传输 10 MB 二进制文件并核对 SHA-256。10,000,001 字节下载被拒绝，未创建本地文件。
- 本阶段未运行 Docker 兼容性镜像。

### v0.2.1

- [发布说明](releases/v0.2.1.md)记录合并 MCP 工具、压缩协议、权限变化及升级步骤。
- `make build`、`make test`、`make vet`、`make lint`、`make verify-static`、`make test-e2e` 均通过。真实 Hub 与 Agent 的 CLI 验证覆盖 10 MB 可压缩文件和随机二进制，原始内容和摘要均一致，超限下载被拒。
- 回归覆盖上传 Scope/Mode 矩阵、旧渠道重载及受限解压。未重跑 Docker 兼容性镜像。

## 4. MCP 诊断回包优化

- 交付 MCP 取证指令、`exec_command` 与 `grep_file` 输出预算、执行状态及截断后的取证提示。验收覆盖聚合与单目标端点的预算透传、缺省行为、命令超时及文件分块续读。操作说明见 [诊断输出说明](tools.md#控制诊断回包大小)。
- `make test`、`make vet`、`make lint`、`make build`、`make verify-static` 和 `make test-e2e` 在本机通过。未重跑 Docker 兼容性镜像。
- 本机以真实 Hub 和 Agent 回放两条合成诊断任务（Ingress 状态和 Runner 日志），固定 GPT-6 Luna、低推理档，每个任务和版本各运行一次。三种方案均覆盖问题要求的事实与因果判断。回包列统计模型可见 MCP 文本块的 UTF-8 字节数。

| 方案 | MCP 调用 | 回包字节 | 累计输入 token | 未缓存输入 token | 输出 token |
| :--- | ---: | ---: | ---: | ---: | ---: |
| 修改前 | 5 | 39,656 | 184,763 | 48,443 | 556 |
| 仅改提示 | 6 | 19,459 | 227,622 | 21,030 | 878 |
| 完整改动 | 4 | 22,364 | 161,472 | 39,360 | 605 |

- 完整改动在 Ingress 样本降低累计输入，在 Runner 样本略增。仅改提示时，Ingress 分块读取增加了调用次数。保留 32 KiB 缺省值，以 4 KiB 作为常规诊断的提示值。各组缓存命中不同，这组数据用于比较查询行为和上下文体量。

## 5. 构建与部署入口

- [构建、验证与容器兼容性命令](development.md#构建与验证)。
- [GitHub Actions 发布与本地打包](development.md#版本发布)。
- [渠道部署模板](../deploy/hub.channels.example.yaml)。
- [Nginx 反代模板](../deploy/nginx.example.conf)。

### 部署图验证

- 按 [README](../README.md) 的跨主机示例在同一台 Linux arm64 主机上启动 Hub、Nginx 和两个 Agent 进程。Nginx 使用临时证书，测试监听 `127.0.0.1:18443`，模板对外端口为 443。两个 Agent 经 WSS 注册为 `open-1` 和 `open-2`。HTTPS 聚合端点列出两个目标，聚合和单机端点均能查询对应主机的系统信息，代理未转发管理接口。
- 在浏览器中检查桌面与窄屏布局。三个本地发行归档均通过 SHA-256 校验，并包含 README 引用的两份 SVG。指定 arm64 Agent 后，全量测试和独立端到端测试通过，`make vet`、`make lint`、`make build` 和 `make verify-static` 通过。未运行 Docker 兼容性测试。
