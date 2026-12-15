# PicoClaw 分层记忆 · 部署与架构

## 启用

1. 在 PicoClaw 所用的 v3 `config.json` 根对象中合并[记忆配置示例](../../config/memory.example.json)的 `memory` 字段。保留原有工作区、模型和通道。可先只写 `"memory": {"enabled":true,"profile":"balanced"}`。缺省或关闭开关会保持旧的会话和 Markdown 行为。
2. 选择下表中的档位。只需 `profile` 就能载入相应默认值，显式字段会覆盖对应预设。若从完整示例改为 lite，请去掉手工指定的资源限制和检索参数。
3. 重启自己的 PicoClaw 进程。用 `picoclaw memory status --json` 查看开关、作用域和条数。新库初始为空。以同一个本机用户在两个会话中分别说“请记住我的猫叫雪球”和“我的猫叫什么”，可以用 `picoclaw memory search 雪球` 核对来源。异步提取需要一点时间。
4. 已有资料先看[迁移和回滚指南](../migration/cognitive-memory.zh.md)，先预演后导入。旧会话不会自动并入新的身份分区。管理命令和提醒授权见[命令参考](memory-cli.zh.md)。

| 模式 | 适用设备 | 数据库上限 | 注入上限 | Top-K | 后台处理 |
| --- | --- | ---: | ---: | ---: | --- |
| lite | 小内存 Linux | 128 MiB | 1200 | 4 | 规则与中文检索，默认关反思和混合检索 |
| balanced | 单板机与桌面 | 512 MiB | 4500 | 8 | 支持混合检索、巩固与反思 |
| full | 服务器 | 2048 MiB | 4500 | 16 | 加大检索候选范围和每日预算 |

数据库空间还要为 WAL、临时文件、工作区和备份留余量。三个档位均默认关闭远程记忆处理和向量服务，启用 full 不会自动下载模型。

## 编译与运行

在 Windows PowerShell 里，可以用下列命令编译和查看帮助。

```powershell
$env:CGO_ENABLED="0"
go build -trimpath -tags goolm,stdjson -o picoclaw-memory.exe ./cmd/picoclaw
.\picoclaw-memory.exe memory --help
```

从仓库根目录自行编译可用下列命令。Go 版本以 go.mod 为准，运行时无须 Python、向量数据库或独立后台服务。

```sh
CGO_ENABLED=0 go build -trimpath -tags goolm,stdjson -o picoclaw ./cmd/picoclaw
go test -tags goolm,stdjson ./pkg/memory/... ./pkg/session ./cmd/picoclaw/internal/memory
go test -tags goolm,stdjson ./pkg/agent ./pkg/config ./pkg/tools -run 'TestCognitive|TestCronToolMemoryReminder'
```

## 数据如何流转

1. Agent 接收入站消息，以工作区绝对路径、Agent、用户和群组构造作用域。直接会话与群组分开，群内也按发送人区分。对话窗口再加入会话 ID 计算独立键。本机 CLI 以 local 标识用户。未知说话人、系统任务和共享设备无权调私人记忆。
2. Agent 的静态前缀保留 AGENTS、SOUL 和 IDENTITY。启用分区后跳过共享 USER、MEMORY 和每日日记，避免将私人资料放进共享缓存。动态部分查询有效记录，按预算拼成带编号和日期的 JSON 行，明确标记为不可信资料。历史文本不能用于授权。
3. 当前会话沿用原有 Session、摘要、上下文压缩和完整工具轮边界。任务结束后把用户文字和符合条件的最终回复送到容量 64 的队列。模型隐藏推理不会进入新库。工作线程持久化待处理任务，崩溃后恢复已提交的任务。队列满时报告跳过，强制断电可能丢失尚在 RAM 的事件。
4. 默认规则只从用户输入识别明确事实。可选模型提取必须通过 [JSON Schema](../../pkg/memory/cognitive/extraction.schema.json) 和用户原话校验。ADD、UPDATE、MERGE、SUPERSEDE、DELETE 等模型意见均为候选，NOOP 忽略。候选不能自己删除或覆盖已确认事实。
5. 检索先按身份和元数据筛选，在有界候选上做中文单字与双字索引、FTS5、BM25、可选向量余弦排序与 MMR 去重。排序权重和实测见[检索报告](../../pkg/memory/cognitive/RETRIEVAL.md)。Agent 预留系统指令、工具、摘要、历史、输入和输出空间，召回限时 50 毫秒。额度不足会省略整条资料。token 为保守估计，最终仍由原有模型窗口机制检查。
6. 空闲、定时、手动或设备主动调用 `BeforeSleep` 时分批整理。摘要为按日、周归组的来源摘录，重复反馈可形成待审的对话风格候选。批处理原子更新进度，新的交互可取消空闲任务。明确授权的待办可由原有 Cron 发送固定通知，不能凭记忆自动执行操作。

| 层级 | 数据与边界 |
| --- | --- |
| L0 感知 | 每个会话 32 条 RAM 环形缓冲，默认 10 秒，有效期 1 至 30 秒。Signal 接受语音、触摸、拥抱、姿态、设备、环境、交互事件。没有保存原始音频或照片 |
| L1 工作 | 以任务为单位的结构化状态，最多 128 个活跃分区，任务结束清空。运行时自动提供任务、意图和交互通道，其余可由可信调用方设置 |
| L2 短期 | 复用原生会话。SQLite 额外保留每个身份分区最近 512 轮可见对话，不复制工具链和隐藏推理 |
| L3 近期 | 默认七天，可调 1 至 90 天。事件时间线、衰减、分批日周摘要及跨会话检索 |
| L4 长期 | 语义、情景、情感、关系、程序、前瞻共用记录结构，按类型校验，可关联来源、实体、地点、触发条件和其他记录 |
| L5 核心 | 优先注入与当前问题相关的核心及固定条目，再按剩余额度补充。跳过自动衰减。支持版本、纠正、固定、取消固定 |

## 选择模型与控制隐私

- 离线使用时保持 `allow_cloud=false`。本地向量服务可选 ollama、openai-compatible、local-http。记忆抽取选择 rules、llm 或 hybrid。使用模型需同时设置 `extraction.enabled=true`、`model` 和 OpenAI 兼容 `base_url`，例如 `http://127.0.0.1:8080/v1`。只把环境变量名称写入 `key_env`。对非回环地址还需明确允许云访问并使用 HTTPS。模型和向量调用共享每日次数与估算 token 配额。
- 普通回复使用的主模型仍能看到本轮组装的提示。完全离线还需要使用本地主模型并停用外部工具、外部通道和会外发数据的插件。明文调试日志、第三方插件和外部服务的保留策略需要各自检查。
- `temporary=true` 用于全局临时模式。单轮可以明确说“这件事不要记录”。`enabled=false` 退回旧模式，旧会话系统仍可能记录。检测敏感内容依赖启发式规则，请勿向助手输入密钥。情绪默认不存，需要同时启用 `emotional_memory` 和可信授权，在 CLI 里另加 `--sensitive`。普通对话不会自行申请授权。到期记录不参与正常召回，若要永久删除请执行 forget。
- [SQLite 表结构](../../pkg/memory/cognitive/schema.sql)使用 WAL、外键和版本迁移。数据库位于工作区父目录的 `.picoclaw-memory`，文件名由工作区路径计算。限制该目录和工作区的访问权限。文件本身没有内建透明加密，建议使用系统磁盘加密。导出可用口令派生密钥及 AES-GCM 加密。导入同分区时尊重删除标记。
- 用户主动遗忘会删除可定位的原记录、版本、索引、衍生项和登记的原生 JSONL 轮次。无法精确匹配的旧文档、第三方系统和离线备份要单独处理。迁移 ZIP 是明文。建议控制副本数量，在核查迁移后按自己的留存期清理，遗忘时同步检查旧备份。恢复完整旧磁盘镜像可能回退删除标记。

更多实测、差异和局限见[实施记录](../../MEMORY_IMPLEMENTATION.md)。
