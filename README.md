<p align="center">
  <img src="assets/memory-garden.svg" width="100%" alt="PicoClaw Memory Garden">
</p>

<p align="center">
  <strong>简体中文</strong>　·　<a href="README.en.md">English</a>　·　<a href="README.ja.md">日本語</a>　·　<a href="README.ko.md">한국어</a>
</p>

<h1 align="center">PicoClaw Memory Garden</h1>

<p align="center">
  <strong>窗台上的小番茄改名啦，明天也要叫它小圆哦。🍅</strong><br>
  <a href="#try">试种一条记忆</a> · <a href="#grow">接入对话</a> · <a href="#style">回答偏好</a> · <a href="#privacy">隐私与遗忘</a> · <a href="#tests">实测结果</a>
</p>

这是 [Sipeed PicoClaw](https://github.com/sipeed/picoclaw) 的**非官方开源分支**。它给助手加了一份可以翻看、纠正和删除的本地记忆。换个会话，昨天聊到一半的事也能接着说。

| 🌱 第一天 | 🌼 第二天 | 📖 翻翻记录 |
| --- | --- | --- |
| “窗台上的小番茄叫小满。” | “想了想，还是叫小圆吧。” | 小圆是现在的名字。小满留在变化记录里。 |

<a id="try"></a>
## 🪴 种下第一条记忆

**🪟 Windows 快速体验**　装好 [Go](https://go.dev/dl/) 后，下载并解压源码，双击 [Try-Garden.cmd](Try-Garden.cmd)。小番茄会从 Pip 改名为 Poppy。看到 `Success!` 就说明程序重新打开数据库后，仍然记得新名字。演示只在临时目录里写入虚构数据，第一次编译需要联网。下面的 Bash 示例使用中文名字。

准备好 [go.mod](go.mod) 指定的 Go 版本或更高版本，在仓库根目录的 Bash 中整段运行。首次编译可能需要联网下载依赖。**体验过程不用 API Key，不启动网关，也不会改动已有配置。**

```bash
(
  set -eu
  garden=$(mktemp -d)
  export PICOCLAW_HOME="$garden"
  export PICOCLAW_CONFIG="$PWD/config/memory.example.json"
  mkdir -p "$garden/workspace"
  CGO_ENABLED=0 go build -trimpath -tags goolm,stdjson -o "$garden/" ./cmd/picoclaw
  garden_memory() {
    "$garden/picoclaw" memory --workspace "$garden/workspace" --json "$@"
  }

  garden_memory add "窗台上的小番茄叫小满。" --subject plant.name --session day1
  garden_memory search "小满"
  garden_memory add "窗台上的小番茄改名叫小圆了。" --subject plant.name --session day2
  garden_memory list --subject plant.name --status all
  garden_memory doctor
  printf '🌱 %s\n' "$garden"
)
```

**看到什么就算成功？** 第一次搜索应找到“小满”。两次写入用了相同的 `plant.name` 主题，最后的列表中，“小圆”为 `active`，“小满”为 `superseded`。`doctor` 返回 `{"ok":true}`。每条命令都会独立启动一次程序，结果来自本地 SQLite。

这段示例直接写入事实，方便观察记忆如何变化。最后一行会打印临时目录，里面有程序和演示数据库，用完可移除整个演示目录。

<a id="grow"></a>
## 🌷 让它用在日常聊天里

在已有的 PicoClaw v3 `config.json` 根对象中合并以下字段，保留现有模型和渠道设置，然后重启 PicoClaw。完整选项见[配置示例](config/memory.example.json)。

```json
{
  "memory": {
    "enabled": true,
    "profile": "balanced",
    "allow_cloud": false,
    "emotional_memory": false
  }
}
```

| 模式 | 适合 | 数据库上限 | 每次最多召回 |
| --- | --- | ---: | ---: |
| `lite` | 小内存设备 | 128 MiB | 4 条 |
| `balanced` | 单板机、个人电脑 | 512 MiB | 8 条 |
| `full` | 服务器 | 2,048 MiB | 16 条 |

- **聊天时**，感知事件在内存中短暂停留，工作记忆跟随任务。近期事件默认保留七天。助手按问题检索相关片段，优先安排核心和固定记忆。
- **空闲时**，后台按日、周整理事件。多次出现的沟通偏好可以成为待审核建议。比如“我只是想说说，先别给建议”。
- **回来时**，中文单字、双字索引和 BM25 帮你找回线索。向量服务和模型提取需要另行开启。自动提取规则主要针对中文，其他语言也可以用 CLI 明确录入。

<details>
<summary>🧺 常用操作 · 在 <code>picoclaw memory</code> 后接以下参数</summary>

| 想做什么 | 参数 |
| --- | --- |
| 查看当前配置和记录数 | `status --json` |
| 看看有哪些建议 | `list --status candidate` |
| 同意或拒绝建议 | `approve ID` / `reject ID` |
| 纠正、查看版本、撤销编辑 | `update ID "新的内容"` · `versions ID` · `undo ID` |
| 预览旧资料迁移 | `migrate --dry-run` |
| 永久遗忘 | `forget ID` |

把 `ID` 换成 `list` 返回的编号。以上针对你平时使用的工作区。迁移前先看[迁移指南](docs/migration/cognitive-memory.zh.md)，原文件会保留。

</details>

<a id="style"></a>
## 💬 换个话题，也换个说法

技术问题想听细节，闲聊时只想听几句？直接告诉助手就好。内置规则主要识别中文。明确的长期偏好会按场景保存，换个会话也能用。**只对这次生效的要求优先**，平时的设置会保留。

| 你可以这样说 | 助手会参考的偏好 |
| --- | --- |
| 以后技术问题请详细解答 | 🛠️ 遇到技术问题，展开讲解 |
| 以后聊天时回答简短一些 | ☕ 日常闲聊，简短回应 |
| 我难过时请先听我说，不要急着给建议 | 🌧️ 记下“先倾听”的偏好，不会据此判断你现在难过 |
| 这次只说结论 | 🍃 这一回只给结论，下次恢复原来的偏好 |

反复出现的反馈可以生成候选建议，经你确认才会生效。第一条命令能离线预览排查编译报错时会用到的偏好，只读不写。第二条列出程序性记忆，方便查看和管理。更多操作见[回答偏好指南](docs/guides/response-preferences.zh.md)。

```sh
picoclaw memory style "怎么排查编译报错？"
picoclaw memory list --type procedural
```

<a id="privacy"></a>
## 🍃 什么留下，由你决定

接入聊天时使用自己的模型配置。 仅使用 OAuth 登录时，OpenAI 需要设置 `PICOCLAW_OPENAI_OAUTH_CLIENT_ID`。Antigravity 需要 `PICOCLAW_ANTIGRAVITY_OAUTH_CLIENT_ID` 和 `PICOCLAW_ANTIGRAVITY_OAUTH_CLIENT_SECRET`。请使用本机环境变量，不要提交到仓库。

- 记忆按工作区、助手、用户和群聊隔离。身份不明时停用私人记忆。情感记忆默认关闭，启用后仍需单独授权。
- `allow_cloud: false` 限制记忆服务。主对话模型仍会收到选入提示的片段。完全离线使用还要配置本地对话模型，并检查外部工具和渠道。
- 数据库位于工作区父目录的 `.picoclaw-memory` 中，主文件未加密。保护好本机账户和文件权限，备份可使用 `export --encrypted`。
- **遗忘无法撤销。** 系统会删除对应的记录、版本、索引、派生摘要和能精确定位的源对话轮次。旧文档、外部服务和离线备份需要另行清理。

<a id="tests"></a>
## 🔎 小花园的实测笔记

在最初留出的 16 道中文题中，首条命中或正确返回空结果的有 **12 道**。两轮改进后，用同一组题复测，结果依次是 **14 道、16 道**。这些题已经用于调试，成绩只反映回归表现。换一种说法仍可能漏查，同名物品也可能混淆。[查看方法和局限](pkg/memory/cognitive/RETRIEVAL.md)

**10 万条记忆复测** · Ryzen 7 8845HS，`lite` 模式，数据库上限调至 512 MiB，10 万条无向量合成记录。四组检索中最高 P95 为 **4.18 ms**，高频问题的记忆上下文组装 P95 为 **4.85 ms**。每组 100 次，不含模型生成时间。

```sh
go test -tags goolm,stdjson ./pkg/memory/... ./pkg/session ./cmd/picoclaw/internal/memory
go test -count=1 -v -run '^TestCognitiveRetrievalQuality$' ./pkg/memory/cognitive
```

[架构与部署](docs/guides/cognitive-memory.zh.md) · [命令手册](docs/guides/memory-cli.zh.md) · [数据库结构](pkg/memory/cognitive/schema.sql) · [上游 README](README.upstream.md)

---

感谢 [PicoClaw 贡献者](https://github.com/sipeed/picoclaw)。本分支沿用 [MIT 许可](LICENSE)。欢迎带一条虚构的小故事来补充测试，请把真实聊天留在自己的花园里。🌱
