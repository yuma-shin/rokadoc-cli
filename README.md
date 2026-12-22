# rokadoc-cli

rokadoc の API をターミナルから操作する Go 製の CLI です。文書変換、検索、RAG、Agent Flow をコマンドから実行できます。Windows、macOS、Linux の x86-64 と ARM64 に対応し、GitHub Copilot CLI、Claude Code、Codex で使える `rokadoc` Skill を同梱しています。Claude Desktop や Cowork からは、ローカルの MCP サーバーとして利用できます。

## rokadoc とは

rokadoc は、PDF や Office ファイルなどを解析し、本文や図表を AI が扱いやすい形に整理するドキュメント AI サービスです。変換した資料を検索し、検索結果を根拠に質問へ回答する RAG（検索拡張生成）を利用できます。 [rokadoc 公式製品ページ](https://rokadoc.ntt.com/) · [公式ユーザーガイド](https://docs.rokadoc.ntt.com/docs/guide)

## インストールと認証

### クイックインストール

> [!IMPORTANT]
> 以下のワンライナーは `main` ブランチから取得したスクリプトを直接実行します。インストーラーは配布パッケージを `SHA256SUMS` と照合しますが、スクリプト自体は実行前に検証しません。配布元を信頼できる場合に限って使用してください。スクリプトも確認する場合は[検証付きインストール](#検証付きインストール)を選んでください。

**Windows（PowerShell）**

```powershell
irm https://raw.githubusercontent.com/yuma-shin/rokadoc-cli/main/install.ps1 | iex
```

**macOS・Linux（Shell）**

```sh
curl -fsSL https://raw.githubusercontent.com/yuma-shin/rokadoc-cli/main/install.sh | sh
```

既定では最新リリースをインストールします。`ROKADOC_VERSION` で配布パッケージのバージョンを指定しても、上記のスクリプトは `main` から取得します。

**macOS・Linux（Homebrew）**

```sh
brew install yuma-shin/tap/rokadoc-cli
```

### 検証付きインストール

対象のリリースタグ（`v` から始まる版）とスクリプトの SHA-256 を用意します。[Publish の実行履歴](https://github.com/yuma-shin/rokadoc-cli/actions/workflows/publish.yml) で対象タグとコミットに対応する成功した実行を開き、概要の **Installer SHA-256** から OS に合う値を取得します。配布元自体の信頼性を確認するには、別経路で承認されたハッシュと照合してください。ハッシュを確認できない旧版は[手動インストール](#手動インストール)を利用してください。

以下の手順では、指定したタグのスクリプトを一時ファイルに保存し、ハッシュが一致したら内容を表示します。内容を確認して `y` を入力すると、同じ版の配布パッケージを取得し、`SHA256SUMS` と照合してから配置します。

**Windows (PowerShell)**

```powershell
& {
    $ErrorActionPreference = 'Stop'
    $tag = Read-Host 'Release tag'
    $expected = Read-Host 'SHA-256 of install.ps1'
    if ($tag -cnotmatch '\Av[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?\z' -or
        $expected -notmatch '\A[0-9a-f]{64}\z') { throw 'Invalid tag or digest' }
    $scriptPath = Join-Path ([IO.Path]::GetTempPath()) ("rokadoc-" + [guid]::NewGuid() + ".ps1")
    curl.exe -q --proto '=https' --proto-redir '=https' -fsSL -o $scriptPath "https://raw.githubusercontent.com/yuma-shin/rokadoc-cli/$tag/install.ps1"
    if ($LASTEXITCODE -ne 0) { throw 'Download failed' }
    if ((Get-FileHash -LiteralPath $scriptPath -Algorithm SHA256).Hash -ne $expected) { throw 'SHA-256 mismatch' }
    Get-Content -LiteralPath $scriptPath
    if ((Read-Host 'Run this installer? [y/N]') -ne 'y') { return }
    $previous = $env:ROKADOC_VERSION
    try {
        $env:ROKADOC_VERSION = $tag
        & $scriptPath
    } finally { $env:ROKADOC_VERSION = $previous }
}
```

**macOS・Linux (Shell)**

```sh
(
  set -eu
  printf 'Release tag: '
  IFS= read -r tag
  printf 'SHA-256 of install.sh: '
  IFS= read -r expected
  printf '%s\n' "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' || exit 1
  script=$(mktemp)
  curl -q --proto '=https' --proto-redir '=https' -fsSL -o "$script" "https://raw.githubusercontent.com/yuma-shin/rokadoc-cli/$tag/install.sh"
  if command -v sha256sum >/dev/null 2>&1; then
    digest=$(sha256sum < "$script")
  else
    digest=$(shasum -a 256 < "$script")
  fi
  [ "${digest%% *}" = "$expected" ] || { echo 'SHA-256 mismatch' >&2; exit 1; }
  cat "$script"
  printf 'Run this installer? [y/N] '
  IFS= read -r answer
  [ "$answer" = y ] || exit 0
  ROKADOC_VERSION="$tag" sh "$script"
)
```

### インストーラーの配置先と設定

PowerShell・Shell のどちらの手順でも、Windows は `%LOCALAPPDATA%\rokadoc-cli\bin`、macOS と Linux は `~/.local/bin` に配置します。`XDG_DATA_HOME` を絶対パスで設定している場合、macOS と Linux では `$XDG_DATA_HOME/rokadoc-cli/bin` に配置します。`PATH` の自動更新を抑止するには `ROKADOC_NO_MODIFY_PATH=1` を指定します。

### 手動インストール

1. [GitHub Releases](https://github.com/yuma-shin/rokadoc-cli/releases) で対象バージョンを選び、**Assets** から OS と CPU に合うパッケージ（Windows は ZIP、macOS と Linux は tar.gz）と `SHA256SUMS` を取得します。
2. パッケージの SHA-256 を、同じリリースの `SHA256SUMS` にある該当ファイル名の値と照合します。Windows は PowerShell の `Get-FileHash -Algorithm SHA256`、macOS は `shasum -a 256`、Linux は `sha256sum` に、ダウンロードしたパッケージのパスを渡します。
3. 一致したら展開し、`rokadoc-cli`（Windows は `rokadoc-cli.exe`）を `PATH` に含まれるディレクトリに置きます。`rokadoc-cli --version` で導入したバージョンを確認できます。

### 認証

```text
rokadoc-cli auth login
rokadoc-cli auth status
```

`auth login` は `--method` を省略すると API キーで認証します。API キーと Base URL の両方を、入力を表示しない対話プロンプトで受け取ります。Base URL を空欄にすると公式の `https://api.rokadoc.ntt.com` を保存します。再度ログインすると保存済みの組み合わせを更新します。`auth status` はローカルの保存状態を確認します。`auth logout` でローカルの登録を削除できます。API キーの発行・無効化は rokadoc の管理画面で行います。 [API キーの発行・管理](https://docs.rokadoc.ntt.com/docs/api/api-key)

| OS | 保存先と動作条件 |
| --- | --- |
| Windows | 現在のユーザーの資格情報マネージャー |
| macOS | ユーザーの Keychain |
| Linux | ユーザーの D-Bus セッション上で利用できる Secret Service。GNOME Keyring などを起動し、コレクションをアンロックしてください。 |

#### OIDC（エンタープライズ版）

Microsoft Entra ID などの IdP と OIDC で連携したエンタープライズ環境では、API キーの代わりに IdP へサインインして取得したアクセストークンを `Authorization: Bearer` ヘッダーで送ります。Base URL、発行者（Issuer）、クライアント ID、スコープは環境の管理者に確認してください。

```text
rokadoc-cli auth login --method oidc
rokadoc-cli auth login --method oidc --device-code
rokadoc-cli auth login --method oidc --base-url https://rokadoc.example.com \
  --issuer https://login.microsoftonline.com/TENANT_ID/v2.0 \
  --client-id CLIENT_ID --scope api://APP_ID_URI/user_impersonation
```

- 既定では PKCE 付き認可コードフローを使い、ブラウザーでサインインした結果を `http://localhost:<空きポート>` で受け取ります。ブラウザーが開かない場合は、標準エラー出力に表示した URL を開いてください。`--device-code` を指定すると Device Code フローを使い、表示された URL とコードを別の端末で入力してサインインします。
- フラグで指定しなかった設定は端末で入力を求めます。端末がない場合は入力を待たずに終了コード `1` で終了します。`--timeout`（既定 5 分）は入力後のサインイン全体の制限時間です。
- 発行者の `/.well-known/openid-configuration` を取得し、記載された発行者が指定値と一致し、各エンドポイントが HTTPS であることを確認します。Entra ID では発行者にテナント ID を含む `https://login.microsoftonline.com/TENANT_ID/v2.0` を指定します。
- リフレッシュトークンを受け取るため、スコープに `offline_access` を自動で加えます。アクセストークンとリフレッシュトークンは OS の資格情報ストアに保存します。Windows の資格情報マネージャーの 1 項目あたりの上限に収めるため、複数の項目に分けて保存します。トークンは取得時の Base URL と IdP の設定に結び付けます。保存済みの設定と一致しないトークンは送信せず、再ログインを求めます。アクセストークンの期限が近い場合は、API の呼び出し前にリフレッシュトークンで更新します。リフレッシュトークンがない場合は、アクセストークンを期限まで使います。更新が拒否された場合は、再度 `auth login --method oidc` を実行してください。
- `auth status` は認証方式（`api-key` または `oidc`）を 2 行目に表示します。`auth logout` はローカルのトークンも削除しますが、IdP 側のセッションやトークンは失効させません。
- Entra ID のアプリ登録は、パブリッククライアントとして「モバイル アプリケーションとデスクトップ アプリケーション」のリダイレクト URI に `http://localhost` を登録します。Device Code フローを使う場合は「パブリック クライアント フローを許可する」を有効にします。クライアントシークレットは使いません。

CLI は HTTPS と既定の証明書検証を使用し、接続先へのリダイレクトを拒否します。既定では環境変数のプロキシ設定を使わず直接接続します。OIDC の IdP への通信も同様です。プロキシを使う場合は[プロキシ経由の接続](#プロキシ経由の接続)を参照してください。HTTP エラー時の標準エラー出力はステータスなどに限定します。Go の HTTP/2 デバッグログには認証ヘッダーが含まれるため、`GODEBUG` に `http2debug=1` または `http2debug=2` が含まれる場合、API コマンドは資格情報を読み出す前に終了コード `1` で停止します。該当設定を取り除いてから再実行してください。認証情報や実在の個人情報を含む文書・検索結果・回答などは、この CLI で扱わないでください。利用前に対象データとアクセス権を確認してください。

### プロキシ経由の接続

社内ネットワークなどでプロキシが必要な場合は、`ROKADOC_USE_PROXY=1` を設定してプロキシの利用を明示します。この設定がない場合、`HTTPS_PROXY` が設定されていても直接接続します。

```text
# macOS・Linux
export ROKADOC_USE_PROXY=1
export HTTPS_PROXY=http://proxy.example.com:8080
export NO_PROXY=.internal.example.com

# Windows（PowerShell）
$env:ROKADOC_USE_PROXY = "1"
$env:HTTPS_PROXY = "http://proxy.example.com:8080"
```

- `ROKADOC_USE_PROXY=1` のとき、rokadoc API と OIDC の IdP への通信に `HTTPS_PROXY` と `NO_PROXY`（小文字の `https_proxy`、`no_proxy` も可）を適用します。`HTTPS_PROXY` が未設定の場合や `NO_PROXY` に該当する接続先、`localhost` とループバックアドレスには直接接続します。OIDC のサインイン結果を受け取る `http://localhost` とブラウザーの通信は、この設定の対象外です。
- `ROKADOC_USE_PROXY` は `1`、`0`、未設定のいずれかです。それ以外の値の場合、ヘルプとバージョン表示を除くコマンドは資格情報を読み出す前に終了コード `2` で停止します。
- `HTTPS_PROXY` には `http://` または `https://` のプロキシを指定します。スキームを省略すると `http://` とみなします。SOCKS プロキシ、PAC ファイル、NTLM・Kerberos によるプロキシ認証には対応しません。不正な値の場合は、値を表示せずに終了コード `1` で停止します。
- プロキシの Basic 認証が必要な場合は `http://USER:PASSWORD@proxy.example.com:8080` の形式で指定します。認証情報はプロキシへの接続要求にのみ使い、CLI の出力やエラーには表示しません。`http://` のプロキシには認証情報が暗号化されずに送られます。シェルの履歴やスクリプトに残さないよう注意してください。
- rokadoc との通信はプロキシを経由する TLS トンネルで暗号化され、証明書の検証も無効にしません。TLS インスペクションを行うプロキシ（Zscaler など）では、プロキシ側のルート証明書を OS の信頼ストアに登録してください。Windows と macOS は OS の証明書検証を使います。Linux はシステムの CA ストアを使い、別のファイルを使う場合は `SSL_CERT_FILE` または `SSL_CERT_DIR` を指定します。TLS インスペクションを行うプロキシには、API キー、アクセストークン、送受信する内容が見えます。利用は組織が承認したプロキシに限ってください。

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

- スペースを指定する場合は `--space-id` と `--space-name` のどちらか一方を 1 回だけ指定します。明示的な空値・空白だけの値・重複・API が受け付ける場所以外への `space_id` 指定は、送信前に終了コード `2` で拒否します。省略時には API の既定の保存先・検索範囲が使われます。名前は完全一致で照合します。同名のスペースが複数ある場合は一覧から `space_id` を選びます。スペースの指定方法は API に合わせてクエリ、フォーム、ヘッダー、パスを使い分けます。
- パラメータ名は API リファレンスの表記を使います。`--query KEY=VALUE` はクエリ、`--form KEY=VALUE` は multipart のテキスト項目、`--file KEY=PATH` は multipart の添付ファイルです。配列は同じキーを繰り返します。例として `--query tags_filter=設計 --query tags_filter=運用` でタグを 2 件送れます。
- `--query-file KEY=PATH` と `--form-file KEY=PATH` は値をファイルから読み取ります。改行を含む本文や、コマンド履歴に入れたくない検索文に使えます。同じキーの直接入力とファイル入力は指定順に送ります。クエリ全体は URL エンコード後で 16 MiB までです。キー、区切り、クエリに追加される `space_id` を含みます。サーバー側でさらに小さな制限が適用されることがあります。`--flow-json` の入力上限は 16 MiB です。
- レスポンスと明示的に要求したヘルプは標準出力に、引数エラーなどの診断は標準エラー出力に書き出します。終了コードは成功時 `0`、実行失敗時 `1`、引数エラー時 `2` です。端末に直接表示するときは、制御文字などを `\x1b` のように見える文字列にします。パイプ、リダイレクト、`--output PATH` では従来の出力形式を使います。ダウンロードは `--output PATH` で保存するか、標準出力をパイプやファイルに接続して `--output -` を指定します。ダウンロードは HTTP 200 の完全な応答を要求し、部分応答を拒否します。既存のファイルは上書きせず、失敗時は今回作成した出力ファイルを削除します。JPEG の代わりに「切り出し画像なし」を示す JSON が返った場合も失敗として扱います。
- `--timeout 5m` のように操作全体の制限時間を変更できます。通常は 2 分、multipart の操作は 10 分です。資格情報の読み出し、スペースの検索、応答ヘッダーの待機、本文の転送、標準出力への書き込みに同じ期限を使います。OS が中断できないファイル操作は完了後に期限を確認し、失敗時に途中ファイルを削除します。`knowledge update` では現在の値を含めて `title` と `content` の両方を指定します。意図的に空にする場合は `--form title=` のように指定します。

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
| ローカル MCP サーバー | `mcp serve` |

### Agent Flow

`workflow get --preset-id PRESET_ID` で取得した `agent_nodes` と `edges` を使い、`message` などを加えた JSON オブジェクトを `workflow run --flow-json flow.json` に渡します。CLI が multipart の `encoded_flow` に変換し、SSE を逐次出力します。解析時は先頭の UTF-8 BOM と LF・CRLF・CR の改行に対応し、パイプやファイルには元の改行と BOM を保持します。1 行または 1 イベントが 16 MiB を超える場合は失敗します。入力待ちの `interrupt` から再開するときは、同じ `chatlog_id` を `--form chatlog_id=CHATLOG_ID` で指定します。ファイルは `workflow attachment` または `workflow export` で取得できます。 [Agent Flow 実行 API](https://docs.rokadoc.ntt.com/docs/api/rokadoc-agent-api/agentflow)

## Claude Desktop・Cowork での利用（MCP）

`rokadoc-cli mcp serve` は、CLI の操作を MCP のツールとして提供するローカルサーバーです。Claude Desktop が利用者の PC 上で起動し、標準入出力で通信します。ネットワークの待ち受けポートは開きません。登録すると、Claude Desktop のチャットと Cowork から使えます。

先に [CLI をインストール](#インストールと認証)し、端末で `rokadoc-cli auth login` を実行してください。MCP サーバーは OS の資格情報ストアに保存した認証情報を使うため、Claude の設定に API キーを書く必要はありません。

### 拡張ファイル（.mcpb）で導入する

1. [GitHub Releases](https://github.com/yuma-shin/rokadoc-cli/releases) の **Assets** から、OS と CPU に合う `.mcpb` と `SHA256SUMS` を取得します。Windows は `rokadoc-cli-windows-amd64.mcpb` または `rokadoc-cli-windows-arm64.mcpb`、macOS は `rokadoc-cli-darwin-arm64.mcpb`（Apple シリコン）または `rokadoc-cli-darwin-amd64.mcpb`（Intel）です。
2. [手動インストール](#手動インストール)と同じ方法で SHA-256 を照合します。
3. ファイルをダブルクリックするか、Claude Desktop の設定の **Extensions** からインストールします。

`.mcpb` には CLI の実行ファイルが含まれますが、`PATH` には追加されません。`auth login` には別途インストールした CLI を使います。更新するときは、新しい版の `.mcpb` をインストールしてください。組織の設定で拡張の導入が制限されている場合は、次の方法を使うか管理者に確認してください。

### 設定ファイル（JSON）で登録する

`.mcpb` を使わず、インストール済みの CLI を `claude_desktop_config.json` に登録する方法です。`.mcpb` と両方を設定すると同じツールが重複するため、どちらか一方だけを使ってください。

1. `rokadoc-cli mcp serve --help` を実行し、使い方が表示されることを確認します。`unknown command` と表示された場合は、CLI を MCP に対応した版へ更新します。
2. CLI の絶対パスを調べます。Windows（PowerShell）は `(Get-Command rokadoc-cli).Source`、macOS は `command -v rokadoc-cli` を実行します。
3. Claude Desktop の **Settings** → **Developer** → **Edit Config** で設定ファイルを開きます。直接開く場合の場所は次のとおりです。

   | OS | 設定ファイル |
   | --- | --- |
   | Windows | `%APPDATA%\Claude\claude_desktop_config.json` |
   | Windows（上記にない場合） | `%LOCALAPPDATA%\Packages\Claude_*\LocalCache\Roaming\Claude\claude_desktop_config.json`（`*` は環境ごとの文字列） |
   | macOS | `~/Library/Application Support/Claude/claude_desktop_config.json` |

4. 次の例を参考に `rokadoc` の項目を追加し、`command` を手順 2 のパスに置き換えて保存します。
5. Claude Desktop を完全に終了してから起動し直します。

**Windows**（JSON では `\` を `\\` と書きます）

```json
{
  "mcpServers": {
    "rokadoc": {
      "command": "C:\\Users\\USERNAME\\AppData\\Local\\rokadoc-cli\\bin\\rokadoc-cli.exe",
      "args": ["mcp", "serve"]
    }
  }
}
```

**macOS**（`~` や `$HOME` は使わず、絶対パスを書きます）

```json
{
  "mcpServers": {
    "rokadoc": {
      "command": "/Users/USERNAME/.local/bin/rokadoc-cli",
      "args": ["mcp", "serve"]
    }
  }
}
```

**ほかの設定がある場合**は、既存の項目を残し、`mcpServers` の中に `rokadoc` だけを加えます。項目の間にはカンマが必要です。

```json
{
  "mcpServers": {
    "existing-server": {
      "command": "C:\\path\\to\\existing-server.exe"
    },
    "rokadoc": {
      "command": "C:\\Users\\USERNAME\\AppData\\Local\\rokadoc-cli\\bin\\rokadoc-cli.exe",
      "args": ["mcp", "serve"]
    }
  }
}
```

**[プロキシ](#プロキシ経由の接続)が必要な場合**は、`env` で環境変数を渡します。設定ファイルは平文なので、プロキシの認証情報や API キーは書かないでください。

```json
{
  "mcpServers": {
    "rokadoc": {
      "command": "C:\\Users\\USERNAME\\AppData\\Local\\rokadoc-cli\\bin\\rokadoc-cli.exe",
      "args": ["mcp", "serve"],
      "env": {
        "ROKADOC_USE_PROXY": "1",
        "HTTPS_PROXY": "http://proxy.example.com:8080"
      }
    }
  }
}
```

起動後、チャット入力欄の **+** → **Connectors** に `rokadoc` が表示されれば登録できています。表示されない場合は、JSON の書式と `command` のパスを確認してください。エラーは Claude Desktop のログフォルダーにある `mcp.log` と `mcp-server-rokadoc.log` に記録されます。

### ツールの動作

- ツール名はコマンド名の空白とハイフンを `_` に置き換えたものです（例: `search query` は `search_query`）。[対応 API](#対応-api) の全操作と `spaces_id`、`auth_status` を使えます。対話入力が必要な `auth login` と、認証情報を消す `auth logout` は端末で実行します。
- 参照だけのツールには読み取り専用の注釈を、削除・更新・上書きの可能性があるツールと Agent Flow の実行には破壊的操作の注釈を付けています。実行前の確認は Claude 側の設定で行います。アップロード、更新、削除、Agent Flow の実行は、内容を確認してから許可してください。
- `upload_file` と `output_path` には、利用者の PC 上の絶対パスを指定します。Cowork の作業環境内のパスは使えません。ダウンロードは `output_path` に新しいファイルとして保存し、既存のファイルは上書きしません。
- 1 回の応答は 256 KiB までです。超えた場合は途中までの内容と次の `response_offset` を返します。Agent Flow は文字ごとの途中経過を省き、結果のイベントを完了後にまとめて返します。
- 制限時間は CLI の既定値（通常 2 分、multipart の操作は 10 分）です。Claude 側の制限時間がこれより短い場合があります。Agent Flow などが途中で切れたときは、再実行の前にチャット履歴を確認してください。
- 検索結果や文書の内容は Claude に送られます。組織の取扱条件を確認し、認証情報や実在の個人情報を含むデータは扱わないでください。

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
