# revmcp

revmcp 是一个面向 Linux 运维的反向 MCP 网关。每台内网主机运行一个静态编译的 Go Agent，主动连接 Hub，**无需开放入站端口**。即使容器里没有 Shell、`ps` 或 `ss`，也能查看系统负载、进程和监听端口。

[下载发行版](https://github.com/wuxie0ne/revmcp/releases) · [在线文档](https://github.com/wuxie0ne/revmcp/tree/main/docs) · [架构设计](docs/design.md) · [MIT](LICENSE)

<picture>
  <source media="(max-width: 680px)" srcset="docs/assets/architecture-mobile.svg">
  <img src="docs/assets/architecture.svg" alt="MCP 客户端通过 HTTPS 访问 /mcp，内网 Agent 通过 WSS 主动连接 /agent/ws。Nginx 在 443 端口接入，转发到本机 127.0.0.1:8443 上的 Hub。">
</picture>

箭头表示谁发起连接。Hub 通过已有隧道发送诊断请求。本机试用可跳过 [Nginx 反代](deploy/nginx.example.conf)。

## 本机试用

以下示例在 **Linux amd64** 上用 Bash 启动一个只读目标。任选一种准备方式。

- **源码** · 安装 mise，按[构建指南](docs/development.md#构建与验证)在仓库根目录运行 `make build`。
- **发行包** · 将 Hub 和 Agent 的可执行文件放入 `bin/`，将 Hub 包中的 `deploy/` 放在与 `bin/` 同级的目录。

**1. 启动 Hub。** 本次试用使用临时目录和随机密钥。长期部署请按[部署指南](docs/operations.md)保存密钥和渠道状态。

```bash
demo=$(mktemp -d)
cp deploy/hub.channels.example.yaml "$demo/hub.yaml"
export REVMCP_SIGNING_SECRET="$(openssl rand -hex 32)"
export REVMCP_MCP_SIGNING_SECRET="$(openssl rand -hex 32)"
export REVMCP_ADMIN_TOKEN="$(openssl rand -hex 32)"
export REVMCP_ADMIN_TOKEN_SHA256="$(printf %s "$REVMCP_ADMIN_TOKEN" | sha256sum | cut -d ' ' -f 1)"
./bin/revmcp-hub serve --config "$demo/hub.yaml" &
hub_pid=$!
```

**2. 在同一终端签发凭证。** 等 Hub 启动后执行。输出包含两枚凭证，请勿分享终端截图。

```bash
./bin/revmcp-hub token issue --config "$demo/hub.yaml" --name demo --profile single
```

**3. 另开终端启动 Agent。** 在同一目录执行，按提示粘贴 `enrollment_token`。目标名 `remote-99` 来自模板的 `single` 预设。

```bash
read -rs -p 'enrollment_token: ' REVMCP_ENROLL_TOKEN
export REVMCP_ENROLL_TOKEN
./bin/revmcp-agent-linux-amd64 --hub ws://127.0.0.1:8443/agent/ws \
  --target-id remote-99 --mode readonly --allow-path '/var/log/*' --ttl 1h
```

**4. 连接 MCP 客户端。** 选择 Streamable HTTP，地址填 `http://127.0.0.1:8443/mcp/remote-99`，请求头填 `Authorization: Bearer <mcp_bearer>`，将占位符替换为第二步的另一枚凭证。

> 请调用 get_system_info 查看系统负载，再用 list_processes 列出常驻内存占用最高的五个进程。

试用结束后，在 Agent 终端按 Ctrl+C，在 Hub 终端执行 `kill "$hub_pid"`。关闭两个终端以清除当前 Shell 中的凭证。

## 文档

| 想做什么 | 从这里开始 |
| --- | --- |
| 接入内网主机 | [配置 HTTPS 和 WSS](docs/operations.md#配置网络) · [多机接入](docs/operations.md#启动与签发) · [轮换凭证](docs/operations.md#渠道凭证管理) |
| 排查故障 | [客户端配置](docs/tools.md#选择端点) · [工具与权限](docs/tools.md#工具清单) · [控制日志输出](docs/tools.md#控制诊断回包大小) · [文件传输](docs/tools.md#单文件传输) |
| 参与开发 | [项目范围](docs/prd.md) · [构建与发布](docs/development.md) · [验收记录](docs/implementation-plan.md) |
