# MCP 工具与权限

[返回首页](../README.md) · [部署与凭证](operations.md) · [单文件传输](#单文件传输)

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

- `/mcp`：聚合端点，可调用 `list_targets` 并在多台授权目标机间切换联调。
- `/mcp/{target_id}`：单机隔离端点，工具 Schema 自动隐藏 `target_id`，严格锁定单一目标机。

单机端点不提供 `list_targets`。例如，调用 `list_processes` 查看常驻内存占用最高的五个进程时，聚合端点传 `{"target_id":"remote-99","limit":5}`，单机端点传 `{"limit":5}`。可以加 `filter` 按名称或命令行筛选。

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
| `get_system_info` | 纯 Go 采集 CPU/内存/负载/内核/挂载点 | `read` | `readonly` |
| `list_processes` | 纯 Go 采集 `/proc/[pid]` 进程列表（按 RSS 排序） | `read` | `readonly` |
| `list_listening_ports` | 纯 Go 采集 `/proc/net` 监听端口与连接统计 | `read` | `readonly` |
| `read_file` | 分块（`offset`）或尾部（`tail_lines`）读取文件，每次最多 128 KiB | `read` | `readonly` |
| `file`（`action=download`） | 下载完整文件，最多 10 MB | `read` | `readonly` |
| `file`（`action=upload`） | 上传完整文件，最多 10 MB，校验后原子落盘 | `exec:full` 或 `exec:session` | `full` |
| `grep_file` | 流式正则检索文件（受匹配数与字节上限保护） | `read` | `readonly` |
| `exec_command` | 无状态执行单条非交互命令（支持取消与进程组查杀） | `exec:restricted`（目标为 `full` 时需 `exec:full`） | `restricted` / `full` |
| `shell_session` | 有状态持久化 Shell 会话（`open`/`run`/`close`） | `exec:session` | `full` |

### 控制诊断回包大小

例如，在单机端点调用 `read_file` 时，传入 `{"path":"/var/log/app.log","tail_lines":20,"max_bytes":4096}` 可查看最后 20 行，正文最多 4 KiB。请换成目标上实际存在且允许读取的日志路径。

已知目标 ID 时可直接调用对应工具。先在目标端按对象和时间窗筛选，只返回所需字段、计数或日志行。常规诊断可从 `max_bytes: 4096` 开始。聚合及单目标端点的 `exec_command`、`grep_file` 和 `read_file` 均支持此参数。省略时仍为 32 KiB，上限为 128 KiB。字节预算约束远程正文，MCP 包装、JSON 转义和截断提示另计。

`exec_command` 回包包含退出码、耗时、是否超时及丢弃的字节数。命令或匹配结果截断时，优先缩小查询范围。使用 `read_file` 分块读取时，将返回的 `next_offset` 作为下次的 `offset`。下载完整文件可使用 [CLI](#单文件传输)。

### 审核命令

`restricted` 模式用 Shell 语法树检查命令和参数。`full` 模式允许以 Agent 进程的系统权限运行 Shell，文件工具的路径规则无法限制 Shell。审批前请核对目标、工作目录和完整命令。

如果 `exec_command` 的审批表单将 `command` 显示为带省略号的单行，在选择 `Allow` 前，用鼠标点击上方同一条 `Calling … exec_command` 下的 `+ Show details`。在对话区滚动查看展开的 JSON 参数，核对完整的 `command`、目标机和工作目录（如有）。单机端点的目标机由连接 URL 确定。

Codex CLI 0.171.0 会将表单里的字符串参数压成单行并截短。展开调用详情可查看包含换行和引号转义的原始 JSON 参数。若当前终端无法展开详情，或仍看不到完整命令，选择 `Cancel`，让 Codex 改用专用诊断工具或将任务拆成能逐条审查的短命令。[Codex CLI 审批预览实现](https://github.com/openai/codex/blob/rust-v0.171.0/codex-rs/tui/src/bottom_pane/mcp_server_elicitation.rs#L464-L502)

## 单文件传输

每个文件最多 **10 MB（10,000,000 字节）**，按压缩前的大小计算。CLI 上传和 Agent 下载会在 gzip 能使文件更小时使用压缩。接收端限量解压并核对原始文件的 SHA-256，再将原始内容落盘。CLI 回执中的 `size` 是原始大小，`encoding` 和 `wire_size` 显示所用编码及编码后、Base64 前的字节数。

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

以下示例沿用源码构建的目录结构。在文件所在机器使用 `revmcp-hub file`。环境变量 `REVMCP_BEARER_TOKEN` 使用该渠道的 `mcp_bearer`。CLI 从磁盘读取或写入文件，输出传输元数据。自定义反向代理需允许 MCP 请求体至少 14 MiB，以支持无法压缩的 10 MB 文件。

```bash
./bin/revmcp-hub file upload --endpoint https://mcp.example.com/mcp \
  --target app01 --local ./infrastructure.yaml --remote /data/deploy/infrastructure.yaml

./bin/revmcp-hub file download --endpoint https://mcp.example.com/mcp/app01 \
  --remote /data/deploy/infrastructure.yaml --local ./infrastructure.received.yaml
```

省略 `--overwrite` 时，目标已存在会拒绝。显式覆盖会以权限 `0600` 的新文件替换旧文件。远端路径须为绝对路径，父目录必须存在，上传和下载均拒绝远端符号链接及特殊文件。

直接调用 MCP 时，工具名为 `file`，参数为 `action`（`download` 或 `upload`）和 `path`。聚合端点还需要 `target_id`。上传另须提供 `upload` 对象，包含原始大小 `size`、原始内容摘要 `sha256`、`encoding`（`identity` 或 `gzip`）、`wire_size`、`content_base64` 和可选的 `overwrite`。下载返回 `remote_output` 内的 Base64 和结构化元数据。几 MB 的文件优先用 CLI，避免把负载带入 AI 上下文。由于 `file` 支持上传，客户端可能对下载也显示写入审批，请核对 `action`。

从 v0.2.0 升级时，请先查看[文件工具与权限迁移说明](releases/v0.2.1.md)。
