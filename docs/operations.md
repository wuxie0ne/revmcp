# 部署与渠道管理

[返回首页](../README.md) · [工具与权限](tools.md) · [管理 API](design.md#admin-http-api)

## 准备 Hub

下文在仓库根目录运行 Hub 和管理命令。使用[发行包](https://github.com/wuxie0ne/revmcp/releases)时，进入解压后的 Hub 目录，将 `./bin/revmcp-hub` 换成 `./revmcp-hub`。Agent 命令在目标机的二进制所在目录运行。示例使用 Bash。

渠道将 Agent 注册 Token 与 AI 客户端的 MCP Bearer 绑定到同一目标规则。复制[渠道配置模板](../deploy/hub.channels.example.yaml)，在 Hub 和管理终端加载对应的凭证。

```bash
cp deploy/hub.channels.example.yaml hub.channels.local.yaml

# 首次设置时生成，并将这些值保存在部署使用的凭证存储中。
export REVMCP_SIGNING_SECRET="$(openssl rand -hex 32)"
export REVMCP_MCP_SIGNING_SECRET="$(openssl rand -hex 32)"
export REVMCP_ADMIN_TOKEN="$(openssl rand -hex 32)"
export REVMCP_ADMIN_TOKEN_SHA256="$(
  printf '%s' "$REVMCP_ADMIN_TOKEN" | sha256sum | cut -d ' ' -f 1
)"
```

Hub 启动时读取两把签名密钥和 `management.admin_token_sha256` 指定的管理员 Bearer 摘要。管理终端读取管理员 Bearer 原值 `REVMCP_ADMIN_TOKEN`，并从同一配置的 `management.hub_url` 取得 Hub 地址。重启时加载已保存的值。状态文件路径相对于 YAML 所在目录，由一个 Hub 进程持有，启动前需准备可写的父目录。

模板的 `audit_log_path: "-"` 将 JSONL 审计写入标准错误。需要单独保存时设为可写的日志文件路径。管理员原始凭证只需提供给管理终端，Agent 和 MCP 客户端各自只需一枚渠道凭证。

## 版本兼容与升级

两端的 `--version` 显示构建版本、可处理的 RPC 范围和文件协议版本。在 MCP `list_targets` 中查看已连接 Agent 的版本和实际协议。当前实现只声明 RPC 2，文件协议为 2。两种协议独立编号。

| Hub 与 Agent | 结果 |
| --- | --- |
| 一端为 v0.2.x，另一端为本次新构建 | 拒绝注册。旧握手未声明可协商范围。 |
| 产品版本不同，双方均支持 RPC 2 | 可注册，选择双方最高共同版本。 |
| 假设 Hub 支持 2–3，Agent 支持 3–4 | 选择 3。这是协议演进示例。 |
| 范围无交集、缺失、非法或 Hub 选择不符 | 拒绝连接。检查两端日志中的 `UNSUPPORTED` 或协议协商错误。 |
| RPC 兼容，文件协议缺失或不匹配 | 主机仍可诊断，文件传输禁用。 |

首次切换请安排短暂停机，先备份配置、签名密钥和渠道状态，在同一维护窗口停止旧 Agent 和 Hub，替换 Hub 并启动，再逐台替换、启动 Agent。保持签名密钥和状态文件不变时，仍有效的渠道凭证可继续使用。注册凭证已到期或已吊销时，需要先签发新凭证或轮换，再重连。回退到 v0.2.x 时同样要成套恢复两端。不要用过期的状态快照覆盖后续的吊销记录。

后续滚动升级前先检查新旧各端协议范围。新 Hub 仍覆盖已部署 Agent 时，可先升级 Hub，再逐步更换 Agent。没有共同版本时先安排同时升级，或经实现了两套协议的中间版本迁移。升级后核对目标数量、实际协议和文件能力，并试调只读工具。

## 配置网络

[配置模板](../deploy/hub.channels.example.yaml)默认仅监听 `127.0.0.1:8443`，Hub 自身提供明文 HTTP 和 WS。跨主机接入时，按 [Nginx 示例](../deploy/nginx.example.conf)设置域名和 TLS 证书。示例在同一域名的 443 端口代理以下路径，管理接口留在本机。

| 路径 | 用途 |
| --- | --- |
| `/mcp`、`/mcp/{target_id}` | 客户端用 HTTPS 发起 MCP 请求 |
| `/agent/ws` | Agent 主动建立 WSS 连接，代理需转发 WebSocket 升级头 |
| `/healthz` | GET 返回 `ok` 仅说明 Hub 可达，在线目标用 `token list` 确认 |

如需独立隧道端口，设置 `tunnel_listen: "127.0.0.1:9443"` 或启动参数 `--tunnel-listen 127.0.0.1:9443`，同步修改 Nginx 的 `revmcp_hub_tunnel` 上游。此时原监听端口不再处理 `/agent/ws`。代理对外仍可使用 443。

## 启动与签发

```bash
# 启动 Hub
./bin/revmcp-hub serve --config hub.channels.local.yaml

# 另开一个已加载管理员凭证的终端，按预设策略签发
./bin/revmcp-hub token issue --config hub.channels.local.yaml --name channel-01 --profile single
./bin/revmcp-hub token issue --config hub.channels.local.yaml --name channel-02 --profile fleet

# 也可以临时指定策略
./bin/revmcp-hub token issue --config hub.channels.local.yaml \
  --name mcp-remote-99 --scope read --allowed-target remote-99 --ttl 24h
```

`--mode` 控制 Agent 的最高运行模式。两种签发有效期及 Agent 运行时限见[凭证与连接的生命周期](#凭证与连接的生命周期)。

模板中 `single` 只允许 `remote-99`，注册凭证有效期 2 小时。`fleet` 允许 `open-*`，注册凭证有效期 30 分钟。两者默认只授予 `read`，MCP Bearer 有效期 24 小时。

## 接入目标机

将单文件二进制 `bin/revmcp-agent-linux-amd64`（或 `arm64`）拷贝至目标机。下面以 `single` 预设的 `remote-99` 为例，使用签发结果里的 `enrollment_token`。

```bash
read -rs -p 'enrollment_token: ' REVMCP_ENROLL_TOKEN
export REVMCP_ENROLL_TOKEN

# 走 HTTPS/WSS（公网或内网反代，支持 HTTPS_PROXY；内网自签证书可加 --ca-cert）
./revmcp-agent-linux-amd64 \
  --hub wss://mcp.example.com/agent/ws \
  --target-id remote-99 \
  --mode readonly \
  --allow-path '/var/log/*' \
  --tag env=prod \
  --ttl 2h
```

`--allow-path` 限制读取、搜索和下载，`--deny-path` 也适用于上传。两个参数均可重复指定。可选的 `--self-destruct-on-exit` 会在退出时尝试删除 Agent 二进制，仅在需要清理临时副本时使用。

> 默认内置高危路径黑名单（`/etc/shadow`、`/proc/*/environ`、`/root/.ssh/*`、`/home/*/.ssh/*`、`/etc/kubernetes/pki/*` 等）；仅在明确需要时可通过 `--no-default-deny` 关闭。

使用 `fleet` 时，可以在两台目标机上用 `channel-02` 的注册 Token，分别指定 `--target-id open-1` 和 `--target-id open-2`。Hub 直接拒绝同渠道的同名在线连接。网络闪断后，Agent 会在旧连接被 Hub 的 keepalive 清理后按退避策略重连。不同渠道可以各有一个 `open-1`。通配符注册 Token 的持有者可以声明本渠道内任意匹配的空闲名称。

使用聚合端点 `/mcp` 时，可调用 `list_targets` 查看当前渠道获准访问的在线目标。把同一渠道的 `mcp_bearer` 配给[客户端](tools.md#选择端点)。

## 渠道凭证管理

下列命令分别演示独立操作。轮换前准备好更新对应客户端或 Agent，删除渠道会断开全部在线目标。

```bash
# 每个渠道一行，显示目标规则、Agent 最高模式、注册凭证到期时间和在线目标
./bin/revmcp-hub token list --config hub.channels.local.yaml
# 只查看有效凭证元数据
./bin/revmcp-hub token list --config hub.channels.local.yaml --channel channel-01 --details
# 重新获取指定渠道当前有效的凭证原值（管理员）
./bin/revmcp-hub token list --config hub.channels.local.yaml --channel channel-01 --show-secrets
# 轮换或吊销指定类型（agent 或 mcp）
./bin/revmcp-hub token rotate --config hub.channels.local.yaml --channel channel-01 --kind mcp
./bin/revmcp-hub token revoke --config hub.channels.local.yaml --channel channel-01 --kind agent
# 对单个在线节点请求退出
./bin/revmcp-hub target kick --config hub.channels.local.yaml --channel channel-02 --target open-1
# 请求所有使用已过期注册凭证接入的在线 Agent 退出
./bin/revmcp-hub target kick --config hub.channels.local.yaml --expired
# 退出时同时删除该节点上的 Agent 二进制
./bin/revmcp-hub target kick --config hub.channels.local.yaml --channel channel-02 --target open-1 --self-destruct
# 删除渠道、吊销两类凭证并断开该渠道全部连接，随后可用原名重建
./bin/revmcp-hub channel delete --config hub.channels.local.yaml --name channel-02
```

Hub 可从签发元数据和签名密钥重现原凭证。列表默认隐藏原值，`--show-secrets` 只返回仍有效的凭证。Hub 发现签名密钥与状态文件不一致时会拒绝启动。确认换钥时，用新密钥和 `serve --config hub.channels.local.yaml --accept-signing-key-change` 启动一次，永久吊销受影响的渠道凭证，再通过 `token rotate` 签发对应类型的新凭证。

### 凭证与连接的生命周期

| 时限 | 设置方式 | 到期后的行为 |
| --- | --- | --- |
| Agent 注册凭证 | `token issue --agent-ttl` | 新连接和重连收到 HTTP 401。已经建立的隧道继续在线。 |
| MCP Bearer | `token issue --ttl` | 使用该凭证的新 MCP 请求收到 HTTP 401，包括已有 AI 会话发起的请求。 |
| Agent 运行时限 | 启动 Agent 时设置 `--ttl` | 从进程启动时计时。到期后 Agent 退出，隧道断开。 |

吊销 Agent 注册凭证也会阻止新连接和重连。管理员可用 `target kick` 下线单个在线目标，或用 `target kick --expired` 扫描所有渠道并下线使用已过期注册凭证接入的 Agent。批量操作按每条连接注册时的凭证到期时间判断，轮换出的新凭证有自己的到期时间。命令返回逐目标结果，任一 Agent 未接受退出请求时返回非零退出码。

## 排查接入问题

| 现象 | 检查项 |
| --- | --- |
| Hub 拒绝启动 | 确认签名密钥与已有状态匹配、状态目录可写、没有其他 Hub 持锁。 |
| Agent 无法注册 | 对照 `--target-id`、渠道目标规则和模式上限，检查注册凭证是否有效、同名目标是否在线。 |
| MCP 返回 401 | 检查请求头是否使用有效的 `mcp_bearer`，以及客户端是否仍在用轮换前的值。 |
| 浏览器访问 MCP 返回 405 | 认证通过后，无状态端点拒绝 GET 和 DELETE。用 `/healthz` 检查连通性，再用 MCP 客户端发起 POST。 |
| 工具可见但调用被拒绝 | 对照[权限表](tools.md#工具清单)检查渠道范围、Agent 实际模式和路径规则。 |
