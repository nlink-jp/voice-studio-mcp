# voice-studio-mcp

> AIエージェント向けに、多話者**日本語**音声合成をローカルで行う MCP
> サーバー(単一バイナリ、AivisSpeech Engine バックエンド)。多話者の台本を
> 完成音声に変換します(ラジオドラマ・オーディオブック・ポッドキャスト・
> パネル・ブリーフィング 等)。
>
> **対応言語は日本語のみ。** AivisSpeech Engine は日本語を合成するため、
> 他言語には対応していません。

## なぜ作ったか

台本を多話者の音声にする作業は2種類に分かれます。*知的作業*(脚本化・
話者帰属・演技指定)と*機械的作業*(音声合成・リテイク・マスタリング)
です。Claude Code や Cowork のようなAIエージェントは前者を担えますが、
「声」を持ちません。voice-studio-mcp はその声を提供します:
[AivisSpeech Engine](https://github.com/Aivis-Project/AivisSpeech-Engine)
(VOICEVOX互換API、Style-Bert-VITS2系モデル)をラップする完全ローカルの
MCPサーバーで、エージェントが書いた台本を完成音声に変換します。
ラジオドラマとオーディオブックが最初のユースケースで、同梱の
multi-actor-narration スキルがポッドキャスト・パネル・ニュース・教材を
加えます。クラウドAPI・クレデンシャル不要です。

エンジンの音声モデルは**日本語**のため、voice-studio-mcp が生成できるのは
日本語音声のみです(他言語はスコープ外)。

## 特徴

- **規約メタデータ付き話者カタログ** — 各モデルの AIVM マニフェストから
  作者宣言のライセンス全文を自動収集(`declared`)し、人間が確認した
  config 記録を `verified` として区別。`licenses` サブコマンドが宣言を
  確認可能な config スケルトンに変換します。
- **読み辞書** — 作品固有の固有名詞の読みを登録し、キャラクター名の
  誤読を防ぎます。
- **コンテンツハッシュキャッシュ付き一括合成** — 200行の台本のうち
  3行だけ直した場合、再合成されるのはその3行だけです。
- **非同期ジョブ** — 長編はバックグラウンドで合成し、`check_job` で
  進捗を確認します。`state` が `running` の間ポーリングし、`done`（失敗した行は一覧に
  出ます）、`cancelled`（サーバの終了で止まった）、`failed`（サーバの不具合）のどれかで終わります。同時に走るのは 128 までです。
- **マスタリング** — ffmpeg による行間ポーズ挿入付き連結、1パス
  ラウドネス正規化(既定 -18 LUFS、設定可)、mp3 / m4b(シーン
  チャプター付き)、クレジットファイル自動生成。
- **エンジンライフサイクル管理** — 起動時に AivisSpeech Engine を
  spawn し終了時に回収(起動済みのエンジンがあれば attach)。
- **MCP の新旧両方の時代** — 2026-07-28 版（`server/discover` で探る
  クライアント）と、それより前の `initialize` の握手（2025-11-25・
  2025-06-18・2024-11-05）を、組織の共通モジュール
  [nlink-jp/mcp](https://github.com/nlink-jp/mcp) で話す。クライアントが
  取り消した `master` は何も置かない。パイプで流し込んだ要求には、入力の
  終わりで終了する前にすべて答える。
  （[ADR-0016](docs/ja/adr/0016-mcp-through-nlink-jp-mcp.ja.md)）
- **組織のツールの作法** — [nlink-jp/mcptool](https://github.com/nlink-jp/mcptool)
  に載っています。どのツールも、宣言していない引数（名前は大文字小文字まで一致）、
  型の誤り、必須の引数の欠けを、走る前に断り、`details.argument` で引数の名前を
  挙げます（省いたときは `missing_argument`、空や形の誤りは `invalid_arguments`）。
  （[ADR-0017](docs/ja/adr/0017-tool-conventions-through-mcptool.ja.md)）

## 動作要件

- **日本語コンテンツのみ** — エンジンの音声モデルは日本語。非日本語テキストは非対応
- macOS(Apple Silicon、v1対象)
- [AivisSpeech](https://aivis-project.com/) インストール済み(エンジン同梱)
- `ffmpeg`(`master` ツールのみ使用): `brew install ffmpeg`
- Go 1.27.5+(ソースからビルドする場合のみ)

## クイックスタート

```sh
make build                     # → dist/voice-studio-mcp
dist/voice-studio-mcp doctor   # エンジン / ffmpeg / config を診断
```

MCPクライアント(例: Claude Code)への登録:

```json
{
  "mcpServers": {
    "voice-studio": {
      "command": "/path/to/dist/voice-studio-mcp",
      "args": ["serve"]
    }
  }
}
```

設定は `~/.config/voice-studio-mcp/config.toml`
([config.example.toml](config.example.toml) 参照)。すべてに既定値が
あります。

## サブコマンド

| コマンド | 説明 |
|---------|------|
| `serve` | MCP stdioサーバーを起動(サブコマンド省略時の既定) |
| `doctor` | 環境診断(config・エンジン・ffmpeg・workspaceディレクトリ)。`--fix` で未署名の AivisSpeech Engine の起動失敗を修復(ADR-0012) |
| `licenses` | 音声モデルのライセンス宣言を収集・確認(`--full <uuid>` 全文表示、`--toml` configスケルトン生成) |
| `version` | バージョン表示（`--version` も同一の文字列を出力） |

## トラブルシューティング: エンジンが起動しない

まず `voice-studio-mcp doctor` を実行してください。エンジン・ffmpeg・
config の状態を読み取り専用で報告するので、問題箇所を指し示します。

**「エンジンが即座に終了する / macOS が起動させない / spawn 時に kill
される」** — 最も多い報告です。AivisSpeech は**未署名・未 notarize** の
バンドルで配布され、内部ライブラリの署名がまだらなため、現代の macOS が
ロード時に kill します。quarantine を外すだけでは不十分な環境もあります。
1ステップで直せます:

```sh
voice-studio-mcp doctor        # 該当時は NG/warn engine signature を表示
voice-studio-mcp doctor --fix  # quarantine 除去 + エンジンを ad-hoc 再署名
```

`--fix` はエンジンサブツリーのみ触り(アプリ全体には触れない)、冪等です。
**AivisSpeech の更新のたびに再実行してください**(更新で quarantine が
戻るため)。macOS 専用。なぜ再署名エンジンの fork でなくローカル修復に
したかは [ADR-0012](docs/ja/adr/0012-engine-signature-self-repair.ja.md)
参照。

**「初回利用時に initialize が長時間止まる」** — 初回モデルロードに数分
かかります。`engine.startup_timeout_seconds` を延ばすか、AivisSpeech GUI を
一度起動してモデル準備を済ませてください(以降サーバーが attach します)。

**「engine command not found」** — AivisSpeech 未導入、または非標準パス。
config の `engine.command` を設定してください。

症状→対処の完全な表は
[セットアップガイド](docs/ja/reference/setup.ja.md#7-トラブルシューティング)
にあります。

## ツール

| ツール | 説明 |
|--------|------|
| `get_usage` | 本サーバーの操作マニュアル(ワークスペースモデル・スキーマ・復旧表)。同梱スキルのないクライアントは最初に呼ぶ |
| `list_speakers` | 導入済み音声モデル+スタイル+規約メタデータ |
| `register_dictionary` | 作品固有の読み(カタカナ・アクセント)を登録 |
| `synthesize_script` | 台本JSONLを一括合成 → `wav/<id>.wav`(非同期、`job_id` 返却) |
| `synthesize_line` | 同期の単行合成(リテイク、`style_id` で声の試聴) |
| `check_job` | ジョブ進捗と行単位の失敗情報 |
| `master` | 連結+ラウドネス正規化+mp3/m4b(+チャプター)+クレジット |

ツールの返却はパス・件数・尺のコンパクトなJSONサマリのみで、音声
バイト列は返しません。

## Claude Code スキル(同梱)

リポジトリに **multi-actor-narration** スキルを同梱しています — エージェント
ワークフロー(入力→キャスティング→辞書→合成→リテイク→マスタリング、
人間チェックポイント必須)の運用形です。1つのスキルが、同じ voice-studio
パイプライン上で5フォーマットに振り分けます:

- **talk-podcast / panel-discussion / news-briefing / lesson-narration** —
  資料・テーマ → 複数話者の解説音声
- **audio-drama** — 小説・脚本 → 朗読劇 / オーディオブック
  (旧 radio-drama スキルを汎用化した後継)

### スキルの導入

サーバーとスキルは別々に入れます。Homebrew とバイナリの zip にはサーバーしか
入っていません。各リリースには、スキルを別のアセット
`multi-actor-narration-vX.Y.Z.zip` として付けています(zip の根はスキルの
フォルダ)。使っているサーバーと同じリリースのものを取ってください — 古い
スキルは、サーバーがもう受け付けない引数を教えます。

- **Claude(デスクトップアプリ / claude.ai)** — カスタマイズ → スキル から
  zip をアップロードします。更新のたびに新しい zip を上げ直してください。
  上げ直すまで、アプリは古いものを使い続けます。
- **Claude Code** — `~/.claude/skills/` に展開します:
  `unzip multi-actor-narration-vX.Y.Z.zip -d ~/.claude/skills/`
- **gem-agent / lagent** — それぞれのスキル用ディレクトリ
  `~/.config/gem-agent/skills/`、`~/.config/lagent/skills/` に展開します。
  リンクではなく写してください。両者のサンドボックスは `~/.claude` を読めない
  ため、そこへのリンクは読み込まれません。

リポジトリからは、`make install-skill` が zip を作って `~/.claude/skills/` に
展開します(別の場所は `SKILLS_DEST=<dir>`)。`make package-skill` は
`dist/multi-actor-narration-<版>.zip` を作るだけです。

導入後、エージェントに
*「/multi-actor-narration samples/manuscript.ja.md」*(audio-drama に振り分け)
のように依頼できます。PDF やテーマを渡せば解説フォーマットになります。
スキルを別リポジトリでなくここに同梱するのは、本サーバーのスキーマ・ツールと
常に一致させるためです。`internal/tools/skill_test.go` がスキルとサーバーを
両方向から照合し(全ツールに触れていること、スキルが backtick で囲んだ識別子（snake_case の名前と、`key: value` の例のキー）がすべてサーバーにあること、廃止した名前が無いこと、
雛形と台本の例がサーバー自身のパーサーを通ること)、`make test` が組織のスキル検証を走らせます(ADR-0009、ADR-0015)。backtick 内の
1 語の名前は普通の語と見分けられないので照合しません。

### 台本JSONL(canonicalスキーマ)

1行=1発話。このスキーマがエージェント側スキルとの契約です:

```jsonl
{"id":1,"scene":1,"speaker":"narrator","text":"夜のとばりが街を包んでいた。","pause_after_ms":800}
{"id":2,"scene":1,"speaker":"美咲","text":"……本当に、行くの?","style":"悲しみ","intensity":1.4,"speed":0.9}
```

- `id`(必須・一意・>0)— 出力は `wav/<id>.wav`。リテイクは同IDを上書き
- `speaker`(必須)— キャスティング表で解決
- `style` / `intensity`(0〜2)/ `speed`(0.5〜2)/ `volume`(0〜2)—
  演技指定(`volume` は行間の相対バランス用。全体の聴感音量は
  マスタリングの `loudnorm_i` が支配)
- `pause_after_ms` — マスタリング時に挿入する無音(合成キャッシュを
  無効化しない)
- `scene` — m4bのチャプター境界

### キャスティング表(workspace直下の `casting.toml`)

```toml
[characters."narrator"]
speaker_uuid = "..."          # list_speakers で取得
style_id = 888753760          # デフォルトスタイル
credit = "AivisSpeech:Anneli"
license_checked = true        # 人間がモデル規約を確認済み

[characters."美咲"]
speaker_uuid = "..."
style_id = 933744512

[characters."美咲".styles]    # 台本の "style" → スタイルID
"悲しみ" = 933744513
```

### 典型的なエージェントフロー

1. `list_speakers` → キャスティングして `casting.toml` を作成
2. `register_dictionary` → 固有名詞の読み登録
3. 台本JSONLを `<workspace>/script/` に書く
4. `synthesize_script` → `check_job` でポーリング
5. リテイクは `synthesize_line`
6. `master` → mp3/m4b+クレジット

## ワークスペース構成

全ワークスペース系ツールはオプショナルな `work_dir`(エージェントが
自分の書き込み可能領域 — 例: プロジェクトディレクトリ内 — に用意した
ディレクトリの絶対パス)を受け付けます。書き込みがプロジェクトツリーに
制限されたサンドボックス型 MCP クライアントはこれを使います。サーバーは
ワークスペース外への symlink を決して辿りません(os.Root によるカーネル
強制、ADR-0010)。またワークスペースディレクトリ自体が実ディレクトリで
なければなりません — `<work_dir>/<workspace_id>` が symlink だった場合、
リンク先に対して実行するのではなく、id の解決先を名指しして拒否します。
必須で既定値は無い — サーバーが選んだディレクトリは呼び出し側が
開けるとは限らないため。

システム領域、ホームディレクトリそのもの、資格情報/エージェント制御の
場所(`~/.ssh`、`~/.aws`、`~/.claude` など)、および**このサーバー自身の
設定ディレクトリ(`~/.config/voice-studio-mcp`)**を `work_dir` に指定した
呼び出しは、サブディレクトリを含め、どんな綴りで渡しても `work_dir_denied` で拒否します
(判定は [nlink-jp/pathguard](https://github.com/nlink-jp/pathguard) が行います)。
work_dir は呼び出し側のものであり、サーバー自身のディレクトリは
ワークスペースではありません。

ワークスペースから読むファイル(台本、キャスティング表、`master` がつなぐ各行の WAV)は
すべて先に判定します。`.env`、このサーバーの設定ディレクトリ内、資格情報ディレクトリ直下の
リンクの行き先のいずれかなら、読む前に `path_not_allowed` で拒否します(拒んだ WAV は
「無い」と数えます)。ファイルがあってもなくても同じ答えです。ワークスペースはそうした場所を
含み得て(`~/.ssh/config` がリンクする同期フォルダ内など)、台本として読むと中身が解析エラーに
出てしまうためです。別の Unicode 正規化の名前とハードリンクはまだ通ります。限界は
[ADR-0014](docs/ja/adr/0014-pathguard.ja.md) に挙げています。

```
<work_dir>/<workspace_id>/
├── script/          台本JSONL(エージェントが作成)
├── casting.toml     人物→声のマッピング
├── dict/words.json  登録済み辞書の記録
├── wav/<id>.wav     行単位の合成音声
├── cache/index.json 合成キャッシュインデックス
└── master/          マスター出力+クレジット
```

## テスト

```sh
make test        # ユニットテスト(AivisSpeech / ffmpeg 不要)
make test-e2e    # ビルド+モックエンジン相手にstdio経由でバイナリを駆動
VOICE_STUDIO_TEST_REAL_ENGINE=1 make test-e2e   # opt-in: 実エンジン
```

## ライセンスに関する注意

サーバーコードはMITです。**音声モデルにはソフトウェアライセンスとは
別の利用規約があります**。確認ワークフロー(ADR-0008):

1. `voice-studio-mcp licenses` — 導入済み各モデルの宣言状況を一覧
2. `voice-studio-mcp licenses --full <speaker_uuid>` — 規約全文を読む
3. `voice-studio-mcp licenses --toml` — `[[speaker_metadata]]` スケルトンを
   生成。`license_url` / `commercial_use` を埋め、承諾したら REVIEW ノートを
   削除
4. 作品ごとに `casting.toml` の `license_checked = true` を立て、生成された
   クレジットファイルを成果物に添付

`list_speakers` は `verified`(人間確認済み)/ `declared`(マニフェストに
宣言あり・未確認)/ `unverified` を返します。公開音声に使ってよいのは
`verified` のモデルだけです。

レジストリは**ユーザーデータ**です: ユーザー config に置かれ、あなたの
マシンの導入モデルとあなた自身の確認結果を反映するもので、共有リポジトリに
コミットしてはいけません。speaker_uuid はモデル固有のグローバルIDなので、
個人の dotfiles 等で自分のマシン間を同期するのは問題ありません。

## ドキュメント

- [`docs/ja/reference/agent-workflow.ja.md`](docs/ja/reference/agent-workflow.ja.md) — エージェント向けワークフロー手順書(Claude Code / Cowork にそのまま渡す。サンプル素材は [`samples/`](samples/))
- [`docs/ja/reference/setup.ja.md`](docs/ja/reference/setup.ja.md) — セットアップガイド(導入→最初の制作→トラブルシューティング)
- [`docs/ja/reference/architecture.ja.md`](docs/ja/reference/architecture.ja.md) — アーキテクチャ概観と設計判断の索引
- [`docs/ja/adr/`](docs/ja/adr/) — 非自明な設計の「なぜ」を記録した ADR
- [`docs/ja/voice-studio-mcp-rfp.ja.md`](docs/ja/voice-studio-mcp-rfp.ja.md) — RFP
- English: [`docs/en/`](docs/en/)(setup / architecture / ADR / RFP)

## License

MIT — [LICENSE](LICENSE) 参照。
