# PicoClaw 分层记忆实施记录

## 2026-12-15 · 审计和设计

项目的对话入口为 pkg/agent/agent_message.go，入站的 SenderID、ChatType、Channel 等字段来自 pkg/bus。路由分配 SessionScope 后由 runAgentLoop 创建 turnState。Pipeline.SetupTurn 调用 ContextManager.Assemble 和 BuildMessagesFromPrompt，预算溢出时可重建消息，Finalize 为最终回复写入 SessionStore。工具通过 ToolRegistry 传入 provider。默认上下文管理器在会话阈值触发后异步压缩，已有 parseTurnBoundaries 避免截断工具轮。自定义上下文管理器与 seahorse 可独立启用。

pkg/memory.Store 是原有 JSONL 会话存储抽象，pkg/agent.MemoryStore 读取 workspace 下 MEMORY.md 和最近三天日记。静态提示缓存会拼接 USER.md 和工作区记忆。选择启用新系统时必须隔开共享缓存中的用户私有部分，按可信入站身份检索，不能将模型提供的身份字段用于授权。原配置缺省时沿用旧行为。

计划使用已有 modernc.org/sqlite、Go 原生处理和有界工作队列。L0/L1 只驻留内存，L2 复用会话管理和工具边界，L3–L5 进入带作用域和来源的数据库。工具、CLI、召回和后台整理共用同一个 Manager。模型输出属于候选数据。凭据和用户明确禁止记录的内容不进入提取队列。外部嵌入和抽取默认关闭。

### 基线

Windows 上 go test -tags goolm,stdjson 的 pkg/memory 与 pkg/session 通过。原有 pkg/config 的 TestSecurityPath 和 TestSaveAndLoadSecurityConfig 在本机失败。

## 分支说明

开源版以 [sipeed/picoclaw 的 bbf6893](https://github.com/sipeed/picoclaw/commit/bbf6893ca7afad27f1d00a0f5a45982a549c6ed6) 为基础，保留上游 MIT 许可。仓库只发布源码。下列全范围测试与跨平台数据来自分层记忆开发版本。独立源码包重新运行了记忆层、会话、CLI 和智能体集成的定向回归。示例凭据已清空，OAuth 客户端配置由运行环境提供。

## 已实施的变更与验证范围

| 阶段 | 源码与行为 | 验证 |
| --- | --- | --- |
| 1 审计 | 追踪入站、会话、预算、工具、调用与压缩，选用已有 Go SQLite 驱动 | 记录了 Windows 配置测试基线 |
| 2 存储 | 新增 pkg/memory/cognitive，作用域、WAL、版本 2、事务、容量限制、索引、来源和删除标记 | 存储迁移、并发、WAL 异常退出、加密备份、完整性检查 |
| 3 层级 | RAM 环形缓冲与任务状态，复用 Session，增加可见轮次窗口、近期、长期、核心类型 | 过期、工作状态释放、历史上限、重启、跨会话、分区 |
| 4 提取检索 | 异步规则和可选模型候选，中文 FTS5、BM25、实体、关系、向量投影桶、MMR | 非法 JSON、模型杜撰、假设、玩笑、断网、超时与回退 |
| 5 动态上下文 | pkg/agent 下修改实例、循环、上下文、提示、流水线和工具注册。静态前缀不共享用户文件，按身份预算注入 | 隔离、注入、隐藏推理剔除、短窗口与核心优先 |
| 6 整理 | 每批最多 128 项，单后台工作线程串行调度提取、巩固、反思、衰减、分批补向量。版本可回滚，删除不可回滚 | 取消、恢复、重复巩固、并发删除与编辑、核心保护 |
| 7 陪伴 | 情绪自述独立授权和有效期，关系记录、沟通反馈候选、待办时间与状态 | 未授权情绪跳过、纠正、取消、延期与完成 |
| 8 命令与迁移 | pkg/config、cmd/picoclaw 和 pkg/tools/cron.go 支持开关、三档预设、记忆 CLI、绑定接收人的一次性提醒 | 示例配置、命令输出、迁移预演、原文件备份、回滚、幂等、内存消息总线 |
| 9 隐私与性能 | 新增 pkg/memory/erase.go 和 pkg/session 适配，按时间与哈希定位来源。抑制会话和记忆工具日志正文，拒绝未经授权的改写 | 同文不同轮次删除、敏感隔离、多用户、模拟接口、十万条规模实测 |
| 10 交付 | Windows x64 及 Linux amd64、arm64、riscv64 CLI 构建验证，中文文档、示例配置、数据集、Schema、源码 | 交叉编译与 ELF 头验证，Windows 临时库命令实跑。下方列出未通过和未验证部分 |

## 验证结果

- Go 1.27.4，Windows amd64。使用 goolm,stdjson 标签。pkg/memory/...、pkg/session、cmd/picoclaw/internal/memory、pkg/gateway、pkg/channels、cmd/picoclaw 包测试通过。pkg/agent、pkg/config、pkg/tools 的 TestCognitive、TestCronToolMemoryReminder 定向测试通过。上述包 go vet 通过。
- 同一环境扩大到 pkg/agent、pkg/config 和 pkg/tools 整包测试时仍有 17 个顶层失败。包括全局技能发现 1 项，Seahorse 临时数据库文件清理相关 4 项，Windows 路径和安全配置 2 项，Shell 路径、符号链接、输出与超时 10 项。两项配置失败在基线已经存在，其余失败未全部逐个在原版复现。不能据此宣称整个仓库测试通过。尤其在受信任设备以外部署前，应另行核实 Shell 工具的权限边界。
- Windows 可执行文件用独立目录和示例配置验证 status、add、中文 search、sleep、doctor、benchmark、migrate --dry-run 及 JSON 输出。交叉构建命令为 `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -tags goolm,stdjson -ldflags "-s -w" -o picoclaw-memory-linux-arm64 ./cmd/picoclaw`，另两种架构替换 GOARCH 和输出文件名。三者均已构建并核对 ELF64 架构码，未在各架构实机启动。
- 十万条 Lite 本机合成样本，空间上限调至 512 MiB，数据库 188.75 MiB。最终四组检索中最高 P95 为 4.520 毫秒，组装 P95 为 4.968 毫秒。短期内存增量达标不代表长期常驻保证。中文初始盲测 12/16，基于该轮分析更新后同题回归 14/16，仍有 1 道漏查与 1 道无答案误召回。纠正 3/3、删除 5/5。详见[基准和数据集说明](pkg/memory/cognitive/RETRIEVAL.md)。

## 已知边界与后续工作

1. 未进行数月运行、嵌入式硬件负载、真实付费模型和网络延迟验证。十万条测试使用本机无向量记录，未覆盖高维向量库、SG2002 闪存寿命、真实断电和物理传感器。L0 已有事件接口和模拟测试。除普通交互外，实际触摸、拥抱、姿态和休眠驱动需要调用方接入。L1 工具结果、实体和目标字段可由调用方更新，未做全自动指代消解。
2. 自动提取、意图授权和冲突检测依赖保守规则与受限模型候选。模型没有直接修改权限。相同主题和重复事实有版本与来源，近义句主要在检索时去重。反思与巩固共用后台线程。日周摘要为摘录，关系查询按显式关联，不能保证复杂跨事件推理或自动构建完整画像。已测检索错误率，不代表长期错误写入率。后续需要新盲测集和长期标注样本。
3. 普通对话默认不授予敏感权限。匿名板端不读取 PicoClaw 私人记忆。无生物识别。分区隔离建立在可信渠道身份、本机账户和文件权限上，不保护已被操控的插件或具有任意读文件能力的工具。主模型仍会接收本轮提示，敏感词规则无法识别所有秘密。使用本地模型和限制工具权限可减少数据外发。
4. L2 SQLite 仅保留最近 512 轮，原生 JSONL 的恢复受原系统压缩和保留范围限制。不能从摘要恢复已丢失原文。库内加密导出使用 PBKDF2 与 AES-GCM，SQLite 主文件和迁移 ZIP 本身未加密。物理删除适用于受管库及可定位的原生轮次，旧 Markdown、外部备份、索引副本或第三方系统需由所有者另行清理。不能保证存储介质上所有物理残留不可恢复。
5. 任务进入 SQLite 后可恢复，极端断电时仍可能丢失未提交的内存队列。向量补齐每批最多四条，切换模型不会强制重算已有向量。提醒的 Cron 文件和 SQLite 分开维护，修改前先停网关，过期离线提醒不自动补发。测试没有向真实接收人发送消息。

## 资料入口

[中文架构与部署](docs/guides/cognitive-memory.zh.md) · [配置](config/memory.example.json) · [数据库](pkg/memory/cognitive/schema.sql) · [提取结果约束](pkg/memory/cognitive/extraction.schema.json) · [命令](docs/guides/memory-cli.zh.md) · [迁移与备份](docs/migration/cognitive-memory.zh.md) · [评测样本](pkg/memory/cognitive/testdata/retrieval_zh.json)
