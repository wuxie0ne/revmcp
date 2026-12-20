# 构建与发布

[返回首页](../README.md) · [协作约定](../AGENTS.md) · [验收记录](implementation-plan.md)

## 构建与验证

在仓库根目录使用 mise。根工作区和 Hub 使用 Go 1.25，Agent 与 proto 在各自模块下使用 Go 1.23。Makefile 会切换目录并通过 mise 调用对应工具链。

```bash
mise trust
mise install
(cd agent && mise install)

make build
make verify-static
```

`bin/` 下生成 Linux amd64 的 Hub 和 Linux amd64、arm64 的 Agent。`make verify-static` 检查 amd64 Agent 的链接方式并显示大小。

以下测试命令适用于 Linux amd64。在 Linux arm64 上，构建后将前两行测试命令换成 `REVMCP_AGENT_BIN="$PWD/bin/revmcp-agent-linux-arm64" make test`，让端到端测试启动本机架构的 Agent。`make test-e2e` 固定使用 amd64 二进制。

```bash
# 运行全量单元测试（-race）、真实二进制 E2E 测试、静态检查与 Lint
make test
make test-e2e
make vet
make lint

# （可选）使用 Docker 验证 Alpine 与 CentOS 7 容器兼容性
docker build -f deploy/Dockerfile.compat-test --target alpine-check .
docker build -f deploy/Dockerfile.compat-test --target centos7-check .
```

## 版本发布

[Release 工作流](../.github/workflows/release.yml)收到 `vMAJOR.MINOR.PATCH` 标签后，使用仓库固定的 mise 工具链运行测试、真实 Agent 端到端测试、静态检查及静态链接检查，通过后构建并发布 GitHub Release。手动运行时留空 `release_tag` 即可预演同一套检查和打包流程，产物从该次 Actions 运行下载。

每次正式发布提供三个 `.tar.gz` 归档和 `SHA256SUMS`。版本在 `docs/releases/<版本>.md` 提供正文时，工作流会用它发布变动说明和升级步骤。

| 归档 | 平台 | 内容 |
| --- | --- | --- |
| `revmcp-hub-<版本>-linux-amd64.tar.gz` | Linux amd64 | Hub、渠道配置模板、Nginx 反代示例 |
| `revmcp-agent-<版本>-linux-amd64.tar.gz` | Linux amd64 | 静态 Agent |
| `revmcp-agent-<版本>-linux-arm64.tar.gz` | Linux arm64 | 静态 Agent |

每个归档都附带 README、[部署架构图](assets/architecture.svg)及其[窄屏版](assets/architecture-mobile.svg)、项目的 [MIT 许可证](../LICENSE)和第三方依赖的许可文件。将三个归档和校验文件下载到同一目录后运行 `sha256sum -c SHA256SUMS`。

下文以示例版本 `v0.3.0` 演示，操作前替换为实际版本。本地预打包使用 `make release VERSION=v0.3.0`，文件生成在 `bin/release/v0.3.0/`。正式发布前，先把发布工作流和版本变更提交并推送到 `main`。在 GitHub Actions 手动运行 **Release**，检查通过后给已验证的提交打标签并推送：

```bash
git tag -a v0.3.0 -m "revmcp v0.3.0"
git push origin refs/tags/v0.3.0
```

如果标签已推送而发布尚未成功，可在默认分支手动运行 **Release**，把现有标签填入 `release_tag`。工作流会使用默认分支的发布定义重新构建该标签指向的提交，发布前再次校验远端标签指向。
