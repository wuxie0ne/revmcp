# 构建与发布

[返回首页](../README.md) · [协作约定](../AGENTS.md) · [验收记录](implementation-plan.md)

## 构建与验证

在仓库根目录使用 mise。根工作区和 Hub 使用 Go 1.25，Agent 与 proto 在各自模块下使用 Go 1.23。Makefile 会切换目录并通过 mise 调用对应工具链。Web 使用根目录锁定的 Node.js 24 和 `web/package-lock.json`，首次构建或锁文件变化时自动执行 `npm ci --ignore-scripts`。部署已编译的 Hub 无需 Node.js。

```bash
mise trust
mise install
(cd agent && mise install)

make build
make verify-static
```

`make build` 在 `bin/` 下生成 Linux amd64 和 arm64 两套程序，文件名为 `revmcp-hub-linux-<架构>` 和 `revmcp-agent-linux-<架构>`。原有的 `bin/revmcp-hub` 仍指向同一份 amd64 构建，供已有部署脚本使用。`make verify-static` 用 binutils 的 `readelf` 检查两种架构的 Agent 均无动态加载器和动态段，打印各自大小。该检查不执行跨架构二进制。

在 Linux 上只需本机架构时，执行 `make build-native`。例如在 arm64 上使用 `./bin/revmcp-hub-linux-arm64 serve --config ./config.yaml --check-config`，确认目标程序能解析配置并核对[管理台访问端口](operations.md#启动前检查)。

Linux amd64 和 arm64 都可以执行以下命令。`make test` 与 `make test-e2e` 自动构建本机架构的静态 Agent，可通过 `REVMCP_AGENT_BIN` 指定其他待测二进制。单独运行 Hub 模块下的 Go 命令前先运行 `make web` 生成嵌入资源。直接运行 `make build-agent-linux-amd64` 或 `make build-agent-linux-arm64` 不需要前端依赖。

```bash
# 运行全量单元测试（-race）、真实二进制 E2E 测试、静态检查与 Lint
make test
make test-e2e
make vet
make lint

# 浏览器测试使用本机架构 Hub 和 Agent、随机回环端口、临时凭证及状态
make web
(cd web && mise exec -- node node_modules/playwright-core/cli.js install --only-shell chromium)
make test-web

# （可选）使用 Docker 验证 Alpine 与 CentOS 7 容器兼容性
docker build -f deploy/Dockerfile.compat-test --target alpine-check .
docker build -f deploy/Dockerfile.compat-test --target centos7-check .
```

`make test-web` 在 1440 × 900 和 1024 × 768 两种桌面窗口中测试默认回环登录和显式开启的 HTTP 登录。设置 `WEB_SCREENSHOTS` 为绝对目录可保存测试截图。测试使用 Bash 核对接入向导生成的命令参数。预览中文界面需安装中文字体。

[日常 CI](../.github/workflows/ci.yml) 在 PR 和 main 更新时运行构建、检查、真实二进制及 Chromium 测试。可设置 `CHROMIUM_PATH` 复用本机可执行文件。前端源码位于 `web/src/`，类型检查和生产打包使用 `make web`，产物位于 `hub/internal/console/dist/`，由构建生成，不提交。格式检查使用 `(cd web && mise exec -- node node_modules/prettier/bin/prettier.cjs --check src tests)`。

修改南向协议请遵守[版本协商规则](design.md#hub-与-agent-版本协商)，更新两端、能力门控、版本矩阵测试和升级指引。

## 版本发布

[Release 工作流](../.github/workflows/release.yml)收到 `vMAJOR.MINOR.PATCH` 标签后，使用仓库固定的 mise 工具链运行测试、真实 Agent 端到端测试、静态检查及静态链接检查，通过后构建并发布 GitHub Release。手动运行时留空 `release_tag` 即可预演同一套检查和打包流程，产物从该次 Actions 运行下载。

每次正式发布提供四个 `.tar.gz` 归档和 `SHA256SUMS`。版本在 `docs/releases/<版本>.md` 提供正文时，工作流会用它发布变动说明和升级步骤。

| 归档 | 平台 | 内容 |
| --- | --- | --- |
| `revmcp-hub-<版本>-linux-amd64.tar.gz` | Linux amd64 | Hub（含 Web 管理台）、操作和设计文档、渠道配置模板、Nginx 反代示例 |
| `revmcp-hub-<版本>-linux-arm64.tar.gz` | Linux arm64 | 同上，两个架构的 Hub 包内可执行文件都叫 `revmcp-hub` |
| `revmcp-agent-<版本>-linux-amd64.tar.gz` | Linux amd64 | 静态 Agent |
| `revmcp-agent-<版本>-linux-arm64.tar.gz` | Linux arm64 | 静态 Agent |

每个归档都附带 README、[部署架构图](assets/architecture.svg)及其[窄屏版](assets/architecture-mobile.svg)、项目的 [MIT 许可证](../LICENSE)和第三方依赖的许可文件。包内 README 指向未随包提供的文档时，会链接到对应版本的源码。将四个归档和校验文件下载到同一目录后运行 `sha256sum -c SHA256SUMS`。

下文以示例版本 `v0.3.0` 演示，操作前替换为实际版本。本地预打包使用 `make release VERSION=v0.3.0`，文件生成在 `bin/release/v0.3.0/`。正式发布前，先把发布工作流和版本变更提交并推送到 `main`。在 GitHub Actions 手动运行 **Release**，检查通过后给已验证的提交打标签并推送：

```bash
git tag -a v0.3.0 -m "revmcp v0.3.0"
git push origin refs/tags/v0.3.0
```

如果标签已推送而发布尚未成功，可在默认分支手动运行 **Release**，把现有标签填入 `release_tag`。工作流会使用默认分支的发布定义重新构建该标签指向的提交，发布前再次校验远端标签指向。
