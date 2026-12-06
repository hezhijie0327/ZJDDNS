# ZJDDNS

[![Version](https://img.shields.io/badge/Version-2.0.1-informational)](https://github.com/hezhijie0327/ZJDDNS/releases)
[![License](https://img.shields.io/badge/License-Apache%202.0--Commons%20Clause-blue)](LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go)](https://go.dev/)

轻量级、零第三方依赖的 DDNS 更新工具：WAN IP 变化时自动更新 DNS 记录。Go 1.27，纯标准库（`CGO_ENABLED=0`），DNS 查询报文为手写实现。工程契约与架构见 [AGENTS.md](AGENTS.md)。

## 特性

- **多记录类型**：`A`（IPv4）、`AAAA`（IPv6）、`A_AAAA`（双栈同时更新）
- **自动 WAN IP 检测**：DNS 查询优先（`whoami.cloudflare` CHAOS TXT，按地址族强制 1.1.1.1 / 2606:4700:4700::1111），失败自动回退 Cloudflare trace 端点；IP 来源（DNS / HTTP / 静态配置）随状态变更日志展示
- **双操作模式**：`upsert`（缺失则创建、内容变化才更新）与 `delete`，可在一份配置中混用
- **Provider 机制**：每个配置段一个独立实例——同一提供商可配多个域名、多个提供商可并存（顺序执行）；新提供商以插件包接入（`providers/`）
- **静态 IP**：`auto` 自动检测、单一静态 IP、`ipv4,ipv6` 双栈分别指定
- **分级日志**：`error` / `warn` / `info` / `debug` + 组件过滤（如 `debug:CLOUDFLARE,IPDETECT`）；默认 `info`，记录无变化时静默
- **零第三方依赖**：仅 Go 标准库；提供多架构 Docker 镜像（linux/amd64、linux/arm64）

## 快速开始

### 使用 Docker

```bash
# 运行容器（默认读取工作目录下的 config.json）
docker run -v $(pwd)/config.json:/config.json hezhijie0327/zjddns:latest

# 指定配置文件路径
docker run -v $(pwd)/myconfig.json:/myconfig.json hezhijie0327/zjddns:latest -config myconfig.json
```

### 使用二进制

```bash
go build -o zjddns ./cmd/zjddns

./zjddns                                 # 默认读取当前目录的 config.json
./zjddns -config /path/to/config.json    # 指定配置文件
./zjddns -generate-config > config.json  # 生成示例配置
```

## 配置

`-generate-config` 的产物即完整示例（与仓库内的 config.example.json 同源）；一份最小配置：

```json
{
  "ip": "auto",
  "update_interval": 300,
  "log_level": "info",
  "cloudflare": [
    {
      "api_token": "your-cloudflare-api-token",
      "zone_name": "example.com",
      "record_name": "ddns.example.com",
      "mode": "upsert",
      "type": "A_AAAA",
      "ttl": 1,
      "proxy_status": false
    }
  ]
}
```

### 公用配置选项（顶层）

| 字段               | 类型   | 必填 | 说明                                                                       |
| ------------------ | ------ | ---- | -------------------------------------------------------------------------- |
| `ip`               | string | 否   | `auto`（自动检测）、静态 IP 或 `ipv4,ipv6` 双栈分别指定（默认：`auto`）    |
| `update_interval`  | int    | 否   | 更新间隔秒数（默认：`300`；`0` 表示只运行一次）                            |
| `log_level`        | string | 否   | 日志级别，支持组件过滤（默认：`info`，见[日志](#日志)）                     |

### Cloudflare 提供商

配置段为 `"cloudflare": [...]` 数组，每段独立更新一个域名记录；同一提供商可配置多段，不同提供商的段也可并存。必填字段：`api_token`、`zone_name`、`record_name`；可选字段 `mode`、`type`、`ttl`、`proxy_status` 的取值与有效 TTL 清单、使用示例、API Token 权限申请见 [docs/providers/cloudflare.md](docs/providers/cloudflare.md)。

### 记录类型

| 类型     | 说明                      |
| -------- | ------------------------- |
| `A`      | IPv4 地址记录             |
| `AAAA`   | IPv6 地址记录             |
| `A_AAAA` | 同时更新 A 和 AAAA 记录   |

### 操作模式

| 模式      | 行为                                         |
| --------- | -------------------------------------------- |
| `upsert`  | 记录不存在则创建，内容变化才更新（默认）     |
| `delete`  | 删除 DNS 记录                                |

### IP 配置

| 取值                            | 说明                                  |
| ------------------------------- | ------------------------------------- |
| `auto`                          | 自动检测 WAN IP（推荐）               |
| `"192.0.2.10"`                  | 指定单一静态 IP                       |
| `"192.0.2.10,2001:db8::10"`     | 双栈分别指定 IPv4 与 IPv6             |

### 日志

`log_level` 支持 `level` 或 `level:COMP1,COMP2` 组件过滤两种形式（如 `debug:CLOUDFLARE,IPDETECT`）。组件过滤只作用于 Info/Debug，Error/Warn 始终输出，操作失败不会被过滤吞掉。记录的创建、更新、删除记为 Info（含记录名与 IP 来源）；无变化时默认级别完全静默。

## 用法

### 命令行参数

| 参数               | 说明                       | 默认值        |
| ------------------ | -------------------------- | ------------- |
| `-config`          | 指定配置文件路径           | `config.json` |
| `-generate-config` | 生成示例配置到标准输出     | -             |
| `-version`         | 显示版本信息               | -             |
| `-h` / `-help`     | 显示帮助信息               | -             |

### 运行行为

- `update_interval` 大于 0 时启动即运行一次，随后按周期调度
- `update_interval` 为 0 时运行一次后退出
- 配置加载/校验或 Provider 初始化失败时以非零退出码退出，便于容器与服务管理器检测

## 构建与测试

```bash
go build -o zjddns ./cmd/zjddns                                       # 构建
go test ./...                                                         # 全量测试
go fix ./... && golangci-lint fmt && golangci-lint run                # Lint（提交前零警告门槛）

# 带版本信息构建
go build \
  -ldflags="-X main.CommitHash=$(git rev-parse --short HEAD) \
            -X main.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%S)" \
  -o zjddns ./cmd/zjddns
```

开发辅助脚本：

```bash
sh scripts/install-hook.sh        # 安装 pre-commit hook（提交前自动格式化 + lint，Linux / macOS）
pwsh scripts/install-hook.ps1     # Windows
sh scripts/bump-version.sh patch  # 版本号 bump（patch/minor/major，语义见 AGENTS.md）
```

## 文档

| 文档                                                                  | 内容                                                |
| --------------------------------------------------------------------- | --------------------------------------------------- |
| [AGENTS.md](AGENTS.md)                                                | 工程契约与架构总览（agent-facing）                  |
| [AUDIT.md](AUDIT.md)                                                  | 质量审计 playbook                                   |
| [docs/providers/cloudflare.md](docs/providers/cloudflare.md)          | Cloudflare 提供商：字段、TTL、示例、API 凭证        |

## License

[Apache License 2.0 with Commons Clause v1.0](LICENSE)
