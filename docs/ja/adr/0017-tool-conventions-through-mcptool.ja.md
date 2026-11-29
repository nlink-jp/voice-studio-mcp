# ADR-0017: ツールの作法を nlink-jp/mcptool にする

| 項目 | 値 |
|-------|-----|
| Status | **Accepted**（2026-11-29） |
| Date | 2026-11-29 |
| Binds | voice-studio-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | 組織 ADR-031（MCP のツールの作法を 1 つのモジュールに置き、サーバは写すのをやめる）。issue nlink-jp/voice-studio-mcp#5 |

## Context

ADR-0016 で、プロトコル層は nlink-jp/mcp に移った。その上の作法は、data-toolbox-mcp から写したまま残っていた。

- `internal/mcpserver`・`internal/transport`（結果と誤りの写し、入出力の入れ物）
- `internal/workdir`（`NewResolver(serverDirs…)`）
- `unmarshalStrict`（encoding/json の読み取り）
- `internal/toolerr` の `Error` 型
- `internal/job`（`synthesize_script` の一括の合成。全ジョブで行のセマフォを共有する）
- 起動のつなぎ（`notifyContext`・`drainJobs`）

ツールは 7 本（`get_usage`・`list_speakers`・`register_dictionary`・`synthesize_line`・`synthesize_script`・`check_job`・`master`）。

## Decision

mcptool の移行の方針（`docs/ja/migration.ja.md`、v0.1.6 まで）に従う。

1. **ツールの登録（方針 §2.1）**: `tools.Register(ms, d)` は、引数を取らない `get_usage`・`list_speakers` を `mcptool.AddNoArgs`、残りの 5 本を `mcptool.Add` で登録し、誤りを返す。ハンドラは名前のある関数（`(*Deps).<tool>`）にする。スキーマはいまのまま。`internal/mcpserver`・`internal/transport` は消す。
2. **誤りの型（方針 §1）**: `internal/toolerr` はコードの定数だけにする。ジョブの管理が新しく返す `too_many_jobs`・`shutting_down` を足す。
3. **ハンドラと誤り（方針 §2.2）**:

   | 場面 | いま | これから | details |
   |---|---|---|---|
   | 必須の引数を省いた（`null` も） | ハンドラまで届き、別の誤りになった | mcptool の `missing_argument`（`missing required argument "…"`） | `argument: <名前>` |
   | `register_dictionary` の `words` が空の配列 | `missing_argument`（「words must not be empty」） | `invalid_arguments`（文はいまのまま） | `argument: "words"` |
   | `master` の `format`・`output_name` の誤り | `invalid_arguments`（details 無し） | `invalid_arguments`（文はいまのまま） | `argument: <名前>` |
   | `check_job` の `job_id` が空・空白 | `job_not_found` | `invalid_arguments`（「job_id is required」） | `argument: "job_id"` |
   | 未知の名前・大文字小文字の違う名前・型の誤り | `invalid_arguments`（encoding/json の文。大文字小文字の違いは通っていた） | `invalid_arguments`（mcptool の文） | `argument: <名前>` |

4. **work_dir（方針 §2.4）**: リゾルバは `cmd` の `workDirResolver` で `mcptool/workdir.New(pgwd.Options{Protected: …, RequiredHint: …})` として作る。守る場所（`pathguard.ServerDir(configDir(), "")`）と `RequiredHint` の文はいまのまま。`workspace` は `LocalPath` の答えのうち文（`why`）だけで判定する。`internal/workdir` は消す。
5. **ジョブ（方針 §2.5）**:
   - `internal/job` を、`internal/tools/jobs.go` の `Jobs`（`job.Manager[Progress]` を `Unbounded` で持つ）に替える。一括の合成は、いまと同じく待たずにすぐ始まり、行は全ジョブで `[synthesis] concurrency` 個の枠を共有する（`Jobs` が枠を持つ）。生きているジョブは 128 までにする（いままで上限が無かった）。
   - 進み具合（`total`・`done`・`cached`・失敗した行）は `Progress` で報告する。行の失敗は記録して先へ進み、一括は `done` で終わる（いまと同じ）。
   - サーバが止めると、始まった行は書き終え、仕事は取り消しの error を返して `cancelled` になる。いままでは `failed` と記録していた（方針 §2.5 の「取り消しの後に nil を返す」の件）。`fatal_error` の文はいまのまま。
   - `check_job` の答えは `statusOf` が組み立て、欄（`job_id`・`state`・`total`・`done`・`cached`・`failed`・`failures`・`failures_truncated`・`fatal_error`・`started_at`・`finished_at`・`output_dir`）はいまのまま。失敗は行の番号順で 20 件まで（いまと同じ）。投げてから流れが始まるまでの一瞬の `queued` は、`running` と答える（いまと同じ）。
   - 受け付けられなかった一括は `too_many_jobs`・`shutting_down` で答える。ジョブのログ（panic の stack）はサーバのログに渡す。
   - 行はそれぞれ自分の goroutine で走り、mcptool の一括を包む recover は届かない。行の panic は `runLine` が拾い、その行の失敗（`internal_error`）として記録し、stack をログに出す。
   - 止めるのと枠が空くのが同時だと、`select` はどちらかを選ぶ。止めた後に枠を取った行は始めない。
6. **起動（方針 §2.3）**: `runServe` はエンジンを起動してから、`newServer` で `mcptool.New` を作り、`serve.Run` で走らせる。一括のジョブは `serve.Options.Background` に渡し、`DrainTimeout` は 30 秒のまま（`serveOptions`）。`Deps.JobCtx` は消す。
   - エンジンを止める defer は `serve.Run` が戻った後に走る。止めた一括の行は 30 秒まで待つ。それを過ぎてもまだ走っている行は、エンジンが止まると失敗する（いまと同じ順）。
   - SIGINT・SIGTERM は、エンジンの起動から停止まで `holdSignals` が受け続ける（いまと同じ）。最初の 1 回は、そのとき進んでいるもの（エンジンの起動、版の読み取り、配信）を終わらせる。2 回目以降は吸い込む。`serve.Run` は `Serve` が戻るとシグナルを手放す（2 回目の Ctrl+C でプロセスを終わらせるため）ので、外側で持たないと、流し終える間の 2 回目のシグナルで、起動したエンジンを止める前にプロセスが終わる。
7. **試験（方針 §5）**: 既存の試験は、もともと nlink-jp/mcp のクライアントでサーバ越しに呼んでいる。サーバの作り方を `tooltest.Open` と本物の `Register` に替える。足す試験は、探り 3 種とスキーマの契約、全ツールの未知の名前の断り、断りの全体の比較、`check_job` の状態ごとの答え、行の枠の共有と止めたときの `cancelled`、行の panic がその行の失敗になること（切り詰め、stack はログ）、止めた一括が走っている行を待ち、ほかの行を始めないこと、エンジンを止めるまでシグナルを持つこと（本物の SIGTERM と、`sup.Stop` の defer が `holdSignals` の中にあることの AST の検査）、説明書の表が全てのコード（ソースから読む）を挙げること、ワークスペースの誤りのコード、`serve.Options` と既定の選択肢（AST）とログの行き先。`make test-e2e`（模擬エンジン）を通した。移行の前後を `mcpsnap` v0.1.6 で比べた（前は v0.8.0、後は `dist/` のバイナリ。どちらも HOME を切り離し、`/version` だけに答える模擬エンジンを外部モードで使った）。
8. **依存**: `github.com/nlink-jp/mcptool` v0.1.6 を足す。`github.com/nlink-jp/mcp` は v0.4.0 になる。
9. **版**: minor を上げる（v0.9.0）。

## 外から見える変化（mcptool の詳細設計 §5.1 から）

- 引数の誤りに `details.argument` が入る。必須の欠けは `missing_argument`、空は `invalid_arguments` になる（3 の表）。大文字小文字の違う名前を断る。
- サーバが止めた一括は `cancelled` になる（`failed` だった）。生きている一括は 128 までで、超えると `too_many_jobs`。
- `<`・`>`・`&` は逃がさずに届く（`\u003c`・`\u003e`・`\u0026` ではなく、そのまま）。値は同じ。
- 書き出せない結果とコードを持たない誤りは `internal_error` になる。
- ワークスペースのファイルを開けない・書けない・無い誤りは `workspace_failed` になる（コードが無かった）。
- 説明書の誤りの表に `invalid_arguments`・`missing_argument`・`ffmpeg_failed`・`workspace_failed`・`too_many_jobs`・`shutting_down`・`internal_error` の行を足す。

`mcpsnap` で見えた差は、引数の誤りの `details.argument` だけである。

## 見つけた不具合（移行で閉じる）

- 大文字小文字の違う名前を受け入れていた。
- サーバが止めた一括を `failed` と記録していた（方針 §2.5）。`cancelled` にした。
- 生きているジョブの数に上限が無かった。128 にした。
- ワークスペースのファイルの誤りにコードが無く、`internal_error` で届いていた。`workspace_failed` にし、無いファイルは `fs.ErrNotExist` のまま（video-studio-mcp の検証で見つかった同じ写しの不具合）。
- 返すのに説明書の表に無いコードがあった（`ffmpeg_failed`・`workspace_failed`）。行を足し、表の試験を `toolerr` のソースから読む形にした。宣言だけで返していなかった `line_not_found` は消した。
- 1 行の panic でプロセスが終わった（行の goroutine に recover が無かった）。その行の失敗にした。
- 止めた直後に枠を取った行が始まることがあった。始めないようにした。
- `check_job` は空の `job_id` を `job_not_found` で答えていた。`invalid_arguments` にした。
- 補足: `cancelled` と `shutting_down` はサーバの終わり（標準入力が閉じた後）にしか起きず、stdio のこのサーバでは読める呼び出しは無い。記録を正しくするために直した。

## Consequences

- `internal/tools` に残るのは、ツール、その検査、一括の合成の進め方（`jobs.go`）だけになる。`internal/toolerr` にはコードの定数だけが残る。
- 作法とジョブの管理の不具合は mcptool で一度直せば、下限を上げたときに届く。

## Alternatives considered

| 案 | 採らない理由 |
|---|---|
| `internal/job` を残す | 写しを残すことになり、取り消しの記録と上限の不具合も残る |
| 一括を待ち行列に並べる（`Runners`） | いまの振る舞い（すぐ始まる）を変える。合成の並列は行の枠で決まっている |

## References

- 組織 ADR-031、nlink-jp/mcptool v0.1.6 `docs/ja/migration.ja.md`
- ADR-0016（プロトコル層）
