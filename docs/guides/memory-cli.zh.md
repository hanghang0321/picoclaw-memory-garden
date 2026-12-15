# PicoClaw 记忆管理命令

在拥有工作区访问权限的本机终端操作。示例中的 `ID` 请换成 `list` 或 `add` 返回的记忆编号。迁移旧版资料请先读[迁移指南](../migration/cognitive-memory.zh.md)。

## 查看与检索

```sh
picoclaw memory status --json
picoclaw memory list --limit 20 --offset 0
picoclaw memory list --status candidate
picoclaw memory list --status all --type episodic --from 2026-01-01T00:00:00+08:00
picoclaw memory search "上次调试电路板" --limit 5 --min-score 0.25 --budget 700
picoclaw memory inspect ID
picoclaw memory versions ID
picoclaw memory history --session cli:default --limit 20
```

- `status` 报告记忆是否已为运行时启用、资源模式、数据库是否存在和当前范围可见的总条数。数据库不存在时，查询状态不会创建它。
- `list` 默认按事件时间从近到远列出有效记录。用 `--status all` 检查过期、已替代和待审核的记录。每页默认 100 条，最多 1000 条。
- `list` 和 `search` 都支持 `--type`、`--subject`、`--entity`、`--location`、`--related`、`--from`、`--to`、`--session`。时间使用含时区的 RFC3339 格式。`search` 取不超过 100 条，偏移不超过 256。配置的嵌入服务可能处理搜索词，离线环境可关闭 `memory.embedding.enabled`。
- `history` 回看记忆系统保留的最近 512 轮用户输入和可保存的最终回答，默认每页 20 条。旧 JSONL 的迁移候选在 `list --status candidate` 中查看。
- 所有命令均支持 `--json`。成功时标准输出为一行 JSON，失败时命令行进程向标准错误输出 JSON 错误，返回非零退出码。打印内容可能包含个人资料，请勿转发到公共日志。

## 选择隔离范围

默认使用 `--agent main --user local` 及该智能体的工作区。可用 `--workspace` 显式指定路径。命令会读取 `PICOCLAW_CONFIG` 或 PicoClaw 主目录下的配置，尊重 `PICOCLAW_AGENTS_DEFAULTS_WORKSPACE`。数据库位于工作区父目录的 `.picoclaw-memory` 中，文件名由工作区绝对路径计算。改用另一个工作区会选择另一个库。

```sh
picoclaw memory list --agent main --user telegram:default:123
picoclaw memory list --agent main --user telegram:default:123 --group room-42
```

私聊的 `--group` 留空。外部用户 ID 要与运行时的频道、账号和发送人完全一致。`--session` 限定来源会话，分区级命令会拒绝这个参数。`--sensitive` 只对本次授权生效。临时模式禁止持久化操作。管理命令不会启动自动提取线程，也不会修改网关开关。

CLI 使用本机文件权限授权。不要把未经认证的网络请求直接拼接成命令或允许远端自行指定身份。

## 添加、纠正与审核

```sh
picoclaw memory add "叫我小禾" --subject nickname
picoclaw memory add "先听我说完再建议" --type procedural --applicability "倾诉时"
picoclaw memory add "检查设备固件" --type prospective --due 2030-03-10T09:00:00+08:00
picoclaw memory plan ID postpone --due 2030-03-11T09:00:00+08:00
picoclaw memory plan ID complete
picoclaw memory plan ID cancel
picoclaw memory update ID "改叫我小满"
picoclaw memory undo ID
picoclaw memory approve ID
picoclaw memory reject ID
picoclaw memory pin ID
picoclaw memory unpin ID
picoclaw memory forget ID
picoclaw memory retry-erasures
```

- 可选类型有 `semantic`、`episodic`、`relational`、`procedural`、`prospective`、`recent`、`emotional`、`core`，默认 `semantic`。情感记忆另需开启配置并授权。`plan` 更新待办状态和时间，已有提醒会同步调整。
- 将 `add`、`update` 的内容或 `search` 的查询替换为单个 `-`，可从标准输入读取，避免在终端历史中保留正文。标记敏感条目要同时指定 `--private --sensitive`。请不要保存密码、令牌或 API 密钥。
- `undo` 在版本历史中增加一次恢复操作，只能撤销有历史版本的编辑。`approve` 启用待审核候选，`reject` 标为已拒绝并保留原始对话，使用 `list --status rejected` 复核。
- `forget` 永久删除并阻止相同来源恢复，无法用 `undo` 撤销。清理程序会按来源删除可精确定位的会话轮次，也会重试当前身份分区此前已授权、尚未完成的清理。若提示数据库已删除而会话清理仍在等待，请检查 `sessions` 目录和文件权限，再运行 `retry-erasures`。旧文件和离线备份的处理见[迁移指南](../migration/cognitive-memory.zh.md)。

## 给待办设置一次性提醒

只填写 `--due` 会保存待办，不会发消息。主动提醒需要管理员在网关的默认工作区明确提供 `--schedule`、`--channel` 和 `--to`。请先启用 `memory.enabled`、`memory.prospective_memory` 和 `tools.cron.enabled`，确保投递渠道已配置并能到达指定聊天。仅支持已确认的待办和未来的到期时间。自动提取、审核、迁移、导入以及撤销操作都不会新建通知授权。

**修改提醒前请停止网关，完成后在到期前手动启动。** 网关在启动时加载 `cron/jobs.json`，命令检测到网关 PID 文件会拒绝修改计划。请避免同时用其他进程编辑 Cron 文件。把示例里的 `CHAT_ID` 换成已授权的接收目标，按需要选择命令。

```sh
picoclaw memory add "检查设备固件" --type prospective --due 2030-03-10T09:00:00+08:00 --schedule --channel telegram --to CHAT_ID
picoclaw memory plan ID postpone --due 2030-03-11T09:00:00+08:00 --schedule --channel telegram --to CHAT_ID
picoclaw memory plan ID postpone --due 2030-03-12T09:00:00+08:00
picoclaw memory unschedule ID
```

同一身份的同一待办只保留一个提醒。第二条命令可给已有待办授权或修改目标，第三条只同步已授权的提醒时间。使用 `unschedule` 可撤销提醒并保留待办，`plan ID complete`、`plan ID cancel` 或 `forget ID` 会撤销该待办的提醒。到期后任务会移除，再次提醒需要重新授权。网关离线时错过的提醒不会自动补发，投递也不保证重试。

接收人只会看到“有一项待办到期，请在记忆列表中查看。”Cron 文件会保留时间、投递渠道、接收目标和不可直接识别的任务编号，请保护好该文件。待办内容不会写入计划、提交给模型或当作命令运行。SQLite 与 Cron 文件独立保存，若提示记忆已保存但提醒未同步，请在重新启动网关前使用返回的记忆编号重新授权或撤销。

## 整理、备份与排查

```sh
picoclaw memory consolidate
picoclaw memory reflect
picoclaw memory sleep
picoclaw memory doctor
picoclaw memory benchmark "近期项目" --n 100 --json
picoclaw memory export personal.pcmem --encrypted
picoclaw memory import personal.pcmem --encrypted
```

整理按批执行。结果含 `pending` 时可再次运行同一命令。`doctor` 检查所在数据库、外键和检索索引。`benchmark` 用当前授权范围的真实数据测试本地检索及排序，不调用模型、不更新召回计数。空库测量不能代表有数据时的性能。

加密命令需要预先由安全的本机环境提供 `PICOCLAW_MEMORY_PASSPHRASE`，也可以用 `--passphrase-env 变量名` 选择其他变量。传入变量名即可，不要把口令放在命令行。操作结束后清除临时变量。未指定 `--encrypted` 时生成明文 JSON Lines 文件。导出只创建新文件，不覆盖现有文件。默认不导出敏感记录，要包含这些记录需加 `--sensitive`，恢复时也要同样授权。

导入只接受相同工作区及身份分区的可信备份，保留较新的本地记录，并尊重本地删除标记。备份不会自动合并到其他用户或其他工作区。
