# ADR-0016: MCP のプロトコル層を nlink-jp/mcp にする — 新旧両方の時代を話す

| 項目 | 値 |
|-------|-----|
| Status | **Accepted**（2026-11-28） |
| Date | 2026-11-28 |
| Binds | voice-studio-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | 組織 ADR-030（MCP の実装は新旧両方の時代を話し、プロトコル層は nlink-jp/mcp だけから取る）。issue nlink-jp/voice-studio-mcp#4 |

## Context

`internal/mcpserver`・`internal/transport`・`internal/jsonrpc` は、data-toolbox-mcp から移植した手書きの stdio MCP
サーバだった。版は固定の 2024-11-05 で、旧方式（`initialize` の握手）だけを話す。そのため、2026-07-28 版の新方式
専用のクライアントからはつながらない。voice-studio-mcp は家系 C（mcpserver。nlink-jp/mcp の文書 server-migration
§1）に属し、その参照実装は data-toolbox-mcp（同リポの ADR-0013）である。実際の相手の測り直し（2026-11-27、
ADR-030 §7）は asn-lookup の ADR-0001 にある。Claude Code 2.1.311・gem-agent・lagent は、どれも両対応だった。

## Decision

共通の方針（nlink-jp/mcp の `docs/ja/server-migration.ja.md`、v0.3.0）に従う。このリポに当てはまる項目は次のとおり。

1. **外から見える形は変えない（方針 §2）。** *（ADR-0017 で置き換えた、2026-11-29: `internal/mcpserver`・`internal/transport`・`internal/job` は消え、ツールと一括のジョブは nlink-jp/mcptool に載る。`serve.Run` がエンジンより先にジョブを止める。）* `mcpserver.New(name, version, transport, logger)`・`RegisterTool`・
   `Tools`・`SetInstructions`・`RequestMeta`・`WithRequestMeta`・`RawResult`・`ContentBlock` を残し、足すものは
   無い。`Serve(ctx)` は、登録順に `AddTool` してから `ToolServer.Serve` を呼ぶ。ハンドラの値は、これまでと同じ形の
   結果に写す。`req.Meta` は ctx に載せる。
2. **transport（方針 §2）**: `transport.NewStdioTransport(in, out)` は、入出力の入れ物として残す（`In`・`Out`）。
   1 MiB の `bufio.Scanner` と、読み書きの処理は消す。`internal/jsonrpc` は消す。
3. **選択肢（方針 §2）**: `Workers` は 1（呼び出しは 1 つずつ処理していた。エンジンも 1 つのプロセスである）、
   `QueueDepth` は 256。ログは、リポの `internal/logging` が作る slog（stderr か、設定したログファイル）をそのまま渡す。
4. **変わる振る舞い（方針 §4）**:
   - 未知のツールは -32601 から -32602 になる。`ping` には -32601 ではなく `{}` を返す。
   - initialize の前の `tools/*` は -32602 になる。オブジェクトでない `arguments` も -32602 になる。
   - `"id":null` の要求は -32600 になる（これまでは通知として黙っていた）。
   - 1 行の上限は 1 MiB から 16 MiB になる。上限を超えた行は -32600 を返して読み続ける（これまでは止まった）。
     空行には答えなくなる（これまでは -32700）。
   - stdout への書き込みの失敗で止まる（これまではログに出して読み続けた）。
   - ツールの panic には -32603 を返し、サーバは動き続ける（これまではプロセスが終わった）。
   - 版は 2024-11-05 固定から、旧方式の交渉と新方式に変わる。
   - SIGINT・SIGTERM で、読み取りの途中でもサーバの ctx が取り消され、`Serve` はモジュールのシャットダウンの猶予
     （5 秒）のうちに戻る。旧のループは行と行の間でしか ctx を見なかった。そのため、入力を待っている間の信号は
     `signal.NotifyContext` が受け取ったまま、stdin が閉じるまで放っておかれた。管理しているエンジンも、そのときに
     なって初めて回収されていた。いまは信号で回収される。
5. **取り消し（方針 §5）**: `notifications/cancelled` で同期の呼び出し（`synthesize_line`・`register_dictionary`・
   `master`）の ctx が取り消され、送っている途中のエンジンへの要求を捨てるか、動いている ffmpeg を殺す。モジュールは、
   取り消された呼び出しには答えない。`synthesize_script` は、サーバの ctx の下に置いた `Deps.JobCtx` のジョブとして
   動く（下の不具合を参照）ので、それを出した呼び出しを取り消しても止まらない。`Serve` が戻ったら（信号でも、もうどの
   クライアントも結果を受け取れない EOF でも）、ジョブを取り消し、途中の行が終わるまで最大 30 秒待ってからエンジンを
   止める。取り消しの後の書き込みのうち 2 つは、わざと残す。取り消しの前に
   合成し終えた行は、キャッシュの記録とともに書く（次の呼び出しがキャッシュから引ける）。`register_dictionary` は、
   エンジンがすでに受け取った語の記録を書く（記録とエンジンが食い違わない。取り消しの後の語は、エンジンに届かない
   まま、すぐに失敗する）。
6. **依存**: `github.com/nlink-jp/mcp` を足す。
7. **版**: minor を上げる（v0.8.0）。

## 見つけた不具合（別の fix コミットで直した）

- **取り消された `master` が、完成品とクレジットを置いてしまうところだった。** モジュールが呼び出しを取り消すように
  なると、最後のエンコードが終わるところで取り消された `master` は、そのまま `master/<名前>.<形式>` とクレジットの
  ファイルを置いていた。どちらも置く前に ctx を確かめるようにした（server-migration §5）。直す前に落ちる試験つき。
- **一括のジョブが、サーバの ctx の下で動いていなかった。** `Deps.JobCtx` は一度も設定されず、`context.Background()`
  に落ちていた。そのため、信号は動いている `synthesize_script` を取り消さず、管理しているエンジンはその下で止められていた。
  いまは、サーバの ctx の下の ctx を設定し、`Serve` が戻ったら取り消して、`sup.Stop` の前にジョブを待つ（`drainJobs`・
  `job.Manager.Wait`）。
- **取り消されたジョブが、行がまだ動いている間に終わったと記録されていた。** 途中の行を待たずに戻っていた。いまは待つ。
  どちらも試験つき。
- **AGENTS.md と設計文書の依存の一覧に nlink-jp/pathguard が抜けていた。** nlink-jp/mcp とともに挙げた。

## Consequences

- 新方式専用のクライアントからもつながる。旧方式のクライアントには、これまでどおり答える。
- 試験はモジュールの `client` で動かす（`internal/mcpserver`・`internal/tools`・`cmd`）。探りのクライアント 3 種の
  組み合わせと、信号の試験を足した。e2e の土台（`e2e/`・`make test-e2e`）は、握手を自分で書く代わりに、
  モジュールのクライアントでバイナリを開く。

## Alternatives considered

| 案 | 採らない理由 |
|---|---|
| `mcpserver` を消し、ツールを直接モジュールに登録する | ツールと試験の登録の形がすべて変わる。薄い層を残せば、ツールは変わらない |
| 取り消しの直前に合成し終えた行を捨てる | キャッシュの記録つきの、正しく完全な行である。残せば、次の呼び出しで合成し直さずに済む |

## References

- 組織 ADR-030、ADR-025
- nlink-jp/mcp v0.3.0: `docs/ja/server-migration.ja.md`
- data-toolbox-mcp ADR-0013（家系 C の参照実装）
- asn-lookup ADR-0001（実際の相手の測り直し）
- issue nlink-jp/voice-studio-mcp#4
