# 从 PicoClaw 旧文件迁移到分层记忆

本流程在受信任的工作区中执行。迁移不会改写、重命名或删除旧笔记和会话，也不会改动角色设定文件。它只把符合条件的内容导入为待审核候选。

## 1. 选定身份并预演

建议在网关空闲或已停止时操作，避免会话文件在备份期间变化。先确认当前工作区路径、智能体和用户身份，后续操作都使用同一组参数。

```sh
picoclaw memory status --json
picoclaw memory migrate --dry-run --json
picoclaw memory migrate --session cli:default --dry-run --json
```

预演只读取源文件，不写备份、数据库或配置。它不访问目标库，因此 `candidates` 包含可能已迁移或已遗忘的来源。正式迁移会再查目标库。使用 `--session` 只处理指定会话，排除 Markdown。

| 源文件 | 导入策略 |
| --- | --- |
| 根目录及 `memory/` 的 `USER.md`、`MEMORY.md` | 仅本机用户私聊，按非标题文本行生成语义候选 |
| `memory/YYYYMM/YYYYMMDD.md`、`memory/YYYY-MM-DD.md` 等日期笔记 | 按日期生成情景候选 |
| `sessions/*.json` | 解析旧版快照的用户消息和摘要 |
| `sessions/*.meta.json` 与同名 `.jsonl` | 使用元数据中的会话键、作用域和 `skip` 偏移，只读取仍可见的用户消息。摘要单独标记为推断 |
| `SOUL.md`、`IDENTITY.md`、`AGENTS.md`、`*.migrated` | 保留原文件，不导入 |

有 JSONL 或元数据时不会再导入同名旧快照。带 `pending_erase` 标记的会话、助手消息、工具消息、系统消息及检测出的凭据、情绪自述、拒绝记录的内容和可疑指令都会跳过。用户消息优先使用自身的 `created_at`，时间缺失时使用会话更新时间或迁移时间，具体事件日期请人工核对。

只有本机 `cli:` 会话能在缺少结构化身份时归入 `local`。其他渠道需有明确匹配的智能体、账号、频道、发送人和聊天类型，群组或频道还须匹配 `--group`。裸 JSONL、只有聊天 ID 的共享历史和无法确认归属的会话会跳过。不要为绕过校验而伪造元数据。身份不明时请核对原文后用 `memory add` 手工录入。

## 2. 备份、迁移和审核

```sh
picoclaw memory migrate --json
picoclaw memory list --status candidate
picoclaw memory inspect ID
picoclaw memory update ID "经本人确认的内容"
picoclaw memory approve ID
picoclaw memory reject ID
picoclaw memory doctor
```

`approve` 和 `reject` 二选一。未经确认的笔记、摘要和用户原话不会进入正常召回。命令返回的统计字段如下。

| 字段 | 含义 |
| --- | --- |
| `files`、`candidates` | 有候选的来源文件数、拟处理的来源记录数 |
| `imported` | 本次提交的来源记录数。同类同内容可以合并成一个条目 |
| `known_or_deleted` | 重复、已处理或带删除标记的来源数 |
| `ignored`、`unowned_sessions` | 筛除的记录、归属不明或不属于当前范围的会话数 |
| `backup` | 本次源文件 ZIP 路径。没有新候选时不另建备份 |

源文件按原始字节备份在工作区父目录下的 `.picoclaw-memory/legacy-*.zip`。迁移会复核文件摘要并同步写入备份，再用一个 SQLite 事务导入。遇到损坏的输入、越界、文件变动或写入错误时，中止或整体回滚。源文件保持原状。排除原因后可重复运行，已处理的稳定来源不会再次创建记录。导入限制为每个源文件 32 MiB、每条 JSONL 记录 10 MiB、每批 5 万条或正文共 32 MiB。大型库请按独立会话分批处理，超大单文件先在隔离副本中核对和拆分。

ZIP 用于恢复原始文件，不能直接传给 `memory import`。需要查验时先解压到隔离的空目录，不覆盖正在使用的工作区。正常恢复数据库请使用[记忆导入导出命令](../guides/memory-cli.zh.md)。

## 3. 保留与隐私

源文件 ZIP 是明文原样备份，会包含同一源文件中跳过的行、工具输出和其他敏感材料。请将工作区父目录放在仅本人可访问的加密磁盘中，尤其在 Windows 上须核对目录访问权限。不要把备份放在智能体可读的目录或上传到公共空间。

`reject` 只把候选标为已拒绝，原始对话仍会保留，重复迁移时会跳过该来源。`forget` 删除记忆并写入来源删除标记。这两条命令都不会改写旧 Markdown、旧快照、迁移前的历史会话或已导出到库外的副本。恢复旧资料时请保留同一分区最新的删除标记。迁移前的原文和离线副本如涉及彻底遗忘，需要所有者单独处理。不要仅依赖文件备份重建一个没有删除标记的空库。

```sh
picoclaw memory prune-backups --days 30
picoclaw memory prune-backups --days 30 --apply
```

建议核对迁移结果后仅保留最近 30 天的迁移备份。第一条命令仅统计，第二条才会永久删除当前工作区与身份分区超过指定天数的受管 ZIP。没有后台自动清理。用户自行导出的文件和外部备份须另行维护。
