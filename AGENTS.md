# AgentDock 协作约定

AgentDock 的目的就是让多个 agent 协作时不互相覆盖。进入代码修改前，先调用 MCP 工具 `board_status` 或 `board_check`，再用 `board_claim` 登记要修改的项目路径。

- claim 被占用时不要强行覆盖；读取冲突记录，改做未占用的子路径，或用 `board_message` 联系持有者。
- 长任务每隔一段时间调用 `board_heartbeat`，否则 48 小时后租约会自动失效。
- 完成后先用 `board_message` 发送必要的交接信息，再调用 `board_release`。
- 消息只保留 48 小时；需要长期保留的内容写入项目文档或代码注释。
- `area` 使用项目内相对路径，例如 `internal/board`、`cmd/agentdock`。父路径和子路径会互相冲突。
