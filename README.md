# AgentDock

AgentDock 是一个跨平台、单二进制的 MCP 协作看板。它把多个 agent 的工作区占用、心跳、交接消息和过期清理放进一个很小的 JSON 文件，帮助 agent 在修改同一个项目之前先登记，减少互相覆盖。

名字取自“agent 码头”：每个 agent 把正在处理的区域停靠在码头上，其他 agent 能快速看到谁在改什么、何时释放，以及该把消息交给谁。

## 特性

- Go 标准库实现，Windows、macOS、Linux 都能编译成单文件。
- MCP stdio 传输，不需要端口、数据库或常驻后台服务。
- 文件锁加临时文件替换，多个 MCP 进程同时写同一个看板时不会互相覆盖。
- 区域使用路径前缀判断冲突：`internal/api` 会和 `internal/api/users` 冲突，但不会和 `internal/api2` 冲突。
- 一个 agent 保留一条占用记录；重复 claim 会更新原记录。
- 占用默认 48 小时有效，`board_heartbeat` 会续期；agent 异常退出后不会永久堵住区域。
- 消息默认保存 48 小时，每次读取或写入都会自动删除过期消息，也可以调用 `board_prune` 立即清理。
- 工具返回紧凑 JSON，并支持按区域过滤，尽量减少 agent 的上下文 token。

## 预编译安装

支持 Linux、macOS（Intel 与 Apple Silicon）和 Windows（x64 与 ARM64）。发布包是单个静态二进制，不需要 Go 或 Node.js。

macOS / Linux：

```sh
curl -fsSL https://raw.githubusercontent.com/xmyhhh/AgentDock/main/install.sh | sh
```

Windows PowerShell：

```powershell
powershell -ExecutionPolicy Bypass -c "irm https://raw.githubusercontent.com/xmyhhh/AgentDock/main/install.ps1 | iex"
```

脚本会下载对应平台的发布包、校验 `SHA256SUMS`、安装到 `~/.local/bin`（Windows 为 `%LOCALAPPDATA%\AgentDock`）并加入 PATH。macOS 上会自动清除隔离标记。也可以从 [Releases](https://github.com/xmyhhh/AgentDock/releases) 直接下载：

| 平台 | 文件 |
| --- | --- |
| Linux x64 / ARM64 | `agentdock_linux_amd64`、`agentdock_linux_arm64` |
| macOS Intel / Apple Silicon | `agentdock_darwin_amd64`、`agentdock_darwin_arm64` |
| Windows x64 / ARM64 | `agentdock_windows_amd64.exe`、`agentdock_windows_arm64.exe` |

手动下载 macOS 版本后如果被 Gatekeeper 拦截，执行：

```sh
chmod +x agentdock_darwin_arm64
xattr -d com.apple.quarantine agentdock_darwin_arm64
```

本地重新构建全部平台：

```sh
./scripts/build-release.sh
```

```powershell
.\scripts\build-release.ps1
```

## 从源码构建

```sh
go test ./...
go build -trimpath -ldflags "-s -w" -o agentdock ./cmd/agentdock
```

Windows PowerShell：

```powershell
go test ./...
go build -trimpath -ldflags "-s -w" -o agentdock.exe .\cmd\agentdock
```

默认看板位置是当前项目的 `.agents/board.json`。也可以使用 `AGENTDOCK_ROOT`、`AGENTDOCK_FILE` 或启动参数指定位置：

```sh
agentdock --root /work/my-project
agentdock --file /work/my-project/.agents/board.json
```

AgentDock 直接复用项目现有的 `.agents/board.json` 和 `.agents/board.lock`。旧记录首次被读取时会自动获得 48 小时租约；没有过期字段的条目也会在加载时补上。

## MCP 配置

任何支持 MCP stdio server 的客户端都可以使用下面的配置。Windows 路径需要写成 JSON 的双反斜杠。

OpenCode V1（`opencode.json`，`mcp` 下直接放服务器名）：

```json
{
  "mcp": {
    "agentdock": {
      "type": "local",
      "command": ["F:\\tools\\agentdock.exe"],
      "enabled": true
    }
  }
}
```

OpenCode V2（`opencode.jsonc`，服务器放在 `mcp.servers` 下）：

```jsonc
{
  "mcp": {
    "servers": {
      "agentdock": {
        "type": "local",
        "command": ["F:/tools/agentdock.exe"],
        "environment": {
          "AGENTDOCK_AGENT": "{env:OPENCODE_SESSION_ID}"
        }
      }
    }
  }
}
```

本地 MCP 的工作目录默认是当前项目，所以不传 `--root` 或 `--file` 时，每个项目会使用自己的 `.agents/board.json`。OpenCode 会在工具调用中通过 `_meta["ai.opencode/sessionID"]` 传入会话 ID，AgentDock 优先用它作为 agent 身份；其他客户端可以用 `AGENTDOCK_AGENT` 环境变量或在每次调用时传 `agent`。

多个 agent 应遵循这段最小流程：

1. `board_status` 或 `board_check` 查看目标区域。
2. 开始编辑前调用 `board_claim`。
3. 长任务期间调用 `board_heartbeat`。
4. 完成后调用 `board_message` 发送交接信息，再调用 `board_release`。
5. 用 `board_inbox` 读取发给自己的消息。

如果两个 agent 的 `agent` 值相同，它们会被当成同一个 agent，后一次 claim 会覆盖前一次。请确保每个并行会话有不同的身份。

## MCP 工具

| 工具 | 用途 |
| --- | --- |
| `board_claim` | 登记区域；重叠时返回冲突 agent 和任务 |
| `board_check` | 只检查区域是否可用 |
| `board_status` | 查看当前占用，可按区域过滤 |
| `board_release` | 释放自己的占用 |
| `board_heartbeat` | 续期 48 小时租约 |
| `board_message` | 发送直接、广播或按区域关联的短消息 |
| `board_inbox` | 查看最近消息，最多返回 50 条 |
| `board_prune` | 立即清理过期记录 |

## 数据文件

状态文件是可读 JSON，包含 `entries` 和 `messages`。AgentDock 只在持有同目录锁文件时读取或写入；写入先落到同目录临时文件，再替换目标文件。消息和占用都会带 `expiresAt`，所以不需要额外的清理进程。
