# rokadoc-cli 開発者向けマニュアル

利用者向けのインストール、認証、コマンドの使い方は [README.md](README.md) を参照してください。

## ローカル開発

Go 1.27.1 以降で実行します。推奨ツールチェーンは `go.mod` に記載しています。クロスビルドに C コンパイラは不要です。

```sh
git clone https://github.com/yuma-shin/rokadoc-cli.git
cd rokadoc-cli
go test -count=1 ./...
go vet ./...
go run ./internal/release
```

`dist/` に 6 種類のバイナリ、`SHA256SUMS`、`LICENSE`、`THIRD-PARTY-NOTICES.txt` が生成されます。`dist/packages/` の配布用アーカイブには、OS・CPU 別のバイナリと両方のライセンス表示が含まれます。同じディレクトリに、Windows・macOS 向けの Claude Desktop 拡張（`.mcpb`、OS・CPU 別に 4 種類）も生成します。拡張のマニフェストは `internal/release/extension.go` で定義します。

## 仕様テストと CI

`go test -count=1 ./...` は CLI をサブプロセスで起動し、ローカル HTTPS サーバーに対する REST のメソッド、パス、認証、パラメータの形式を検証します。標準出力と終了コード、失敗時のファイル保護、SSE の終端、および Skill 由来の CLI インストールの動作も検証します。テストにはローカルのフィクスチャを使います。

`CI` は PR と `main` へのプッシュで Windows・macOS・Linux のテストと `go vet` を実行し、Staticcheck、GoSec、govulncheck、Actionlint でソースとワークフローを検査します。GoSec で適用対象外と確認した検出は、該当箇所にルール ID と根拠を記載します。全ジョブが成功すると、6 種類の配布アーカイブ、4 種類の拡張、チェックサムを Actions のアーティファクトに保存します。公開仕様とテストの対応は [要件一覧](docs/requirements.md) に記載しています。

公開インストーラー（`install.sh`、`install.ps1`）はリポジトリのルートにあります。Skill 用インストーラーと `cli-version.txt` は `plugins/rokadoc/skills/rokadoc/scripts/` に同梱しています。リリース用の GitHub Actions スクリプトは `.github/scripts/` にあり、対応するシェルテストは `tests/release/` から実行できます。

## Renovate の依存関係更新

GitHub リポジトリに [Mend Renovate GitHub App](https://github.com/apps/renovate) をインストールすると、`renovate.json5` が使われます。Renovate が CI の成功を確認してから PR をマージします。プラットフォーム側の自動マージ設定を使わず、Renovate の次回実行時にマージします。 [Renovate の自動マージ仕様](https://docs.renovatebot.com/key-concepts/automerge/)

同一リポジトリの `renovate[bot]` が作成した `renovate/` ブランチの PR が `main` にマージされると、`Release Renovate updates` が対象 PR の最終コミットに対応する `CI` の成功を再確認します。現在のバージョンからマイナーを 1 上げ、パッチを `0` に戻します。たとえば `0.1.3` の次は `0.2.0` です。CLI とプラグインのバージョンを同じコミットで更新し、専用 GitHub App のトークンで `main` と `v*` タグをまとめてプッシュします。新規にタグをプッシュした場合はタグプッシュを契機に `Publish` が自動起動し、リリース準備を再実行して既存のコミット・タグを再利用した場合のみワークフローから `Publish` を起動します。

`main` ブランチを Ruleset で保護する場合、以下の設定が必要です。

- **リリース用 GitHub App**: Repository permissions で **Contents: Read and write** のみを付与した専用 GitHub App を作成してこのリポジトリ（および Homebrew Tap 自動更新を行う場合は `yuma-shin/homebrew-tap`）にインストールします。リポジトリの Variables に `RELEASE_APP_CLIENT_ID`（App の Client ID）、Secrets に `RELEASE_APP_PRIVATE_KEY`（秘密鍵 `.pem`）を登録し、`main`（およびタグ保護を使う場合は `v*` タグ）の Ruleset の Bypass リストにこの App を追加します。
- **Renovate 自動マージ**: `main` に 1 名以上の Approve 必須ルールを設定する場合、Approve 必須の Ruleset の Bypass リストにリポジトリ管理者（Repository admin）と Mend Renovate を追加します。CI 必須チェックを別 Ruleset に分けると、Renovate に Approve のみを免除しつつ CI 通過を GitHub 側でも強制できます。

## リリースとパッケージ公開

`Release` ワークフロー（手動実行）を使うと、バージョン定義 5 ファイルの更新からタグ作成・公開までをまとめて自動実行できます。

- GitHub の **Actions** タブで **Release** を開き、ブランチに `main` を選んだうえで **Run workflow** から対象バージョン（例: `1.0.0`、`1.1.0-rc.1`）または `patch` / `minor` / `major` を指定して実行します。
- 専用 GitHub App のトークンで `plugins/rokadoc/plugin.json`、各クライアント用マニフェスト、`.claude-plugin/marketplace.json`、`plugins/rokadoc/skills/rokadoc/scripts/cli-version.txt` を一括更新し、`main` と `v*` タグをまとめてプッシュします（指定バージョンが現在の `main` と同じ場合はコミットを追加せずタグのみプッシュします）。タグプッシュを契機に `Publish` が 1 回だけ自動起動します。

`Publish` はリリース対象と同じタグで `CI` を呼び出します。3 OS の検証・ビルドに成功してから、6 種類の配布アーカイブ、4 種類の `.mcpb`、`SHA256SUMS` をリリースの **Assets** に添付します。安定版タグ（プレリリースでない `vMAJOR.MINOR.PATCH`）の場合は、続けて `yuma-shin/homebrew-tap` の `Formula/rokadoc-cli.rb` も専用 GitHub App トークンで自動更新します。

- `v*` タグをプッシュした場合は、配布パッケージを添付してリリースを公開します。該当タグにドラフトがある場合は、そのドラフトを使用します。手動でタグを作る場合は、あらかじめ上記 5 ファイルを同じバージョンにそろえてからタグを作成します。
- 手動の `Release` は既存タグを拒否します。公開だけを再試行するときは `patch` などの採番を繰り返すと別のリリースになるので、`gh workflow run publish.yml --ref v1.0.0` のように既存のリリースタグを指定します。既に同じ内容で添付済みのファイルは再利用されます。Homebrew の Formula が対象タグより新しい場合は更新をスキップします。意図的な切り戻しは Tap 側で対象版とチェックサムをレビューして行います。
- `Publish` の実行概要に対象コミットと両インストーラーの SHA-256 を記録します。利用者に別経路で配布する場合は、信頼できるチェックアウトで対象タグと内容を確認し、改行変換前のファイルのハッシュを照合してください。

### Immutable Releases の有効化

リポジトリの管理者が [Settings → General](https://github.com/yuma-shin/rokadoc-cli/settings) を開き、**Releases** の **Enable release immutability** にチェックを入れます。設定は以後に公開するリリースに適用されます。[GitHub の設定手順](https://docs.github.com/en/code-security/how-tos/secure-your-supply-chain/establish-provenance-and-integrity/prevent-release-changes)

公開後はタグの移動やアセットの追加・差し替え・削除ができません。通常はタグをプッシュして `Publish` に公開を任せます。手動で準備する場合はドラフトに留め、6 種類のパッケージ、4 種類の `.mcpb`、`SHA256SUMS` が揃ってから公開してください。公開済みの配布物に修正が必要な場合は新しいバージョンを発行します。[GitHub のリリース管理](https://docs.github.com/en/repositories/releasing-projects-on-github/managing-releases-in-a-repository)

この設定の保護対象に `main` ブランチは含まれません。README のクイックインストールは `main` のスクリプトを直接実行し、検証付きインストールは指定タグのスクリプトを SHA-256 で照合します。
