# rokadoc-cli

Go 製の rokadoc CLI です。Windows、macOS、Linux の x86-64 と ARM64 に対応します。付属のプラグインには、GitHub Copilot CLI、Claude Code、Codex で共通に使える `rokadoc` Skill が入っています。

## インストールと認証

[GitHub Releases](https://github.com/yuma-shin/rokadoc-cli/releases) の **Assets** から、OS と CPU に合うパッケージを選びます。Windows は ZIP、macOS と Linux は tar.gz です。展開した `rokadoc-cli`（Windows は `rokadoc-cli.exe`）を `PATH` の通ったディレクトリに置きます。Assets の `SHA256SUMS` でパッケージを検証でき、ライセンス表示は各パッケージに含まれます。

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
- `--query-file KEY=PATH` と `--form-file KEY=PATH` は値をファイルから読み取ります。改行を含む本文や、コマンド履歴に入れたくない検索文に使えます。`--query-file`、`--flow-json`、`--args-file` の入力上限は 16 MiB です。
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
| 公式 MCP サーバーのツール | `mcp tools`、`mcp call` |

### Agent Flow と公式 MCP

`workflow get --preset-id PRESET_ID` で取得した `agent_nodes` と `edges` を使い、`message` などを加えた JSON オブジェクトを `workflow run --flow-json flow.json` に渡します。CLI が multipart の `encoded_flow` に変換し、SSE を逐次出力します。入力待ちの `interrupt` から再開するときは、同じ `chatlog_id` を `--form chatlog_id=CHATLOG_ID` で指定します。ファイルは `workflow attachment` または `workflow export` で取得できます。 [Agent Flow 実行 API](https://docs.rokadoc.ntt.com/docs/api/rokadoc-agent-api/agentflow)

フォルダ、テーブル、通知など、公式の MCP サーバーが公開する操作は、実行時にツールとスキーマを取得できます。読み取り専用の注釈がないツールを呼び出すときは `--allow-write` が必要です。`--space-id` または `--space-name` でスペース専用の MCP エンドポイントを選べます。 [rokadoc 公式 MCP サーバー](https://docs.rokadoc.ntt.com/docs/api/rokadoc-mcp)

```text
rokadoc-cli mcp tools --space-name "設計"
rokadoc-cli mcp call --space-name "設計" --tool list_folders
rokadoc-cli mcp call --tool TOOL_NAME --args-file arguments.json --allow-write
```

## Skill プラグインのインストール

認証済みのバイナリを `PATH` に置いたうえで、このディレクトリを起点に、利用する CLI のコマンドを実行します。インストール後は新しいセッションを開き、「rokadoc の設計スペースで利用手順を探して」のように依頼できます。

**GitHub Copilot CLI** · [プラグインのコマンドリファレンス](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-plugin-reference)

```text
copilot plugin marketplace add ./
copilot plugin install rokadoc@rokadoc-tools
```

**Claude Code** · [プラグインのインストールと管理](https://code.claude.com/docs/en/plugins/install)

```text
claude plugin marketplace add ./
claude plugin install rokadoc@rokadoc-tools
```

**Codex** · [ローカルマーケットプレイスの構成](https://developers.openai.com/plugins/build/plugins)

```text
codex plugin marketplace add ./
codex plugin add rokadoc@rokadoc-tools
```

対話 UI からインストールする場合は、マーケットプレイスを追加した後、Codex CLI の `/plugins` で `rokadoc-tools` の `rokadoc` を選びます。

## ソースからビルド

Go 1.27.1 以降で実行します。クロスビルドに C コンパイラは不要です。

```text
go test ./...
go vet ./...
go run ./internal/release
```

`dist/` に 6 種類のバイナリ、`SHA256SUMS`、`THIRD-PARTY-NOTICES.txt` が生成されます。`dist/packages/` には OS・CPU 別の配布用アーカイブと、そのチェックサムが生成されます。

## 仕様テストとリリース

`go test -count=1 ./...` は CLI をサブプロセスで起動し、ローカルの HTTPS サーバーで REST API のメソッド、パス、認証、パラメータの形式を検証します。標準出力、終了コード、ダウンロード失敗時のファイル保護、SSE の終端、および公式 MCP の呼び出しも確認します。テスト用の接続先と資格情報を使うため、rokadoc アカウントや OS キーリングの設定は不要です。

GitHub Actions は PR、`main` や `v*` タグへのプッシュ、リリース公開時に Windows・macOS・Linux 上のテストと `go vet` を実行します。成功すると全6種類の配布パッケージとチェックサムを Actions のアーティファクトに保存します。

- GitHub の Releases 画面でリリースを公開すると、そのタグをビルドして公開済みリリースの **Assets** にパッケージと `SHA256SUMS` を追加します。プレリリースの公開も対象です。
- `v*` タグをプッシュすると、パッケージ付きのリリースを自動公開します。該当タグにドラフトがある場合も、パッケージの添付後に公開します。タグは `rokadoc-cli version` の出力に `v` を付けた値にします。たとえば `0.1.0` のタグは `v0.1.0` です。タグのプッシュとリリース公開が重なった場合は、同じファイルを照合したうえで不足分だけを追加します。

[Immutable releases](https://docs.github.com/en/repositories/releasing-projects-on-github/immutable-releases) が有効な場合は、タグのプッシュでリリースを作成してください。GitHub がリリースを固定する前にパッケージを添付できます。
