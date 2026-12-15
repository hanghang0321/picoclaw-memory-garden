<p align="center">
  <img src="assets/memory-garden.svg" width="100%" alt="PicoClaw Memory Garden">
</p>

<p align="center">
  <a href="README.md">简体中文</a>　·　<strong>English</strong>　·　<a href="README.ja.md">日本語</a>　·　<a href="README.ko.md">한국어</a>
</p>

<h1 align="center">PicoClaw Memory Garden</h1>

<p align="center">
  <strong>Our little tomato plant goes by Poppy now. Let’s get it right tomorrow, too. 🍅</strong><br>
  <a href="#try">Try it locally</a> · <a href="#grow">Use it in chat</a> · <a href="#style">Reply preferences</a> · <a href="#privacy">Privacy &amp; deletion</a> · <a href="#tests">Benchmarks</a>
</p>

An **unofficial, open-source fork** of [Sipeed’s PicoClaw](https://github.com/sipeed/picoclaw) with local memory you can read, correct, and erase. Start a fresh chat and pick up a thread you left yesterday.

| 🌱 Day one | 🌼 Day two | 📖 In the notebook |
| --- | --- | --- |
| “My windowsill tomato plant is called Pip.” | “Actually, let’s call it Poppy.” | Poppy is current. You can still see when the name changed. |

<a id="try"></a>
## 🪴 Plant your first memory

**🪟 On Windows**　Install [Go](https://go.dev/dl/), unzip the source, then double-click [Try-Garden.cmd](Try-Garden.cmd). Watch Pip become Poppy. The demo prints `Success!` once it has reopened the database and verified both names. It uses fictional data in a temporary folder. The first build needs internet access.

Use the Go version listed in [go.mod](go.mod) or newer. Paste the whole block into Bash from the repository root. The first build may download Go dependencies. **The demo needs no API key, starts no server, and leaves your existing configuration alone.**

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

  garden_memory add "My windowsill tomato plant is called Pip." --subject plant.name --session day1
  garden_memory search "Pip"
  garden_memory add "My windowsill tomato plant goes by Poppy now." --subject plant.name --session day2
  garden_memory list --subject plant.name --status all
  garden_memory doctor
  printf '🌱 %s\n' "$garden"
)
```

**What to look for** · The search finds Pip. Both entries use the subject `plant.name`, so the final list shows Poppy as `active` and Pip as `superseded`. The health check returns `{"ok":true}`. Each command starts a new process and reads from the same local SQLite database.

This example writes facts directly so you can see exactly what changed. The last line prints the temporary folder containing the executable and demo data. You can remove that folder when you’re done.

<a id="grow"></a>
## 🌷 Bring it into your chats

Merge this section into the root of your existing PicoClaw v3 `config.json`. Keep your model and channel settings, then restart PicoClaw. The [sample configuration](config/memory.example.json) lists the other options.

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

| Profile | A good fit for | Database cap | Max results per search |
| --- | --- | ---: | ---: |
| `lite` | Small devices with limited RAM | 128 MiB | 4 |
| `balanced` | Single-board computers and desktops | 512 MiB | 8 |
| `full` | Servers | 2,048 MiB | 16 |

- **While you chat**, brief sensory events stay in RAM. Working memory lasts for the task. Recent events cover seven days by default. The assistant retrieves relevant excerpts and gives priority to core and pinned memories.
- **While things are quiet**, a background worker groups events by day and week. Repeated feedback like “Please listen before offering advice” can become a suggestion for you to review.
- **When you come back**, SQLite full-text search and BM25 help find the thread. Embeddings and model-based extraction are optional. The built-in extraction rules focus on Chinese. You can save facts explicitly in other languages with the CLI.

<details>
<summary>🧺 Handy commands · Append these arguments to <code>picoclaw memory</code></summary>

| What you want to do | Arguments |
| --- | --- |
| Check settings and count records | `status --json` |
| Review suggestions | `list --status candidate` |
| Accept or decline one | `approve ID` / `reject ID` |
| Correct a fact, see versions, undo an edit | `update ID "New text"` · `versions ID` · `undo ID` |
| Preview a migration | `migrate --dry-run` |
| Permanently erase a memory | `forget ID` |

Use an ID from `list`. These commands target your configured workspace. Read the [migration guide](docs/migration/cognitive-memory.zh.md) before importing older notes. Your originals stay in place.

</details>

<a id="style"></a>
## 💬 A little more detail, just when you want it

You might want the full explanation while debugging and a quick reply over coffee. Tell the assistant once and it can use that preference in future chats when the same situation comes up. **A request for this reply takes priority** and leaves your usual preferences intact.

The built-in rules mainly recognize Chinese. Try the phrases on the left.

| Say this in chat | What it asks for |
| --- | --- |
| 以后技术问题请详细解答 | 🛠️ Explain technical questions in detail. |
| 以后聊天时回答简短一些 | ☕ Keep everyday chats brief. |
| 我难过时请先听我说，不要急着给建议 | 🌧️ When I’m upset, listen first and give me time before offering advice. |
| 这次只说结论 | 🍃 Just the bottom line this time. |

Repeated feedback can turn into a suggestion. You decide whether to approve it. The first command gives a read-only, offline preview of the preferences for a question about a build error. The second lists procedural memories for review. [Managing reply preferences](docs/guides/response-preferences.zh.md) (Chinese).

```sh
picoclaw memory style "怎么排查编译报错？"
picoclaw memory list --type procedural
```

<a id="privacy"></a>
## 🍃 You choose what stays

To enable chat, configure your own model. For OAuth login only, set `PICOCLAW_OPENAI_OAUTH_CLIENT_ID` for OpenAI or both `PICOCLAW_ANTIGRAVITY_OAUTH_CLIENT_ID` and `PICOCLAW_ANTIGRAVITY_OAUTH_CLIENT_SECRET` for Antigravity. Set these locally in your environment. Keep credentials out of Git.

- Memories are separated by workspace, agent, user, and group. An unidentified speaker has no access to private memories. Emotional memory is off by default and requires separate consent.
- `allow_cloud: false` limits memory services. Your chat model still receives the excerpts selected for its prompt. To run fully offline, use a local chat model and check your tools and channels for external connections.
- SQLite lives in `.picoclaw-memory` next to the workspace. The database file is unencrypted. Protect local accounts and file permissions. Use `export --encrypted` for encrypted backups.
- **Forgetting is permanent.** It removes the record, its versions and indexes, derived summaries, and source turns that can be matched precisely. Older documents, external services, and offline backups need separate cleanup.

<a id="tests"></a>
## 🔎 Field notes

On the original 16 held-out Chinese questions, **12** got the right first result or correctly returned nothing. Two rounds of tuning brought that to **14**, then **16**, on the same questions. These are regression results. New paraphrases can still slip through, and objects with the same name can be confused. [Method and limitations](pkg/memory/cognitive/RETRIEVAL.md).

**100,000-record retest** · On a Ryzen 7 8845HS in `lite` mode with a 512 MiB database cap and 100,000 synthetic records without vectors, the highest search P95 across four workloads was **4.18 ms**. Context assembly for a common query took **4.85 ms** at P95. Each workload ran 100 times. Timings exclude model generation.

```sh
go test -tags goolm,stdjson ./pkg/memory/... ./pkg/session ./cmd/picoclaw/internal/memory
go test -count=1 -v -run '^TestCognitiveRetrievalQuality$' ./pkg/memory/cognitive
```

[Architecture](docs/guides/cognitive-memory.zh.md) · [CLI reference](docs/guides/memory-cli.zh.md) · [SQLite schema](pkg/memory/cognitive/schema.sql) · [Upstream README](README.upstream.md)

The detailed guides and benchmark report are in Chinese.

---

With thanks to the [PicoClaw contributors](https://github.com/sipeed/picoclaw). This fork keeps the [MIT license](LICENSE). Found a tricky case? A made-up story makes a lovely test fixture. Keep real conversations in your own garden. 🌱
