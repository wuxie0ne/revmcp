# revmcp

revmcp 是一个面向 Linux 运维和临时开发测试的反向 MCP 网关。管理员可以在浏览器中管理渠道和主机，渠道用户可以通过 Web 或 MCP 客户端诊断目标机。每台内网主机运行一个静态编译的 Go Agent，主动连接 Hub，**无需开放入站端口**。即使容器里没有 Shell、`ps` 或 `ss`，也能查看系统负载、进程和监听端口。

[下载发行版](https://github.com/wuxie0ne/revmcp/releases) · [在线文档](https://github.com/wuxie0ne/revmcp/tree/main/docs) · [架构设计](docs/design.md) · [MIT](LICENSE)

<picture>
  <source media="(max-width: 680px)" srcset="docs/assets/architecture-mobile.svg">
  <img src="docs/assets/architecture.svg" alt="MCP 客户端通过 HTTPS 访问 /mcp，内网 Agent 通过 WSS 主动连接 /agent/ws。Nginx 在 443 端口接入，转发到本机 127.0.0.1:8443 上的 Hub。">
</picture>

箭头表示谁发起连接。Hub 通过已有隧道发送诊断请求。本机试用可跳过 [Nginx 反代](deploy/nginx.example.conf)。

> **升级提示**　本分支从 RPC 2 开始协商协议。v0.2.x 的 Hub 和 Agent 无法与新版本混用，首次升级请[一起更换两端](docs/operations.md#版本兼容与升级)。以下 Web 步骤需要包含管理台的新构建。

长期运行 Hub 可使用 [Docker Compose 部署与更新](docs/operations.md#docker-compose-部署与更新)，默认只发布到本机 `127.0.0.1:8087`。

## 本机试用

以下示例在 **Linux amd64** 上用 Bash 启动一个只读目标。在 Linux arm64 上使用源码构建时，将下文的 Hub 和 Agent 可执行文件分别换成 `./bin/revmcp-hub-linux-arm64` 和 `./bin/revmcp-agent-linux-arm64`。

- **源码** · 安装 mise，按[构建指南](docs/development.md#构建与验证)在仓库根目录运行 `make build`，生成 amd64 和 arm64 两套程序。仅构建本机架构可运行 `make build-native`。
- **发行包** · 将 Hub 和 Agent 的可执行文件放入 `bin/`，将 Hub 包中的 `deploy/` 放在与 `bin/` 同级的目录。

**1. 启动 Hub。** 本次试用使用临时目录和随机密钥。长期部署请按[部署指南](docs/operations.md)保存密钥和渠道状态。

```bash
demo=$(mktemp -d)
cp deploy/hub.channels.example.yaml "$demo/hub.yaml"
export REVMCP_SIGNING_SECRET="$(openssl rand -hex 32)"
export REVMCP_MCP_SIGNING_SECRET="$(openssl rand -hex 32)"
export REVMCP_ADMIN_TOKEN="$(openssl rand -hex 32)"
export REVMCP_ADMIN_TOKEN_SHA256="$(printf %s "$REVMCP_ADMIN_TOKEN" | sha256sum | cut -d ' ' -f 1)"
./bin/revmcp-hub serve --config "$demo/hub.yaml" --check-config
./bin/revmcp-hub serve --config "$demo/hub.yaml" &
hub_pid=$!
```

**2. 创建渠道。** 用桌面浏览器打开[本机管理台](http://127.0.0.1:8443/console/)，以「管理员」身份输入上一步的 `REVMCP_ADMIN_TOKEN` 原值。使用临时随机值时可在私有终端运行 `printf '%s\n' "$REVMCP_ADMIN_TOKEN"` 查看，切勿分享屏幕或终端记录。在「渠道与凭证」新建 `demo`，选择 `single` 预设并签发。在接入向导的「启动 Agent」页复制注册凭证。需要单独登录或接入客户端时，从「配置 MCP 客户端」页复制 MCP Bearer。

管理台与 Hub 共用监听端口。浏览器默认允许 HTTPS 或本机回环地址登录。需要在可信隔离网络中临时使用远程 HTTP 时，按[管理台访问说明](docs/operations.md#临时通过-http-访问)显式开启。

如偏好 CLI，可在同一终端执行以下等价命令。两种方式任选其一。

```bash
./bin/revmcp-hub token issue --config "$demo/hub.yaml" --name demo --profile single
```

**3. 另开终端启动 Agent。** 在同一目录执行，按提示粘贴 `enrollment_token`。目标名 `remote-99` 来自模板的 `single` 预设。

```bash
(
  read -rs -p 'enrollment_token: ' REVMCP_ENROLL_TOKEN || exit 1
  export REVMCP_ENROLL_TOKEN
  ./bin/revmcp-agent-linux-amd64 --hub ws://127.0.0.1:8443/agent/ws \
    --target-id remote-99 --mode readonly --allow-path '/var/log/*' --ttl 1h
)
```

**4. 从浏览器操作。** 在「在线主机」刷新并找到 `demo / remote-99`。点击「打开主机」，输入 `demo` 确认切换到渠道身份。页面会采集系统信息。可继续查看进程、筛选监听端口或按绝对路径读取获授权的日志。也可以退出后选择「渠道用户」，直接粘贴 MCP Bearer 登录。

**5. 可选，连接 MCP 客户端。** 选择 Streamable HTTP，地址填 `http://127.0.0.1:8443/mcp/remote-99`，请求头填 `Authorization: Bearer <mcp_bearer>`，将占位符替换为第二步的另一枚凭证。

> 请调用 `diagnose` 查看系统负载（`view=system`），再查看常驻内存占用最高的五个进程（`view=processes, limit=5`）。

试用结束后，在 Agent 终端按 Ctrl+C，在 Hub 终端执行 `kill "$hub_pid"`。关闭两个终端以清除当前 Shell 中的凭证。

需要用一个 MCP 客户端操作多个渠道时，以管理员身份打开「渠道与凭证 → 超管 MCP 密钥」，生成并复制密钥，连接聚合端点 `/mcp`。密钥长期有效，默认拥有所有渠道的最高 MCP 权限，仍受目标规则及各 Agent 模式与本地策略限制。详见[密钥管理与轮换](docs/operations.md#超管-mcp-密钥)。

[文件传输](docs/tools.md#单文件传输)支持最大 100 MB 的单文件。客户端需能访问 Hub 同源的 `/transfer/`。升级时同步更新 Hub、Agent、CLI 和[代理配置](deploy/nginx.example.conf)。只需查看日志时用 `read_file` 或 `grep_file`。

## 文档

| 想做什么 | 从这里开始 |
| --- | --- |
| 从浏览器管理或诊断 | [Web 管理台](docs/operations.md#web-管理台) · [单机开发测试](docs/tools.md#单机开发测试) · [兼容与升级](docs/operations.md#版本兼容与升级) |
| 接入内网主机 | [配置 HTTPS 和 WSS](docs/operations.md#配置网络) · [多机接入](docs/operations.md#启动与签发) · [轮换凭证](docs/operations.md#渠道凭证管理) |
| 排查故障 | [客户端配置](docs/tools.md#选择端点) · [工具与权限](docs/tools.md#工具清单) · [控制日志输出](docs/tools.md#控制诊断回包大小) · [文件传输](docs/tools.md#单文件传输) |
| 参与开发 | [项目范围](docs/prd.md) · [构建与发布](docs/development.md) · [验收记录](docs/implementation-plan.md) |
