# MCP 工具与权限

[返回首页](../README.md) · [部署与凭证](operations.md) · [单文件传输](#单文件传输)

## 单机开发测试

登录 [Web 管理台](operations.md#web-管理台) 后选择渠道和在线主机。系统信息、进程和端口均由 Agent 原生采集。所有远程输出都应视为不可信数据，可随时展开原始响应核对 `remote_output` 边界和截断标志。

| 页面 | 操作与读数 |
| --- | --- |
| 系统信息 | 查看 CPU 核心、平均负载、可用内存、运行时间和挂载点。内存环及磁盘条都表示可用比例。挂载点超过 100 个时，完整回包见原始响应。 |
| 进程 | 输入筛选词后重新查询，按常驻内存降序显示最多 20 项。 |
| 监听端口 | 在本次采集的所有结果中按地址、端口、协议或状态筛选，表格显示前 100 项。 |
| 日志 | 输入绝对路径。留空表达式查看末尾 100 行，填写表达式调用 `grep_file` 并显示行号，最多 100 条匹配，正文预算为 16 KiB。 |

顶部「刷新」会更新可见主机列表，并在当前诊断页重新采集。命令、日志检索和文件操作均需主动发起。切换同一主机的工具页保留命令和路径草稿，离开主机时清空。回到列表后保留搜索条件和页码。刷新发现主机离线或重新连接时，页面会要求重新选择。即使未刷新，Hub 也会拒绝把上一条连接的操作发到同名新连接。

如需临时开发测试，建议在单独的测试环境和非特权系统账号下使用短效渠道。以下流程适用于带 Shell 的目标机。

1. 渠道仅匹配一台测试机，授予 `read` 和 `exec:full`，最高模式和实际 Agent 模式均为 `full`。在接入向导中设置 Agent 自动退出时间。注册凭证到期不会终止已有连接。不需要执行时保留只读模式。
2. 在「文件传输」输入已存在目录下的绝对文件路径，选择本地文件并核对路径，默认不覆盖。上传为普通文件，权限为 `0600`。例如将可信测试脚本上传为 `/tmp/demo/smoke.sh`。
3. 「运行命令」指定工作目录 `/tmp/demo` 和命令 `sh smoke.sh`，检查完整命令、目标和超时后确认。每次运行独立，超时为 1–120 秒，回包默认 32 KiB。取消会中断请求并触发远端进程组清理，已经产生的文件改动不会回滚。
4. 若脚本生成报告，使用其绝对路径下载。支持流式保存时上限为 100 MB，否则仅支持 10 MB 以内的内存下载，浏览器在触发下载前核对大小与 SHA-256。结束后清理测试文件并按需下线临时 Agent。

管理台按需加载随 Hub 分发的 SHA-256 实现，增量校验上传和下载。文件校验无法为明文连接提供保密性。

Web 仅提供单次非交互命令。持久会话仍使用 `shell_session`。文件操作受 Agent 路径规则限制，完整 Shell 能使用 Agent 账号的系统权限。权限不足或文件协议不匹配时，相应入口不可用，服务端独立校验每次请求。

## 选择端点

客户端使用 Streamable HTTP，发送 `Authorization: Bearer <mcp_bearer>`。Hub 在每次请求时校验凭证。下面是支持 `mcpServers` 和自定义请求头的客户端配置示例，按需选一个服务即可。渠道名沿用[签发示例](operations.md#启动与签发)，请用实际凭证替换尖括号及其内容。

```json
{
  "mcpServers": {
    "revmcp-all": {
      "url": "https://mcp.example.com/mcp",
      "headers": {
        "Authorization": "Bearer <channel-02 的 mcp_bearer>"
      }
    },
    "revmcp-remote-99": {
      "url": "https://mcp.example.com/mcp/remote-99",
      "headers": {
        "Authorization": "Bearer <channel-01 的 mcp_bearer>"
      }
    }
  }
}
```

- `/mcp`：聚合端点，可调用 `list_targets` 并在多台授权目标机间切换联调。每项的 `version` 是 Agent 构建版本，`protocol` 是协商后的 RPC 版本，`file_transfer` 指示协议能力，权限另行校验。
- `/mcp/{target_id}`：单机隔离端点，工具 Schema 自动隐藏 `target_id`，严格锁定单一目标机。

单机端点不提供 `list_targets`。例如，调用 `diagnose` 查看常驻内存占用最高的五个进程时，聚合端点传 `{"target_id":"remote-99","view":"processes","limit":5}`，单机端点传 `{"view":"processes","limit":5}`。可以加 `filter` 按名称或命令行筛选。

自建客户端需要在操作前核对连接时，可将 `list_targets` 返回的 `connected_at` 原样填入 `params._meta["revmcp/connectedAt"]`。保留完整时间精度，避免经日期对象转换造成舍入。若收到 `target connection changed`，重新获取列表并确认主机，不要自动重试写入操作。

### 跨渠道访问

[超管 MCP 密钥](operations.md#超管-mcp-密钥) 仅用于 `/mcp`。调用 `list_targets` 可查看渠道名列表 `channels` 和在线主机 `targets`。每台主机包含渠道名 `channel`、渠道最高模式 `channel_mode`、实际模式 `mode` 和带渠道前缀的 `target_id`。直接复用返回的 ID，例如调用 `diagnose` 时传入 `{"target_id":"demo/remote-99","view":"system"}`。缺少渠道前缀会被拒绝。普通渠道客户端继续使用 `remote-99`。

超管密钥默认拥有所有渠道的最高 MCP 权限（`read`、`exec:restricted`、`exec:full`、`exec:session`），无需临时授权。实际可执行的工具仍受各 Agent 的 `--mode`（`readonly` / `restricted` / `full`）和本地路径、命令策略限制。

## MCP Scope 与 Agent Mode

Scope 决定 MCP Bearer 可以调用的工具。签发渠道时可以重复传 `--scope`，也可以在渠道预设的 `mcp_scopes` 中配置。Hub 同时检查渠道和目标规则。

| Scope | 权限 |
| --- | --- |
| `read` | 查看目标、系统信息、进程、监听端口，读取、搜索和下载文件。 |
| `exec:restricted` | 在 `restricted` Agent 上执行通过 AST 白名单检查的单条命令。 |
| `exec:full` | 在 `full` Agent 上执行单条命令和上传文件，同时包含 `exec:restricted`。 |
| `exec:session` | 在 `full` Agent 上使用持久 Shell 会话和上传文件。 |

`read` 独立授予。渠道签发、轮换和下线等管理操作使用独立的管理员 Bearer。

Mode 决定 Agent 在目标机上允许执行的操作。`token issue --mode` 设置渠道允许的最高模式。`revmcp-agent --mode` 选择实际模式，默认 `readonly`，且不能超过渠道上限。

| Agent Mode | Agent 允许的操作 |
| --- | --- |
| `readonly` | 只读诊断、文件读取、搜索和下载。 |
| `restricted` | 只读操作及通过 AST 白名单的单条命令。 |
| `full` | 只读操作、单条命令、持久 Shell 会话和文件上传。 |

## 工具清单

| Tool 名称 | 功能说明 | 所需 Scope | 目标机最低 `--mode` |
| :--- | :--- | :--- | :--- |
| `list_targets` | 仅聚合端点，列出当前在线且获授权的目标机 | `read` | 全部 |
| `diagnose` | 每次选择一个 `view`，可查系统概况（`system`）、按 RSS 排序的进程（`processes`）或监听端口与 TCP 状态（`ports`），无需 Shell | `read` | `readonly` |
| `read_file` | 分块（`offset`）或尾部（`tail_lines`）读取文件，每次最多 128 KiB | `read` | `readonly` |
| `prepare_download` | 申请下载凭证，最多 100 MB | `read` | `readonly` |
| `prepare_upload` | 申请上传凭证，最多 100 MB，校验后原子落盘 | `exec:full` 或 `exec:session` | `full` |
| `grep_file` | 流式正则检索文件（受匹配数与字节上限保护） | `read` | `readonly` |
| `exec_command` | 无状态执行单条非交互命令（支持取消与进程组查杀） | `exec:restricted`（目标为 `full` 时需 `exec:full`） | `restricted` / `full` |
| `shell_session` | 有状态持久化 Shell 会话（`open`/`run`/`close`） | `exec:session` | `full` |

### 控制诊断回包大小

在陌生环境中，先利用已知路径、对象标识或时间范围，选择能回答当前问题的最小操作。先查最可能的位置或少量样本，有证据表明范围不足时再扩大。限制返回行数或字节数无法保证减少远端遍历、排序、读取或计算量。执行前先限定工作范围和时长，避免反复轮询。

`grep_file` 从文件开头扫描，最多检查 32 MiB，每行仅匹配前 64 KiB。达到匹配数或正文预算就停止。若扫描范围或行长度超限，结果标记 `scan_limited=true`。任何 `truncated=true` 的结果都不能证明全文件没有其他匹配。查最近事件时优先用 `read_file` 的 `tail_lines`。

例如，在单机端点调用 `read_file` 时，传入 `{"path":"/var/log/app.log","tail_lines":20,"max_bytes":4096}` 可查看最后 20 行，正文最多 4 KiB。请换成目标上实际存在且允许读取的日志路径。

已知目标 ID 时可直接调用对应工具。先在目标端按对象和时间窗筛选，只返回所需字段、计数或日志行。常规诊断可从 `max_bytes: 4096` 开始。聚合及单目标端点的 `exec_command`、`shell_session` 的 `run`、`grep_file` 和 `read_file` 均支持此参数。省略时仍为 32 KiB，上限为 128 KiB。字节预算约束远程正文，MCP 包装、JSON 转义和截断提示另计。

`exec_command` 和 `shell_session` 的 `run` 支持 `timeout_sec`，默认 30 秒，上限 120 秒。持久会话在命令运行超时后需重新打开。排队期间超时的请求直接退出，保留原会话。回包包含退出码、耗时、是否超时及丢弃的字节数。命令或匹配结果截断时，优先缩小查询范围。使用 `read_file` 分块读取时，将返回的 `next_offset` 作为下次的 `offset`。下载完整文件可使用 [CLI](#单文件传输)。

### 审核命令

`restricted` 模式用 Shell 语法树检查命令和参数。`full` 模式允许以 Agent 进程的系统权限运行 Shell，文件工具的路径规则无法限制 Shell。审批前请核对目标、工作目录和完整命令。

如果 `exec_command` 的审批表单将 `command` 显示为带省略号的单行，在选择 `Allow` 前，用鼠标点击上方同一条 `Calling … exec_command` 下的 `+ Show details`。在对话区滚动查看展开的 JSON 参数，核对完整的 `command`、目标机和工作目录（如有）。单机端点的目标机由连接 URL 确定。

Codex CLI 0.171.0 会将表单里的字符串参数压成单行并截短。展开调用详情可查看包含换行和引号转义的原始 JSON 参数。若当前终端无法展开详情，或仍看不到完整命令，选择 `Cancel`，让 Codex 改用专用诊断工具或将任务拆成能逐条审查的短命令。[Codex CLI 审批预览实现](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/tui/src/bottom_pane/mcp_server_elicitation.rs#L464-L502)

## 单文件传输

每个文件最多 **100 MB（100,000,000 字节）**，按原始大小计算。超过上限时，可在有权限且空间足够的前提下，拆成每份 95 MB 的独立文件，按清单传输并重组，核对整文件 SHA-256 后再发布。客户端需能直接访问同源 HTTPS 文件路由。若本地命令不能联网，可用可达的 Web 管理台。禁止在 MCP 命令或参数中拼接文件正文。

下载需要 `read`。上传需要 `exec:full` 或 `exec:session`，目标 Agent 须以 `full` 运行。上传路径受 Agent 进程的文件系统权限、`--deny-path` 和默认敏感路径保护约束。下载同时遵循 `--allow-path`。

```bash
# Hub 管理终端签发一次
./bin/revmcp-hub token issue --config hub.channels.local.yaml \
  --name deploy-app01 --allowed-target app01 --mode full \
  --scope read --scope exec:full

# 在 APP01 启动 Agent，将上一步的 enrollment_token 放入环境变量 REVMCP_ENROLL_TOKEN
./revmcp-agent-linux-amd64 --hub wss://mcp.example.com/agent/ws \
  --target-id app01 --mode full
```

以下示例沿用源码构建的目录结构。在文件所在机器使用 `revmcp-hub file`。环境变量 `REVMCP_BEARER_TOKEN` 使用该渠道的 `mcp_bearer`。CLI 从磁盘读取或写入文件，输出传输元数据。远程部署请核对[文件协议 v3 升级说明](operations.md#文件协议-v3-升级)。

```bash
./bin/revmcp-hub file upload --endpoint https://mcp.example.com/mcp \
  --target app01 --local ./infrastructure.yaml --remote /data/deploy/infrastructure.yaml

./bin/revmcp-hub file download --endpoint https://mcp.example.com/mcp/app01 \
  --remote /data/deploy/infrastructure.yaml --local ./infrastructure.received.yaml
```

省略 `--overwrite` 时，目标已存在会拒绝。显式覆盖会以权限 `0600` 的新文件替换旧文件。远端路径须为绝对路径，父目录必须存在，上传和下载均拒绝远端符号链接及特殊文件。

默认单次传输。弱网时在上面的命令后加 `--resumable`，按每段 8,000,000 字节传输，最多 13 段。可用 `--parallel 2` 或 `--parallel 4` 开启并行分段，默认 1 路。CLI 对中断的分段有限重试。上传进程中断时，在原命令中加入 `--transfer-id <上次输出的 ID>`，保持目标、源文件和覆盖选项不变。下载在本次 CLI 进程内重试，进程退出后不保存本地暂存。服务器端未完成任务空闲约 15 分钟清理，单任务最长 60 分钟。重启不保留进度。

### 直接使用 MCP 和 HTTP

1. 调用 `prepare_upload` 或 `prepare_download`。聚合端点须传 `target_id`。新任务传绝对路径 `path`，可选 `mode` 为 `single` 或 `resumable`。上传还需原文件的 `size`、小写十六进制 `sha256` 和可选的 `overwrite`。
2. 将回执中的相对路径 `url` 仅拼到已配置的 Hub 来源，以下称 T。每个数据请求使用 `Authorization: Bearer <transfer_token>`。禁止打印票据、放入 URL、跟随重定向或发送到其他来源。MCP 回执仍可能被宿主记录。
3. **票据最长 5 分钟**，且不超过签发所用 MCP 凭证的剩余有效期。自然过期不打断已获准的流。下一段、提交或查回执遇到 401 时，以有效 MCP 凭证调用原准备工具，参数只传 `transfer_id` 和聚合所需目标。新票替换旧票，不能重置一次性数据操作。主动撤权会阻止新请求并中止在途传输。
4. 普通上传用 `PUT T`，直接发送原始字节。所有 PUT 明确提供 Content-Length，禁止 chunked。检查回执中的 published、size 和 sha256。若 durability 为 unknown，文件已发布但目录同步未确认，不能盲目重试。上传响应丢失时先查询 `GET T/status`。
5. 普通下载用 `GET T` 写本地临时文件，随后 `GET T/status` 核对长度与 SHA-256，通过后再发布。完成回执独立保留 5 分钟。HTTP 200 本身不能证明完整。
6. 可恢复上传先 `POST T/parts`，按返回的 `parts` 已完成索引跳过对应段。用 `PUT T/parts/{index}` 和 `X-Part-SHA256` 上传缺失段，索引从 0 开始。最后 `POST T/complete`，校验全文件后发布。
7. 可恢复下载先 `HEAD T` 取得长度和以整文件摘要表示的强 ETag，再用 `GET T` 携带 `If-Match` 和单个 `Range: bytes=起点-终点`。逐段校验 206、Content-Range 和 ETag，重组后复核全文件。空文件只需核对摘要。用 `DELETE T` 释放暂存或文件句柄，不会删除已发布文件。
