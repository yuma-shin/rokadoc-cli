# rokadoc-cli

rokadoc の API をターミナルから操作する Go 製の CLI です。文書変換、検索、RAG、Agent Flow をコマンドから実行できます。Windows、macOS、Linux の x86-64 と ARM64 に対応し、GitHub Copilot CLI、Claude Code、Codex で使える `rokadoc` Skill を同梱しています。

## rokadoc とは

rokadoc は、PDF や Office ファイルなどを解析し、本文や図表を AI が扱いやすい形に整理するドキュメント AI サービスです。変換した資料を検索し、検索結果を根拠に質問へ回答する RAG（検索拡張生成）を利用できます。 [rokadoc 公式製品ページ](https://rokadoc.ntt.com/) · [公式ユーザーガイド](https://docs.rokadoc.ntt.com/docs/guide)

## インストールと認証

以下のいずれかの方法でインストールします。インストーラーは最新のリリースを HTTPS で取得し、`SHA256SUMS` で SHA-256 を検証してから配置します。

**Windows (PowerShell)**

```powershell
irm https://raw.githubusercontent.com/yuma-shin/rokadoc-cli/main/install.ps1 | iex
```

`%LOCALAPPDATA%\rokadoc-cli\bin\rokadoc-cli.exe` に配置し、ユーザー環境変数 `Path` と現在のセッションに自動で追加します。

**macOS・Linux (Homebrew)**

```sh
brew install yuma-shin/tap/rokadoc-cli
```

**macOS・Linux (Shell)**

```sh
curl -fsSL https://raw.githubusercontent.com/yuma-shin/rokadoc-cli/main/install.sh | sh
```

`~/.local/bin/rokadoc-cli`（`XDG_DATA_HOME` を絶対パスで設定している場合は `$XDG_DATA_HOME/rokadoc-cli/bin/rokadoc-cli`）に配置し、未登録であれば利用中シェルの設定ファイルへ `PATH` を追記します。

- 特定バージョンを指定する場合は環境変数 `ROKADOC_VERSION=1.0.0` を設定して実行します。`PATH` の自動追記を抑止する場合は `ROKADOC_NO_MODIFY_PATH=1` を指定します。
- 手動で導入する場合は、[GitHub Releases](https://github.com/yuma-shin/rokadoc-cli/releases) の **Assets** から OS と CPU に合うパッケージ（Windows は ZIP、macOS と Linux は tar.gz）を取得し、Assets の `SHA256SUMS` で検証したうえで `rokadoc-cli`（Windows は `rokadoc-cli.exe`）を `PATH` の通ったディレクトリに置きます。

```text
rokadoc-cli auth login
rokadoc-cli auth status
```

`auth login` は API キーと Base URL の両方を、入力を表示しない対話プロンプトで受け取ります。Base URL を空欄にすると公式の `https://api.rokadoc.ntt.com` を保存します。再度ログインすると保存済みの組み合わせを更新します。`auth status` はローカルの保存状態を確認します。`auth logout` でローカルの登録を削除できます。API キーの発行・無効化は rokadoc の管理画面で行います。 [API キーの発行・管理](https://docs.rokadoc.ntt.com/docs/api/api-key)

| OS | 保存先と動作条件 |
| --- | --- |
| Windows | 現在のユーザーの資格情報マネージャー |
| macOS | ユーザーの Keychain |
| Linux | ユーザーの D-Bus セッション上で利用できる Secret Service。GNOME Keyring などを起動し、コレクションをアンロックしてください。 |

CLI は HTTPS と既定の証明書検証を使用し、接続先へのリダイレクトを拒否します。環境変数による HTTP プロキシ設定を使わず直接接続します。HTTP エラー時の標準エラー出力はステータスなどに限定します。API の成功レスポンスには文書やチャットの内容が含まれるため、出力先を選ぶ際はアクセス権を確認してください。

## 使い方

```text
rokadoc-cli --help
rokadoc-cli spaces list
rokadoc-cli spaces id --name "設計"
rokadoc-cli search query --space-name "設計" --query "message=利用手順" --query "search_top_k=3"
rokadoc-cli conversion create --space-name "設計" --file "upload_file=sample.pdf"
rokadoc-cli conversion status --space-name "設計" --conversion-id CONVERSION_ID
rokadoc-cli conversion document --space-name "設計" --conversion-id CONVERSION_ID
rokadoc-cli conversion pdf --space-name "設計" --conversion-id CONVERSION_ID --output sample.pdf
```

- `--space-id` と `--space-name` はどちらか一方を指定します。名前は完全一致で照合します。同名のスペースが複数ある場合は一覧から `space_id` を選びます。スペースの指定方法は API に合わせてクエリ、フォーム、ヘッダー、パスを使い分けます。
- パラメータ名は API リファレンスの表記を使います。`--query KEY=VALUE` はクエリ、`--form KEY=VALUE` は multipart のテキスト項目、`--file KEY=PATH` は multipart の添付ファイルです。配列は同じキーを繰り返します。例として `--query tags_filter=設計 --query tags_filter=運用` でタグを 2 件送れます。
- `--query-file KEY=PATH` と `--form-file KEY=PATH` は値をファイルから読み取ります。改行を含む本文や、コマンド履歴に入れたくない検索文に使えます。`--query-file` と `--flow-json` の入力上限は 16 MiB です。
- レスポンスは標準出力に書き出します。ダウンロードでは `--output PATH` または標準出力を明示する `--output -` が必要です。既存のファイルは上書きせず、ダウンロードが失敗した場合は今回作成した出力ファイルを削除します。JPEG の代わりに「切り出し画像なし」を示す JSON が返った場合も失敗として扱います。
- `--timeout 5m` のように操作全体の制限時間を変更できます。通常は 2 分、multipart の操作は 10 分です。`knowledge update` では現在の値を含めて `title` と `content` の両方を指定します。意図的に空にする場合は `--form title=` のように指定します。

### 対応 API

各コマンドの `--help` で HTTP メソッド、パス、使用できるオプションを確認できます。公開されている REST API と、参考 MCP サーバーで確認したスペース一覧 API を呼び出せます。 [rokadoc API リファレンス](https://docs.rokadoc.ntt.com/docs/api/) · [参考 MCP サーバー](https://github.com/yuma-shin/rokadoc-mcp-server)

| 操作 | コマンド |
| --- | --- |
| スペース一覧・ID の解決 | `spaces list`、`spaces id --name NAME` |
| 変換ジョブ | `conversion create`、`list`、`status`、`document`、`pdf`、`jpeg`、`delete` |
| 変換タグ | `tag list`、`add`、`delete` |
| ストレージ使用量 | `storage usage` |
| 検索・RAG | `search query`、`rag` |
| チャット履歴・フィードバック | `chat list`、`get`、`update`、`feedback` |
| 独自知識 | `knowledge list`、`create`、`update`、`delete` |
| ワークフロープリセット | `workflow list`、`list-space`、`get` |
| Agent Flow の実行・ファイル取得 | `workflow run`、`attachment`、`export` |

### Agent Flow

`workflow get --preset-id PRESET_ID` で取得した `agent_nodes` と `edges` を使い、`message` などを加えた JSON オブジェクトを `workflow run --flow-json flow.json` に渡します。CLI が multipart の `encoded_flow` に変換し、SSE を逐次出力します。入力待ちの `interrupt` から再開するときは、同じ `chatlog_id` を `--form chatlog_id=CHATLOG_ID` で指定します。ファイルは `workflow attachment` または `workflow export` で取得できます。 [Agent Flow 実行 API](https://docs.rokadoc.ntt.com/docs/api/rokadoc-agent-api/agentflow)

## Skill プラグインのインストール

利用するクライアントの標準コマンドで、リモートリポジトリをマーケットプレイスとして登録してから `rokadoc` プラグインを導入します。

| クライアント | マーケットプレイス登録 | プラグイン導入 |
| --- | --- | --- |
| GitHub Copilot CLI | `copilot plugin marketplace add yuma-shin/rokadoc-cli` | `copilot plugin install rokadoc@rokadoc-tools` |
| Claude Code | `claude plugin marketplace add yuma-shin/rokadoc-cli` | `claude plugin install rokadoc@rokadoc-tools` |
| Codex | `codex plugin marketplace add yuma-shin/rokadoc-cli` | `codex plugin add rokadoc@rokadoc-tools` |

GitHub Copilot CLI では、マーケットプレイスを登録せずにリモートリポジトリからプラグイン単体を直接インストールすることもできます（公式ではマーケットプレイス経由の導入が推奨されており、直接インストールは非推奨扱いです）。

```text
copilot plugin install yuma-shin/rokadoc-cli:plugins/rokadoc
```

新しいセッションで rokadoc の検索などを依頼すると、Skill が `rokadoc-cli` を確認します。既存の CLI があれば再利用します。未導入の場合は、Skill に同梱した PowerShell またはシェルスクリプトが対応するバージョンの配布パッケージを GitHub Releases から HTTPS で取得し、SHA-256 を照合してからユーザー領域にインストールします。

保存先は Windows で `%LOCALAPPDATA%\rokadoc-cli\bin\rokadoc-cli.exe`、macOS・Linux で `~/.local/bin/rokadoc-cli` です。macOS・Linux で `XDG_DATA_HOME` を絶対パスに設定している場合は、その配下の `rokadoc-cli/bin/rokadoc-cli` に保存します。初回の rokadoc 認証は、Skill が案内する `auth login` を対話端末で実行します。

ソースからのビルド、テスト、リリースの手順は [開発者向けマニュアル](README_DEVELOPER.md) を参照してください。

## ライセンス

rokadoc-cli と同梱の Skill プラグインは [MIT ライセンス](LICENSE) で配布します。配布アーカイブには `LICENSE` と、依存ソフトウェアのライセンス表示をまとめた `THIRD-PARTY-NOTICES.txt` が含まれます。
