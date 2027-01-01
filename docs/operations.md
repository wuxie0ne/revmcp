# 部署与渠道管理

[返回首页](../README.md) · [工具与权限](tools.md) · [管理 API](design.md#admin-http-api)

## 准备 Hub

下文在仓库根目录运行 Hub 和管理命令。源码构建的 `./bin/revmcp-hub` 适用于 Linux amd64，Linux arm64 请用 `./bin/revmcp-hub-linux-arm64`。使用[发行包](https://github.com/wuxie0ne/revmcp/releases)时，进入对应架构的 Hub 解压目录，将 `./bin/revmcp-hub` 换成 `./revmcp-hub`。Agent 命令在目标机的二进制所在目录运行。示例使用 Bash。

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

### Docker Compose 部署与更新

[Compose 配置](../compose.yaml) 在 Linux amd64 或 arm64 主机上运行一个 Hub。先安装 Docker Compose 和[源码构建工具链](development.md#构建与验证)。从仓库根目录操作。首次部署时完成以下准备，已有部署保留原密钥和渠道状态。

1. 从模板创建 `config.yaml`，使用单端口，管理地址改为 `http://127.0.0.1:8087`。保留 `tokens.state_path: "./revmcp-tokens.json"` 和标准错误审计输出。Compose 在容器内覆盖监听地址，宿主机只发布 `127.0.0.1:8087`。
2. 将上文的两把签名密钥、管理员摘要和 `REVMCP_USER` 写入权限为 0600 的 `.env`。运行 `id -u` 和 `id -g` 获取状态目录所有者的数字 UID、GID，按 `REVMCP_USER=1000:1000` 格式填写。管理员令牌原值只供管理终端使用。排查配置时使用 `docker compose config --quiet`，避免把密钥输出到终端。
3. 用上述账号执行 `install -d -m 700 .revmcp .revmcp/data`。从旧服务迁移时先备份旧程序，停止旧服务，复制最新渠道状态到 `.revmcp/data/revmcp-tokens.json`，核对所有者及 0600 权限。不要单独挂载 JSON 文件，Hub 会在同目录创建临时文件并原子替换。

首次启动或更新到当前 Git 提交时执行以下命令。更新源码时先检查本地改动，再执行 `git pull --ff-only`。

```bash
./scripts/build-compose.sh &&
  DOCKER_BUILDKIT=1 docker compose up -d --build hub
docker compose ps
curl -fsS --retry 5 --retry-connrefused http://127.0.0.1:8087/healthz
docker compose exec -T hub /revmcp-hub --version
```

[构建脚本](../scripts/build-compose.sh) 取当前 `HEAD` 的源码编译 Hub 和内嵌管理台，忽略未提交的源码修改。Docker 只打包 `bin/compose/` 下的可执行文件，单独执行 `docker compose up -d --build` 不会重新编译源码。容器由 Docker 按 `unless-stopped` 策略重启。核对管理台中的渠道和在线主机后，停用旧服务的自启动。新版文件传输需同步更新 Agent。

备份 `config.yaml`、`.env` 和 `.revmcp/data/`。切换后以挂载目录中的状态为准。回退前停止容器，核对旧版本的状态兼容性，将最新状态同步回旧配置指定的位置，再启动旧程序，避免恢复已吊销的凭证。

### 启动前检查

更新程序或调整配置后，先用准备启动的同一个 Hub 读取配置。

```bash
./bin/revmcp-hub --version
./bin/revmcp-hub serve --config hub.channels.local.yaml --check-config
```

检查会展开环境变量，核对单份 YAML 中的字段、凭证配置、渠道策略和监听地址格式。启动时有 `--listen` 或 `--tunnel-listen` 覆盖项的，检查时也传入相同参数。通过时输出 `configuration valid` 和生效配置摘要。单端口看 `listen`，分端口看 `mcp_listen`。浏览器使用这个端口和 `console_path`，不要连接专用的 `tunnel_listen`。`0.0.0.0` 代表监听范围，访问时换成管理机可达的 Hub IP 或域名。

此命令不绑定端口、打开审计文件或读取和锁定渠道状态，可在服务运行中执行。端口占用、目录写权限、签名密钥与历史状态是否匹配仍由实际启动检查。`--check-config` 与 `--accept-signing-key-change` 互斥。

## Web 管理台

页面随 Hub 二进制分发，无需部署前端服务、Node.js 或数据库。配置示例启用了管理台，已有配置若省略 `management.console` 则默认关闭。按需在现有 `management` 节点下加入 `console: true` 并重启 Hub。关闭该开关会移除整个 `/console/`，原有 Admin API 和 CLI 仍可用。

1. 在管理机用桌面浏览器打开 `http://127.0.0.1:8443/console/`。建议窗口宽度至少 1024 像素。默认情况下，远程访问可通过 SSH 本地转发至 Hub 回环地址，或在受控管理网络使用专用 HTTPS 入口。公网反代示例不转发管理页面及接口。
2. **管理员**使用 `REVMCP_ADMIN_TOKEN` 原值。新建渠道可选配置预设，或填写目标规则、最高模式、注册有效期、MCP 有效期和权限。自定义渠道默认仅授予 `read`。接入向导的「启动 Agent」和「配置 MCP 客户端」可分别填写两端实际可达的 Hub 地址，填写到端口为止。启动片段和客户端示例不包含凭证原值。首次接入需在目标机放置并启动 Agent，可在「运行限制」选择自动退出时间和读取路径。
3. 「渠道与凭证」可按目标名查找渠道，筛出失效凭证，在「管理」中重显、轮换、吊销或删除渠道。「在线主机」可查看 Agent 版本、协商协议、实时连接所用注册凭证的到期时间。渠道和主机列表对全部结果搜索、筛选后再分页，每页 25 条。**下线过期连接会重新检查所有渠道**，范围不受筛选和分页影响。下线仅表示目标接受退出请求，稍后刷新确认。Web 不提供删除 Agent 二进制的选项。
4. **渠道用户**使用带 `read` 的 MCP Bearer 登录，只能看到获授权的在线主机。管理员点击「进入渠道」或「打开主机」时需输入渠道名确认。浏览器通过已审计的接口只取得该渠道有效的 MCP Bearer，清除本页管理员身份，重新获取可见主机。指定的目标仍可见时自动采集系统信息。返回管理员需重新登录。仅有执行权限的渠道仍可使用原有 MCP 客户端。
5. 页面使用同源的 `/console/`、`/admin/`、`/mcp`、`/mcp/{target_id}` 和 `/transfer/`。如配置专用管理反代，需要在此受控入口同时转发这些路径、Authorization 及 MCP 请求头，为文件路由允许 100,000,000 字节，关闭代理缓存和双向缓冲，传递客户端断开。不得在公网 MCP 入口追加管理路由。将页面和接口置于专用可信来源，避免同源托管第三方脚本或用户文件。

凭证仅用于当前页面的请求，不写入 URL、Cookie 及浏览器本地存储。退出、刷新页面或空闲 30 分钟后需重新输入。凭证失效后下一次请求会被服务端拒绝。退出页面不会吊销已复制的凭证。请妥善管理剪贴板和终端历史。

### 超管 MCP 密钥

默认未启用。通过 HTTPS 或本机回环地址登录管理员，在「渠道与凭证 → 超管 MCP 密钥」点击「生成密钥」，复制到密码管理器后点击「已保存」。原文只在生成和轮换时返回，关闭后丢失需重新轮换。Hub 将 SHA-256 摘要保存在 `tokens.state_path` 指定的状态文件，重启保留，无需修改环境变量。恢复旧备份可能恢复旧密钥，恢复后应核对指纹并按需轮换。

- 将密钥用作 [聚合 MCP 端点](tools.md#跨渠道访问) 的 Bearer。持有者可读取所有现有和新增渠道的主机信息及 Agent 允许的文件。即使渠道 MCP 凭证已失效，超管只读权限仍然有效。密钥不能登录管理台或调用管理 API。
- 需要执行时，在同一窗口选择一个具有有效执行权限的渠道，核对权限后点击「授予临时执行权限」。**所有持有该超管密钥的客户端**共同获得该渠道的执行权限，最多 10 分钟，且不超过渠道 MCP 凭证的有效期。命令、上传和持久 Shell 仍按具体 Scope、Agent 模式和路径规则检查。
- 渠道同名重建、MCP 凭证轮换或临时授权被替换后，旧窗口的授权或撤销请求可能返回 `409`。关闭窗口，刷新渠道列表并重新核对权限，避免自动重试。
- 「撤销执行授权」、Hub 重启、渠道删除、该渠道 MCP 凭证轮换或吊销会结束授权。轮换或停用超管密钥也会清除授权。权限变化影响新请求，已经派发的操作可能继续执行。
- 点击「轮换密钥」并确认后，立即复制新密钥并更新所有客户端。点击「停用密钥」并确认可关闭跨渠道访问。操作不影响普通渠道密钥。若请求中断，重新打开窗口核对指纹。审计中通过 `admin.super_mcp.*` 查看管理操作，通过 `super:mcp` 查看工具调用。成功授予和撤销时，按 `channel_id` 和 `args_redacted.grant.grant_id` 关联审计记录，可核对执行 Scope 和原定截止时间。

### 临时通过 HTTP 访问

默认情况下，浏览器会阻止在非回环地址上通过 HTTP 登录。仅在已限制访问的可信网络中临时直连时，才在现有 `management` 节点中合并以下两项。保留原有的 `hub_url` 和 `admin_token_sha256`。

```yaml
management:
  console: true
  allow_insecure_http: true
```

重启 Hub 并刷新页面。假设管理地址为 `10.0.0.8`、监听端口为 `40051`，打开 `http://10.0.0.8:40051/console/`。Hub 启动日志和登录页都会提示明文风险。若浏览器禁止自动复制凭证，可在接入向导中点击「显示」后手动复制。

HTTP 本身不加密凭证、命令和文件。该开关仅控制管理台登录页，管理操作和 MCP 调用仍需有效凭证。`0.0.0.0` 会监听所有 IPv4 接口，使用 Tailscale 等专网时请限制来源，避免其他网络也能直连 Hub。切换到浏览器侧的 HTTPS 入口后，将 `allow_insecure_http` 改回 `false` 或删除，重启 Hub 并刷新页面。反代到 Hub 的上游仍可使用隔离的本机 HTTP。

## 版本兼容与升级

两端的 `--version` 显示构建版本、可处理的 RPC 范围和文件协议版本。在「在线主机」或 MCP `list_targets` 中查看已连接 Agent 的版本和实际协议。当前实现只声明 RPC 2，文件协议为 3。两种协议独立编号。

| Hub 与 Agent | 结果 |
| --- | --- |
| 一端为 v0.2.x，另一端为本次新构建 | 拒绝注册。旧握手未声明可协商范围。 |
| 产品版本不同，双方均支持 RPC 2 | 可注册，选择双方最高共同版本。 |
| 假设 Hub 支持 2–3，Agent 支持 3–4 | 选择 3。这是协议演进示例。 |
| 范围无交集、缺失、非法或 Hub 选择不符 | 拒绝连接。检查两端日志中的 `UNSUPPORTED` 或协议协商错误。 |
| RPC 兼容，文件协议缺失或不匹配 | 主机仍可诊断，文件传输禁用。 |

### 诊断工具迁移

聚合端点提供 8 个工具，单机端点提供 7 个。升级 Hub 后刷新 MCP 工具列表，更新自动化调用和工具白名单。旧的 `get_system_info`、`list_processes`、`list_listening_ports` 分别迁移到 [`diagnose`](tools.md#工具清单) 的 `view=system`、`view=processes`、`view=ports`。审计查询改用 `tool=diagnose` 和对应的 `view`。旧审计记录保持原样。检索扫描上限和取消检查由新版 Agent 实施，升级期间旧 Agent 仍按旧规则扫描。

### 文件协议 v3 升级

停止新传输，排空旧请求，按 [Nginx 示例](../deploy/nginx.example.conf) 配置北向 `/transfer/` 和南向 `/agent/ws`。同一 Agent 会向同一入口建立控制与文件两条 WebSocket。代理须透传 Authorization、Revmcp-File-Session 和 Revmcp-Target，禁止记录凭证。数据连接重建仍需有效注册凭证。单 Hub 保存传输状态，反代必须将关联请求送达同一实例。

同步升级 Hub、Agent、CLI 和管理台静态资源，刷新客户端工具列表。旧 `file` 调用需迁移到[新方法](tools.md#单文件传输)。主 RPC 仍为 2，文件协议不匹配时禁止文件传输。正常升级无需轮换凭证或迁移已发布文件。回退时成套还原程序和反代配置，不能恢复内存中的传输。

full Agent 默认使用 `$HOME/.local/state/revmcp/<Hub 与目标标识的摘要前缀>`。没有 HOME、使用只读根目录或运行多个实例时，为每个实例设置独立的 `REVMCP_TRANSFER_DIR` 绝对路径，使用可信持久目录，属主须为 Agent 用户，权限 0700。目录不可用会禁用上传。启动时按登记的目录、文件身份和权限回收残留。若日志提示人工检查，请在该私有目录核对记录和实际文件，尤其是共享可写目录、挂载变化或目录移动的情况。禁止按前缀批量删除。

### 旧版渠道升级

首次切换请安排短暂停机，先备份配置、签名密钥和渠道状态，在同一维护窗口停止旧 Agent 和 Hub，替换 Hub 并启动，再逐台替换、启动 Agent。保持签名密钥和状态文件不变时，仍有效的渠道凭证可继续使用。注册凭证已到期或已吊销时，需要先签发新凭证或轮换，再重连。回退到 v0.2.x 时同样要成套恢复两端，移除旧解析器不识别的 `management.console` 和 `management.allow_insecure_http`。不要用过期的状态快照覆盖后续的吊销记录。

后续滚动升级前先检查新旧各端协议范围。新 Hub 仍覆盖已部署 Agent 时，可先升级 Hub，再逐步更换 Agent。没有共同版本时先安排同时升级，或经实现了两套协议的中间版本迁移。升级后核对目标数量、实际协议和文件能力，并试调只读工具。

## 配置网络

[配置模板](../deploy/hub.channels.example.yaml)默认仅监听 `127.0.0.1:8443`，Hub 自身提供明文 HTTP 和 WS。跨主机接入时，按 [Nginx 示例](../deploy/nginx.example.conf)设置域名和 TLS 证书。示例在同一域名的 443 端口代理以下路径，管理接口留在本机。

| 路径 | 用途 |
| --- | --- |
| `/mcp`、`/mcp/{target_id}` | 客户端用 HTTPS 发起 MCP 请求 |
| `/transfer/` | 同源文件请求，单次最多 100,000,000 字节 |
| `/agent/ws` | Agent 主动建立控制与数据 WSS 连接，代理需转发 WebSocket 升级头 |
| `/healthz` | GET 返回 `ok` 仅说明 Hub 可达，在线目标用管理台或 `token list` 确认 |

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
(
  read -rs -p 'enrollment_token: ' REVMCP_ENROLL_TOKEN || exit 1
  export REVMCP_ENROLL_TOKEN
  ./revmcp-agent-linux-amd64 \
    --hub wss://mcp.example.com/agent/ws \
    --target-id remote-99 \
    --mode readonly \
    --allow-path '/var/log/*' \
    --tag env=prod \
    --ttl 2h
)
```

命令在 Bash 子 Shell 中读取注册凭证，结束后不会把变量留在交互终端。Agent 保留重连所需的值，子命令和持久会话不会继承 `REVMCP_ENROLL_TOKEN`。完整执行仍能使用 Agent 账号的系统权限，请使用独立低权限账号并避免在启动环境注入无关密钥。WSS 连接支持 `HTTPS_PROXY`，内网自签证书可加 `--ca-cert`。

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
| 访问管理台提示连接被拒绝 | 用[配置检查](#启动前检查)核对实际端口和 `console`。启动后先从 Hub 本机测试同端口的 `/healthz` 和 `/console/`，再排查外部路由和防火墙。 |
| YAML 报 `field allow_insecure_http not found` | 检查字段是否在 `management` 下，并确认运行的是包含该开关的 Hub。源码部署运行 `make build-native` 后使用 `bin/revmcp-hub-linux-<架构>`。旧构建需移除不支持的键，即使值为 `false`。 |
| 管理台仍要求 HTTPS | 在同一地址检查 `/console/api/settings`。允许 HTTP 登录时应返回 `{"allow_insecure_http":true}`，确认已重启正确的 Hub 并刷新页面。 |
| 通过反代进入渠道时 MCP 返回 403 | 若 Hub 上游是回环地址，MCP SDK 要求上游 `Host` 同样为回环地址，如 `127.0.0.1:8443`。参见 [Nginx 示例](../deploy/nginx.example.conf)。 |
| Agent 无法注册 | 对照 `--target-id`、渠道目标规则和模式上限，检查注册凭证是否有效、同名目标是否在线。 |
| MCP 返回 401 | 检查请求头是否使用有效的 `mcp_bearer`，以及客户端是否仍在用轮换前的值。 |
| 浏览器访问 MCP 返回 405 | 认证通过后，无状态端点拒绝 GET 和 DELETE。用 `/healthz` 检查连通性，再用 MCP 客户端发起 POST。 |
| 工具可见但调用被拒绝 | 对照[权限表](tools.md#工具清单)检查渠道范围、Agent 实际模式和路径规则。 |
