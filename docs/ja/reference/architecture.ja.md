# voice-studio-mcp アーキテクチャ

> 対象バージョン: v0.1.0 系。設計判断の「なぜ」は各 ADR
> ([../adr/](../adr/))が正であり、本書は全体像と判断の索引を提供する。

## 0. 一言でいうと

エージェント(Claude Code / Cowork)が書いた多話者の台本 JSONL を、ローカルの
AivisSpeech Engine で音声化し、ffmpeg で多話者の**日本語**ナレーション音声
(ラジオドラマ・オーディオブック・ポッドキャスト 等)に仕上げる MCP stdio
サーバー。**判断・創作はエージェント側、決定的な重作業は本サーバー側**という
責務分割が全設計の出発点である。対応言語は日本語のみ(エンジンの音声モデルが
日本語のため)。

```
┌────────────────────┐  stdio (JSON-RPC / MCP)
│ エージェント        │◄────────────────────────┐
│ (Claude Code等)    │                          │
│  ・脚本化/台本化    │   ┌──────────────────────┴──┐
│  ・キャスティング判断│   │ voice-studio-mcp (Go)    │
│  ・演技指定         │   │  tools ── synth ── engine │──► AivisSpeech Engine
│  ・規約確認(人間と) │   │    │       │        client│    (HTTP 127.0.0.1:10101,
└────────────────────┘   │    │     cache             │     子プロセス管理)
        │ ファイルで受け渡し │  jobs   workspace        │
        ▼                 │  master ────────────────►│──► ffmpeg
  <workspace>/script/     └──────────────────────────┘
  <workspace>/casting.toml
```

## 1. プロセス境界と信頼モデル

| 境界 | 内容 |
|------|------|
| stdio | MCP クライアントとの JSON-RPC。**stdout は転送路専用**、ログは stderr / ファイルのみ |
| localhost HTTP | AivisSpeech Engine(managed 時は本サーバーの子プロセス)。ネットワーク外部への通信は一切ない |
| 子プロセス | エンジン(ADR-0002)と ffmpeg(Runner interface 経由)。終了コード・stderr 末尾は構造化エラーで表面化 |
| ファイルシステム | workspace 配下のみ読み書きする。ルートはエージェントが用意した `work_dir`(ADR-0010／ADR-0013。必須・サーバー既定なし)。エージェント書き込み可能領域で仕事をするため、全 I/O を os.Root でカーネル強制封じ込め(ルート外への symlink は失敗)。`ResolveInside` は字句事前検査。root は**自身のパス**は通常どおり解決するため、ワークスペースのベースは実パスで追加検証する(`makeWorkspaceDir`) — リンクだったベースは拒否する。理由はこのパスが ffmpeg に渡され、ffmpeg はいかなる root の外でも解決するため。同じ理由でマスター出力パスは spawn 前に root 経由で消す |

シークレットは存在しない(クラウド API・認証なし)。脅威モデルの中心は
「エージェントの誤った引数によるワークスペース外への書き込み/削除」であり、
workspace_id の正規表現検証+パス封じ込め+削除時の直下チェックで防ぐ。

## 2. パッケージ構成と依存方向

```
cmd (cobra: serve/doctor/version)
 ├─ serve ──► nlink-jp/mcptool (mcptool.New / serve.Run), tools, engine(起動と停止)
 └─ tools ──► workspace, engine, script, synth, master, toolerr, config
              jobs  ──► mcptool/job(一括の合成。行は [synthesis] concurrency 個の枠を共有)
              synth ──► engine, script, workspace
              master──► script, synth(WAV解析), workspace
```

- 外部 Go 依存は `cobra`・`nlink-jp/toml`(厳格: 未知のキーはエラー)・`nlink-jp/pathguard`・`nlink-jp/mcp`(MCP のプロトコル、新旧両方の時代。ADR-0016)・`nlink-jp/mcptool`(ツールの作法。ADR-0017)のみ。エンジンと ffmpeg は
  **ランタイム依存**(コード依存にしない)。
- 最初の骨格は data-toolbox-mcp から写したが、もう残っていない。ツールの登録・引数の
  読み取り・誤り・起動・ジョブの管理・work_dir の取り次ぎは nlink-jp/mcptool(ADR-0017)、
  プロトコルは nlink-jp/mcp(ADR-0016)が受け持つ。`toolerr` にはコードの定数だけが残る。
- SIGINT・SIGTERM は、エンジンの起動から停止まで `holdSignals` が受け続ける
  (`serve.Run` は `Serve` が戻るとシグナルを手放すため。ADR-0017)。

## 3. データフロー

### 3.1 synthesize_script(中核)

```
台本JSONL ─ Parse(全行走査・エラー収集) ─ casting.Validate(全参照解決)
    │  どちらかで失敗 → invalid_script / casting_unresolved(先頭20件のdetails付き)
    ▼
行ごとに: cacheキー計算(ADR-0004) ─ hit → skip
    │ miss
    ▼
POST /audio_query → 所有キーのみ上書き(ADR-0003) → POST /synthesis
    ▼
wav/<id>.wav (temp+rename) + cache/index.json 更新(行ごとatomic)
```

enqueue 前バリデーションを同期で完走させるのが要点: エージェントは
「投げたら 30 分後に半分失敗」ではなく「投げる前に全問題を一括で知る」。
ジョブは `mcptool/job` のジョブの管理の ctx の下で走り、行は全ジョブで `[synthesis] concurrency` 個の枠を共有する(ADR-0005、ADR-0017)。

### 3.2 master

```
全行のwav存在+フォーマット検証(欠落→master_incomplete)
 → distinct pause値ごとに無音WAV生成 → concat.txt(行順に交互列挙)
 → (m4bのみ) scene境界からffmetadataチャプター生成(尺+pauseの累積で事前計算)
 → ffmpeg 一発変換: concat → loudnorm(-18 LUFS既定) → mp3/m4b
 → casting から credits.txt 生成 + unverified_models 警告(ADR-0007)
```

### 3.3 コントラクト(エージェントとの境界)

- **台本 JSONL スキーマ**(`internal/script.Line`)が canonical。同梱の
  multi-actor-narration スキルはこれを参照する。
- 大きな入力(台本)は**ファイルパスで渡す**(ツール引数に本文を載せない)。
  出力も**パス+サマリのみ**返し、音声バイトは決して返さない。トークン
  経済のための一貫した設計。

## 4. ワークスペース(作品=workspace)

```
<work_dir>/<id>/
├── script/           台本JSONL(エージェントが作成)
├── casting.toml      配役+規約確認記録(ADR-0007)
├── dict/words.json   辞書登録の記録(冪等性の根拠)
├── wav/<line_id>.wav 行単位出力(リテイクは同ID上書き)
├── cache/index.json  合成キャッシュ(ADR-0004)
└── master/           完成音声+credits+tmp(concat.txt等、デバッグ用に残す)
```

辞書・キャッシュ・ジョブを作品単位に分離することで、複数作品の並行制作と
「作品ごと消す」(delete)が安全になる。

## 5. エラーモデル

すべてのツールエラーは `{code, message, details}` の構造化 JSON
(isError=true の text ブロック)で返す。方針:

- **code はエージェントが分岐するための安定スラグ**(invalid_script,
  casting_unresolved, engine_unavailable, master_incomplete, …)。
- **details は修正に必要な機械可読情報を全部載せる**(不正行の一覧、
  未解決話者、欠落 line_id、ffmpeg の exit code+stderr 末尾)。
  ただし一覧系は先頭 20 件+truncated フラグで有界化。
- **message には回復手順を書く**(例: job_not_found は「再実行すれば
  キャッシュで差分だけ走る」)。利用者が自律エージェントなので、エラー
  メッセージの文言そのものが回復ループの品質を決める。

## 6. テスト戦略

| 層 | 手段 | ポイント |
|----|------|---------|
| ユニット | `go test ./...` | AivisSpeech / ffmpeg 不要で全パス(組織ルール)。エンジンは `enginetest` の httptest モック(未知フィールド応答・障害注入つき)、ffmpeg は Runner interface の fake |
| E2E(モック) | `make test-e2e` | ビルド済みバイナリを stdio で駆動する dummy MCP client ハーネス。external モード+モックエンジン+ffmpeg スタブでフルフロー |
| E2E(実機) | `VOICE_STUDIO_TEST_REAL_ENGINE=1` | opt-in。実エンジン spawn→合成→回収(real_engine_test.go)と、実データから動的キャスティングして mp3/m4b まで作るフル制作シミュレーション(real_engine_full_test.go) |

「external モード」(ADR-0002)がモック接続のテストシームを兼ねているのが
構造上のポイント。

## 7. 主要設計判断の索引

| ADR | 判断 |
|-----|------|
| [0001](../adr/0001-aivisspeech-engine-backend.ja.md) | v1 は AivisSpeech Engine 専用(SBV2 品質を LGPL+macOS 公式対応で得る) |
| [0002](../adr/0002-managed-engine-lifecycle.ja.md) | エンジンは managed 子プロセス、attach 優先 |
| [0003](../adr/0003-audioquery-passthrough.ja.md) | AudioQuery は map で素通し、サンプリングレートのみ強制統一 |
| [0004](../adr/0004-content-hash-cache.ja.md) | コンテンツハッシュキャッシュ(pause 除外・engineVersion 含む) |
| [0005](../adr/0005-in-memory-jobs.ja.md) | ジョブ非永続(回復はキャッシュ前提の再実行) |
| [0006](../adr/0006-mastering-pipeline.ja.md) | concat demuxer+1パス loudnorm(-18 LUFS)、音量2段構え |
| [0007](../adr/0007-license-metadata-as-data.ja.md) | モデル規約はデータとして人手記録、ツールが運ぶ |
| [0008](../adr/0008-license-collection-from-manifests.ja.md) | 規約の収集は AIVM マニフェストから自動化(declared)、確認は人間(verified) |
| [0009](../adr/0009-bundle-skill-with-mcp.ja.md) | radio-drama スキルは本リポジトリに同梱(契約の同一コミット進化+整合テスト) |
| [0010](../adr/0010-agent-prepared-workspaces.ja.md) | エージェントが用意した work_dir で仕事をする+os.Root カーネル封じ込め+get_usage |
| [0011](../adr/0011-consolidate-skill-into-multi-actor-narration.ja.md) | スキルを multi-actor-narration に一本化(汎用化 audio-drama 含む5フォーマット)、別のリリースアセットで配布 |
| [0012](../adr/0012-engine-signature-self-repair.ja.md) | 未署名エンジンの起動失敗は doctor --fix のローカル自己修復で解く(fork/notarize せず) |
| [0013](../adr/0013-work-dir-contract.ja.md) | work dir は呼び出しごとの必須の `work_dir`、既定ルートは持たない |
| [0014](../adr/0014-pathguard.ja.md) | パスの判定は nlink-jp/pathguard に任せる |
| [0015](../adr/0015-skill-at-root-and-on-every-release.ja.md) | スキルはリポジトリ直下に置き、毎回のリリースに `multi-actor-narration-<版>.zip` で付ける。試験がサーバーと両方向から照合する |
| [0016](../adr/0016-mcp-through-nlink-jp-mcp.ja.md) | MCP のプロトコル層は nlink-jp/mcp（新旧両方の時代を話す） |
| [0017](../adr/0017-tool-conventions-through-mcptool.ja.md) | ツールの作法（引数・誤り・起動・ジョブ）は nlink-jp/mcptool |

## 8. スコープ外(v1 で意図的にやらないこと)

脚本化・台本化・キャスティング判断(エージェントの仕事)/BGM・SE ミックス
(DAW 等の後処理)/音声モデルの学習・クローン/クラウド TTS/ストリーミング
再生/Windows・Linux(エンジン管理が OS 依存のため darwin-arm64 に集中)。
