<p align="center">
  <img src="assets/memory-garden.svg" width="100%" alt="PicoClaw Memory Garden">
</p>

<p align="center">
  <a href="README.md">简体中文</a>　·　<a href="README.en.md">English</a>　·　<strong>日本語</strong>　·　<a href="README.ko.md">한국어</a>
</p>

<h1 align="center">PicoClaw Memory Garden</h1>

<p align="center">
  <strong>窓辺のミニトマト、今日から「こまる」です。明日もそう呼んでね。🍅</strong><br>
  <a href="#try">手元で試す</a> · <a href="#grow">会話で使う</a> · <a href="#style">返答の好み</a> · <a href="#privacy">プライバシーと削除</a> · <a href="#tests">検証結果</a>
</p>

[Sipeed の PicoClaw](https://github.com/sipeed/picoclaw) に、あとから読み返したり、訂正したり、消したりできるローカルの記憶機能を加えた**非公式のオープンソース版**です。新しいチャットでも、昨日の話の続きを楽しめます。

| 🌱 1日目 | 🌼 2日目 | 📖 記録を開くと |
| --- | --- | --- |
| 「窓辺のミニトマトに『まる』って名前をつけたよ」 | 「今日から名前を『こまる』に変えたよ」 | 今の名前は「こまる」。前の名前も履歴で確認できます。 |

<a id="try"></a>
## 🪴 最初のひとことを覚えてもらう

**🪟 Windows で試す**　[Go](https://go.dev/dl/) をインストールし、ソースを展開して [Try-Garden.cmd](Try-Garden.cmd) をダブルクリックします。トマトの名前が Pip から Poppy に変わり、データベースを開き直しても新しい名前が残っていれば `Success!` と表示されます。架空のデータは一時フォルダーに保存されます。初回のビルドにはインターネット接続が必要です。

[go.mod](go.mod) に記載のバージョン以降の Go を用意し、リポジトリのルートで次のコードをまとめて Bash に貼り付けてください。初回のビルドでは依存パッケージのダウンロードが必要な場合があります。**API キーは不要です。サーバーを起動したり、既存の設定を書き換えたりすることもありません。**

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

  garden_memory add "窓辺のミニトマトに「まる」と名付けた。" --subject plant.name --session day1
  garden_memory search "まる"
  garden_memory add "窓辺のミニトマトの名前を「こまる」に変えた。" --subject plant.name --session day2
  garden_memory list --subject plant.name --status all
  garden_memory doctor
  printf '🌱 %s\n' "$garden"
)
```

**ここをチェック** · 最初の検索で「まる」が見つかります。2 件とも同じ項目 `plant.name` に登録したので、最後の一覧では「こまる」が `active`、「まる」が `superseded` になります。`doctor` の結果は `{"ok":true}` です。コマンドごとにプログラムが終了しても、記録はローカルの SQLite に残ります。

この例では、変化を確かめやすいように事実を直接登録しています。最後に表示される一時ディレクトリには、実行ファイルとお試し用のデータが入っています。使い終わったらディレクトリごと削除できます。

<a id="grow"></a>
## 🌷 いつもの会話で使う

PicoClaw v3 の `config.json` の最上位に、次の `memory` 設定を追加してください。モデルとチャンネルの設定はそのままにして、PicoClaw を再起動します。ほかの項目は[設定例](config/memory.example.json)をご覧ください。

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

| プロファイル | おすすめの環境 | データベース上限 | 検索 1 回の上限 |
| --- | --- | ---: | ---: |
| `lite` | メモリの少ない小型端末 | 128 MiB | 4 件 |
| `balanced` | シングルボードコンピューター、PC | 512 MiB | 8 件 |
| `full` | サーバー | 2,048 MiB | 16 件 |

- **おしゃべりの間**、センサーのイベントは短時間だけ RAM に置き、作業中の情報はタスクが終わるまで保持します。最近の出来事は標準で 7 日分。話題に合う記録を探し、特に大切な記憶やピン留めした項目を優先します。
- **ひと休みしている間**に、出来事を日ごと、週ごとに整理します。「まずは話を聞いてほしい」と何度か伝えると、今後の応答について確認待ちの提案が作られることがあります。
- **次に話すとき**は、SQLite の全文検索と BM25 で手がかりを探します。ベクトル検索とモデルによる抽出は任意です。自動抽出ルールは中国語が中心なので、日本語の大切な情報は CLI から直接登録するのがおすすめです。

<details>
<summary>🧺 よく使う操作 ｜ <code>picoclaw memory</code> の後ろに続けてください</summary>

| やりたいこと | 引数 |
| --- | --- |
| 設定と件数を確認 | `status --json` |
| 確認待ちの提案を見る | `list --status candidate` |
| 提案を承認・却下 | `approve ID` / `reject ID` |
| 訂正・履歴の確認・編集の取り消し | `update ID "新しい内容"` · `versions ID` · `undo ID` |
| 移行内容を事前に確認 | `migrate --dry-run` |
| 記憶を完全に削除 | `forget ID` |

`ID` は `list` で表示された値に置き換えます。対象は普段お使いのワークスペースです。以前のメモを取り込む前に[移行ガイド](docs/migration/cognitive-memory.zh.md)をご確認ください。元のファイルは残ります。

</details>

<a id="style"></a>
## 💬 じっくり聞きたいときも、ひと言でいいときも

技術の話は詳しく、雑談は短めに。場面ごとの好みを伝えておけば、新しいチャットでも同じ場面で参照されます。**「今回だけ」のお願いが優先**され、いつもの設定はそのまま残ります。

組み込みの判定ルールは中国語が中心です。左の例文をそのままチャットでお試しください。

| チャットに入力する例文 | 伝えられること |
| --- | --- |
| 以后技术问题请详细解答 | 🛠️ 技術的な質問には、これからは詳しく答えてね。 |
| 以后聊天时回答简短一些 | ☕ 普段のおしゃべりでは返事を短めにしてね。 |
| 我难过时请先听我说，不要急着给建议 | 🌧️ 落ち込んでいるときは、アドバイスを急がず、まず話を聞いてほしい。 |
| 这次只说结论 | 🍃 今回は結論だけ教えて。 |

同じような感想を何度か伝えると、今後の返答について確認待ちの提案が作られることがあります。承認すると有効になります。次の 1 行目では、コンパイルエラーの相談にどの好みが適用されるかをオフラインで確認できます。記録は変更されません。2 行目で管理対象の手続き記憶を一覧表示できます。[返答の好みを管理する方法](docs/guides/response-preferences.zh.md)（中国語）

```sh
picoclaw memory style "怎么排查编译报错？"
picoclaw memory list --type procedural
```

<a id="privacy"></a>
## 🍃 何を残すかは、自分で決める

チャットを使う場合は、ご自身のモデルを設定してください。 OAuth ログインを使う場合のみ、OpenAI には `PICOCLAW_OPENAI_OAUTH_CLIENT_ID`、Antigravity には `PICOCLAW_ANTIGRAVITY_OAUTH_CLIENT_ID` と `PICOCLAW_ANTIGRAVITY_OAUTH_CLIENT_SECRET` が必要です。ローカルの環境変数に設定し、Git には登録しないでください。

- 記憶はワークスペース、エージェント、ユーザー、グループごとに分けて管理します。話し手を特定できないときは個人の記憶を参照しません。感情の記録は初期設定で無効で、利用には別途許可が必要です。
- `allow_cloud: false` は記憶処理の外部通信を制限します。会話用モデルには、選ばれた記憶の抜粋がプロンプトの一部として届きます。完全にオフラインで使うには会話用モデルもローカルで動かし、ツールやチャンネルの接続先も確認してください。
- SQLite はワークスペースと同じ親ディレクトリの `.picoclaw-memory` に保存されます。データベース本体は暗号化されません。ファイルのアクセス権を制限し、バックアップには `export --encrypted` を使えます。
- **削除は取り消せません。** 記憶本体、履歴、索引、派生した要約、元の会話から正確に特定できたやり取りが削除されます。古い文書や外部サービス、オフラインのバックアップは別途対応が必要です。

<a id="tests"></a>
## 🔎 検証ノート

最初に評価用に取り分けた中国語の 16 問のうち、正しい記録を先頭に返すか、該当なしと正しく判定できたのは **12 問**でした。2 回の調整後に同じ問題で測ると、順に **14 問、16 問**となりました。後の 2 回は調整に使った問題での回帰テストです。初めての言い回しを拾えなかったり、同じ名前の物を取り違えたりすることがあります。[測定方法と限界](pkg/memory/cognitive/RETRIEVAL.md)

**10 万件での再測定** · Ryzen 7 8845HS 上で `lite` のデータベース上限を 512 MiB に設定し、ベクトルを含まない合成データ 10 万件で測定しました。検索 4 条件の中で最も高い P95 は **4.18 ms**、よく使う語で記憶を検索し文脈を組み立てる処理の P95 は **4.85 ms** でした。各条件 100 回の測定で、モデルの返答生成時間は含みません。

```sh
go test -tags goolm,stdjson ./pkg/memory/... ./pkg/session ./cmd/picoclaw/internal/memory
go test -count=1 -v -run '^TestCognitiveRetrievalQuality$' ./pkg/memory/cognitive
```

[設計と導入](docs/guides/cognitive-memory.zh.md) · [CLI リファレンス](docs/guides/memory-cli.zh.md) · [SQLite スキーマ](pkg/memory/cognitive/schema.sql) · [本家の README](README.upstream.md)

詳しいガイドと検証レポートは中国語です。

---

[PicoClaw の開発に携わった皆さん](https://github.com/sipeed/picoclaw)に感謝します。[MIT ライセンス](LICENSE)を継承しています。うまく思い出せない例を見つけたら、架空のエピソードでぜひ教えてください。本当の会話は、ご自分のお庭に。🌱
