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
| **Phase 6: Web 管理台与协议协商** | 本地已验收 | 管理员与渠道登录、接入向导、在线主机、只读诊断、单机开发测试、RPC 版本选择 | 旧握手拒绝；高低版本按交集协商；浏览器通过现有权限链完成文件往返、命令取消及凭证管理。 |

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

## 6. Phase 6 本地验收记录

- [管理台](operations.md#web-管理台)使用 Vue 3、TypeScript 和 Vite 构建，资源随 Hub 嵌入。管理员可管理渠道和连接。渠道用户可诊断主机、查看日志和执行[单机开发测试](tools.md#单机开发测试)。当前 Web 支持单次非交互命令和按路径传输文件，暂不含 PTY、在线编辑或多用户角色管理。
- [协议契约](design.md#hub-与-agent-版本协商)从 RPC 2 开始。[区间测试](../proto/protocol_test.go)覆盖双向重叠、边界、空区间和错误选择。[Hub](../hub/internal/tunnel/tunnel_test.go)和 [Agent](../agent/internal/tunnel/tunnel_test.go)分别检查无效请求和应答。文件协议不同时基础诊断仍可用。
- 在 Linux arm64 用改动前的 `e9b1891` 和工作区代码构建二进制。旧 Hub 与新 Agent、新 Hub 与旧 Agent 都拒绝注册。保留临时渠道状态和密钥后，原凭证连接新版两端成功。浏览器测试使用不同的 Hub 和 Agent 构建版本字符串，实际协商 RPC 2。更高版本范围使用测试对端模拟。
- [浏览器测试](../web/tests/console.test.mjs)在 Chromium 桌面和窄屏视口使用随机回环端口、一次性凭证与真实二进制，覆盖登录、签发、切换渠道、原生诊断、日志文本隔离、命令执行与取消后远程 PID 消失、吊销、轮换、下线、删除及只读入口限制。已核对 gzip 下载、默认拒绝覆盖、显式覆盖和 10,000,000 字节随机文件往返。
- 断线重连回归连续建连 12 次，检查父 Context 未结束时等待协程已回收。审计回归覆盖拒绝命令、远端错误、日志表达式、会话退出码和截断状态。修正 WebSocket 包装后读取上限的设置顺序。
- 本地通过 `make test vet lint build verify-static test-e2e test-web`、`make build-native`、前端格式检查和 `git diff --check`。三个本地预打包归档通过 SHA-256 验证。核对了 Hub 包中嵌入资源、前端许可证和操作文档。在独立目录运行原生 Hub，验证开启管理台时可加载完整页面，省略开关时管理页面及其元数据接口返回 404，既有 Admin API 可用。
- 本机验证了 amd64、arm64 静态 Agent 和本地 Alpine arm64 容器内的版本输出。未在 amd64 主机运行，未重跑 Dockerfile 的 Alpine 3.20 与 CentOS 7 阶段，未触发远端 CI 或发布。

### 远程 HTTP 登录回归

- 在 Linux arm64 复现旧 Hub 拒绝解析 `management.allow_insecure_http`。用临时状态、一次性密钥和回环端口验证新原生二进制，开关为真时显示启动警告，省略或关闭时默认禁止远程 HTTP 登录。单独开启此项不会挂载已关闭的管理台。
- Chromium 通过仅在本机解析的测试域名访问 HTTP，设置接口缺失、错误或返回字符串 `"true"` 时均禁用登录。明确启用后，浏览器在没有 Web Crypto 和异步剪贴板 API 的情况下通过凭证复制、渠道切换、10 MB 文件校验往返和命令取消测试。默认回环访问也通过同一组操作测试。
- 临时 Nginx 使用本机 HTTP 上游，复现回环 MCP 拒绝外部 Host 的 403。按示例转发上游 Host 后，`list_targets` 返回 200，无效凭证返回 401，`/console/` 和 `/admin/channels` 返回 404。复跑全量构建、检查、端到端和浏览器测试通过。三份本地归档校验通过，Hub 包含 SHA-256 依赖的许可证。

### 桌面管理台与部署体验

- 本轮管理台仅面向桌面。重做登录、渠道和主机列表、接入向导、诊断与单机测试页面。在 1024 × 768 和 1440 × 900 的 Chromium 中验证了两类身份、单独重显 MCP 凭证、跨页搜索、刷新缩页、命令草稿清理、日志文本隔离和 10 MB 上传下载。用 Bash 检查向导生成的 IPv6 地址、自动退出时间和包含空格、引号及通配符的路径参数。
- 复现同名主机重连后旧操作会发给新连接的问题。[Hub 回归](../hub/internal/mcpserver/server_test.go)和[管理接口回归](../hub/internal/admin/admin_test.go)验证旧连接的工具调用与下线请求均在派发前拒绝并审计。浏览器测试在等待确认命令时替换真实 Agent，确认写入没有发生，重新选择后命令为空。已有客户端可省略连接时间。
- [真实进程回归](../hub/internal/e2e/e2e_test.go)先复现子命令继承注册凭证，再验证清除环境变量后，单次命令和持久会话均不再继承它。注册和重连继续使用隧道客户端持有的值。
- 以 500 个渠道、每个渠道 10 台主机对比[连接快照](../hub/internal/registry/registry_test.go)。在本机 Linux arm64 上，分组和排序由约 46 毫秒降至约 1 毫秒，每次分配从约 152 KB 增至 217 KB。此项不含 HTTP 和 JSON 编码。在 1366 × 768 Chromium 中使用同规模模拟数据，从切换页面到第二帧的耗时从约 3.8 秒降至约 40 毫秒。分页后渲染 25 行，页面元素从 135,091 个降至 776 个。浏览器仍接收完整列表。
- [配置检查](../hub/cmd/revmcp-hub/main_test.go)覆盖端口已占用、覆盖监听地址、未知字段、多个 YAML 文档和互斥的换钥参数。用临时配置确认 `--check-config` 输出管理台路径与 HTTP 开关，不写渠道状态、锁或审计文件。
- Linux arm64 本机通过 `make test vet lint build verify-static test-e2e test-web build-native`、前端格式检查、文档链接及示例检查和 `git diff --check`。两个架构的 Hub 和 Agent 共四个本地预打包归档通过 SHA-256、ELF 架构和静态链接检查。解包后用一次性凭证及回环端口验证 README 中的签发、登录页资源、目标列表和三项原生诊断。
- 通过临时 QEMU 用户态模拟器运行 amd64 版 Hub 端到端测试，连接原生 arm64 Agent。反向组合使用原生 arm64 Hub 和模拟 amd64 Agent 通过两组浏览器流程。模拟测试未启用 amd64 竞态检测。未在原生 amd64 主机运行，未运行 Dockerfile 的 Alpine 和 CentOS 7 阶段，未触发远端 CI、发布或线上部署。

### 超管 MCP 密钥与跨渠道访问

- [状态测试](../hub/internal/channel/store_test.go)覆盖摘要持久化、重启、临时授权超时、渠道凭证轮换、过期页面提交和密钥停用。[MCP 测试](../hub/internal/mcpserver/server_test.go)覆盖同名目标隔离、授权范围、只读模式拒绝、撤销和审计。
- [浏览器测试](../web/tests/console.test.mjs)在回环安全上下文和显式 HTTP 测试环境中完成生成、复制、临时授权、撤销、轮换和停用。安全上下文比对剪贴板内容。另用临时配置接入两台名为 `remote-99` 的真实 Agent，验证跨渠道查询、最高模式、系统诊断和轮换后旧密钥返回 `401`。
- Linux arm64 通过 `make test vet lint build verify-static test-e2e test-web` 和前端格式检查。QEMU 模拟 amd64 Hub、原生 arm64 Agent 通过端到端及 MCP 测试，未在原生 amd64 上验证。
- 在临时状态中复现旧页面向同名重建渠道误授权限、撤销其他渠道新授权的问题。修复后，状态测试覆盖渠道重建、MCP 凭证轮换、授权过期及跨渠道撤销冲突。MCP 测试验证命令、上传与 Shell 在授权前、授权中和撤销后的访问结果。
- 两组 Chromium 测试均在同一渠道撤销并重新授权，确认旧窗口提交返回 `409`、新授权保持有效，重新打开后可正常撤销。按授权 ID 核对审计中的渠道 ID、执行 Scope 和截止时间。本轮 Linux arm64 通过 `make test vet lint build verify-static test-e2e test-web`、前端格式和文档链接检查。
- 调整超管 MCP 密钥为默认拥有跨渠道最高 MCP 权限（`read`、`exec:restricted`、`exec:full`、`exec:session`），移除临时执行授权（`ExecutionGrant`、`grant`、`withdraw`、`mcp_revision`）流程与界面，仍保留 `channel/target_id` 定位、目标规则、Agent 模式与本地策略校验，以及 `/mcp` 端点限定。Linux arm64 通过 `cd web && mise exec -- npx prettier --check src tests`、`make test vet lint build verify-static`、`make test-e2e` 和 `make test-web`（两组 Chromium 用例通过），未在原生 amd64 主机验证。

### 文件协议 v3 与 HTTPS 数据传输

- [接口与客户端](tools.md#单文件传输)和[部署说明](operations.md#文件协议-v3-升级)取代 Phase 5 的旧内联文件接口。单文件上限 100,000,000 字节。票据最长 5 分钟，受签发凭证到期时间约束。回执从完成时另计 5 分钟。
- [协议测试](../proto/transfer_test.go)覆盖块边界、不可压缩内容、短读和解压越界。[Agent 测试](../agent/internal/fsread/transfer_test.go)验证取消、缺失提交确认、登记恢复和同名文件保护。[Hub 测试](../hub/internal/mcpserver/transfer_test.go)覆盖长短凭证、过期、撤权和重放。[真实 Agent 测试](../hub/internal/e2e/transfer_test.go)覆盖乱序分段、重复提交、换票、范围、取消和空文件。
- Linux arm64 本地隔离实例的 CLI 以单路和四路分别往返 100,000,000 字节随机文件，逐份核对 SHA-256。通过回环 TCP 代理分别中断上传与下载数据连接，双路 CLI 重试后与 17,000,000 字节源文件逐字节一致。
- 单连接在模拟 1 Mbps 单路上传和下载时，诊断 P95 分别为 2,071 与 2,047 毫秒，超过 500 毫秒增幅门槛。改用同端口的独立数据 WebSocket 后，同一条件下分别为 46 与 45 毫秒。详见[验收记录](file-transfer-review.md)。
- 最终构建通过 `make test vet lint build verify-static test-e2e test-web`、Web 格式检查、文档链接与 Bash 示例语法检查、`git diff --check`。在临时私有目录完成分段写入后强杀测试 Agent，重启后确认暂存和登记已回收且目标未发布。实际签发票据返回 300 秒。原生运行架构为 Linux arm64，amd64 只做构建和静态检查。未在真实跨境网络、生产反代或原生 amd64 环境验证。

### MCP 诊断工具精简与执行成本

- 聚合端点提供 8 个工具，单机端点提供 7 个。三个只读视图通过 `diagnose` 分派，旧名称及审计字段见[迁移说明](operations.md#诊断工具迁移)。MCP 指令引导模型在陌生环境中先做精确、成本可控的探查，按证据扩展范围。
- [工具测试](../hub/internal/mcpserver/server_test.go)覆盖两种端点的工具数量、上传与下载参数隔离、会话预算透传和审计。[检索测试](../agent/internal/fsread/fsread_test.go)覆盖超长行、提前停止、扫描上限和取消。[会话测试](../agent/internal/executor/session_test.go)覆盖恰好达到预算、长行与长脚本双向读写、排队超时和阻塞写入时终止。
- Linux arm64 本地通过 `make test vet lint build verify-static test-e2e test-web`，持久会话回归用例另以 `-race -count=3` 通过。Web 格式、文档本地链接、Shell 示例语法与 `git diff --check` 检查通过。amd64 完成构建和 Agent 静态检查，未在该架构原生运行。

### Hub 的 Docker Compose 部署

- [部署与更新](operations.md#docker-compose-部署与更新)使用已提交源码和本机工具链编译，镜像仅打包 Hub。Linux arm64 通过 Compose 配置校验、容器内 Hub 配置检查、临时凭证和随机回环端口下的健康与管理台检查。实际迁移后核对渠道状态、Agent 重连、反代健康检查和旧服务自启动状态。
- 通过 `make test vet lint build verify-static test-e2e test-web`，amd64 仅做构建和静态检查。未执行宿主机重启测试。
