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

`dist/` に 6 種類のバイナリ、`SHA256SUMS`、`LICENSE`、`THIRD-PARTY-NOTICES.txt` が生成されます。`dist/packages/` の配布用アーカイブには、OS・CPU 別のバイナリと両方のライセンス表示が含まれます。

## 仕様テストと CI

`go test -count=1 ./...` は CLI をサブプロセスで起動し、ローカル HTTPS サーバーに対する REST のメソッド、パス、認証、パラメータの形式を検証します。標準出力と終了コード、失敗時のファイル保護、SSE の終端、および Skill 由来の CLI インストールの動作も検証します。テストにはローカルのフィクスチャを使います。

`CI` は PR と `main` へのプッシュで Windows・macOS・Linux のテストと `go vet` を実行し、Staticcheck、govulncheck、Actionlint でソースとワークフローを検査します。全ジョブが成功すると、6 種類の配布アーカイブとチェックサムを Actions のアーティファクトに保存します。

## Renovate の依存関係更新

GitHub リポジトリに [Mend Renovate GitHub App](https://github.com/apps/renovate) をインストールすると、`renovate.json5` が使われます。Renovate が CI の成功を確認してから PR をマージします。プラットフォーム側の自動マージ設定を使わず、Renovate の次回実行時にマージします。 [Renovate の自動マージ仕様](https://docs.renovatebot.com/key-concepts/automerge/)

同一リポジトリの `renovate[bot]` が作成した `renovate/` ブランチの PR が `main` にマージされると、`Release Renovate updates` が対象 PR の最終コミットに対応する `CI` の成功を再確認します。現在のバージョンからマイナーを 1 上げ、パッチを `0` に戻します。たとえば `0.1.3` の次は `0.2.0` です。CLI とプラグインのバージョンを同じコミットで更新し、`main` とタグをまとめてプッシュした後、`Publish` をそのタグで起動します。リリース準備を再実行した場合は、同じ PR 用のコミットとタグを再利用します。

リリース準備には、対象リポジトリの `GITHUB_TOKEN` で `main` にバージョンコミットを追加し、`v*` タグを作成できることが必要です。リリース公開には Actions を起動する権限と Releases への書き込み権限を使います。リポジトリのルールで `main` やタグへのプッシュを制限している場合は、リリース準備ジョブの失敗内容を確認してください。

## リリースとパッケージ公開

`Publish` はリリース対象と同じタグで `CI` を呼び出します。3 OS の検証・ビルドに成功してから、6 種類の配布アーカイブと `SHA256SUMS` をリリースの **Assets** に添付します。

- GitHub の Releases 画面でリリースを公開した場合は、そのタグをビルドして公開済みリリースへ添付します。プレリリースにも対応します。
- `v*` タグをプッシュした場合は、配布パッケージを添付してリリースを公開します。該当タグにドラフトがある場合は、そのドラフトを使用します。手動リリースでは、メインのプラグインマニフェスト、各クライアント用マニフェスト、マーケットプレイスのプラグイン項目、`plugins/rokadoc/skills/rokadoc/scripts/cli-version.txt` を同じバージョンにそろえてからタグを作成します。
- タグに対する公開ジョブだけを起動し直す場合は、`gh workflow run publish.yml --ref v0.2.0` のように既存のリリースタグを指定します。既に同じ内容で添付済みのファイルは再利用されます。

[Immutable releases](https://docs.github.com/en/repositories/releasing-projects-on-github/immutable-releases) が有効な場合は、タグをプッシュしてリリースを作成してください。公開前にパッケージを添付できます。
