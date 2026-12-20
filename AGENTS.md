# AGENTS.md — rokadoc-cli

## 概要

- `rokadoc-cli` は、rokadoc API を通じて文書変換、検索、RAG、Agent Flow を操作する CLI。
- このファイルは、本リポジトリの開発・検証・AI 作業に適用する。製品利用者向けのインストール手順は [README.md](README.md#インストールと認証) に記載する。
- 開発・AI 作業で扱う情報は機密性 1・2。機密性 2 は、組織が承認したツールと取扱条件の範囲でのみ扱う。機密性 3 の情報は扱わない。テストには合成データを使用する。
- 関連文書は [利用者向け仕様](README.md)、[設計・開発・配布手順](README_DEVELOPER.md)、[rokadoc API リファレンス](https://docs.rokadoc.ntt.com/docs/api/)、[CLI の契約テスト](contract_test.go)。独立した ADR は未整備。
- 開発ルールの参照元はデジタル庁の [AI 駆動開発実践ガイドブック](https://www.digital.go.jp/assets/contents/node/basic_page/field_ref_resources/e2a06143-ed29-4f1d-9c31-0f06fca67afc/d6556305/20261217_resources_standard_guidelines_guideline_01.pdf#page=55)。

## 構成・コマンド

- Go 1.27.1 以降を使用する。最低バージョンと推奨ツールチェーンは [`go.mod`](go.mod) を正とする。
- 依存関係の導入と検証は `go mod download` と `go mod verify`。
- Test (package): `go test ./internal/<pkg>/...`
- Test (CLI): `go test -count=1 .`
- Test (installers): `go test -count=1 ./tests/userinstall ./tests/skillinstall`
- Test (full / CI): `go test -count=1 ./...`
- Race / full: `go test -race ./...`
- 静的解析は `go vet ./...` と [CI](.github/workflows/ci.yml) に記載した Staticcheck、Actionlint、シェルの構文検査を実行する。`golangci-lint run` は導入済み環境での追加確認に使う。
- SAST は CI と同じ `go run github.com/securego/gosec/v2/cmd/gosec@v2.30.0 -track-suppressions ./...` を実行する。既知の脆弱性は `go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...` で確認する。
- シェルによるリリーステストは、[CI](.github/workflows/ci.yml) の `Check release version and tag automation` にある `tests/release/` の3本を実行する。
- Tidy: `go mod tidy`
- Build (local): `go build .`。生成したバイナリで `--help` と `--version` を確認する。
- Build (distribution): `go run ./internal/release`。配布物は `dist/` に生成する。

### アーキテクチャと境界

- `cmd/`: エントリポイントとDI配線のみ
- `internal/`: ドメインロジックとユースケース（外部SDK直呼び禁止など）
- 現在の CLI のエントリポイントはルートの `main.go`。終了コードへの変換とプロセス終了は起動側に集約する。
- 変更時は [`README.md`](README.md) の利用者向け仕様、API 契約定義、[`contract_test.go`](contract_test.go) を参照する。

### 実装規約

- エラーは文脈を付けて `fmt.Errorf("...: %w", err)` でラップする。機密情報や内部情報を含み得るエラーは、利用者への出力時に安全なメッセージに置き換える。
- 生成コードは直接編集せず、元定義を更新して再生成する
- 破壊的変更やDBスキーマ変更は案を出してから実装する

## テスト・品質

- 機能の追加・変更は、期待する動作のテストを先に書き、失敗を確認してから実装する。
- 不具合修正は、修正前に失敗する再現テストを作る。既存のテストがないコードを変更する場合は、現在の動作を記録する回帰テストも先に追加する。
- リファクタリングはテストが通る状態で始め、動作を変更する作業とは別のコミットにする。
- [要件一覧](docs/requirements.md) で要件とテストをひも付ける。テスト名またはコミットメッセージに要件 ID を記す。表記例は Go のテスト名の `REQ_001`、シェルテスト名・コミットメッセージの `REQ-001`。対応する要件 ID が不明な場合は人間に確認する。
- 変更後は対象範囲の確認から始め、プルリクエストの前にテスト、静的解析、SAST を一通り実行する。失敗や実行できなかった項目も理由とともに報告する。

## セキュリティ

- 認証情報や実在の個人情報をソース、ログ、コミット、出力に含めない。API キーは OS の資格情報ストアで扱い、コマンド引数から受け取らない。
- 引数、環境変数、ファイル、外部 API の応答は、利用する境界で形式、範囲、サイズを検証する。SQL を追加する場合はプレースホルダーに値を渡す。
- 認可を省略しない。rokadoc 上の権限は API が確認し、CLI は認証を伴う API 呼び出しと拒否応答の処理を維持する。利用者向けの表示は出力先に応じてエスケープし、エラーにスタックトレース、SQL、認証ヘッダー、機密の本文を表示しない。対策が機械可読・バイナリ出力の契約に影響する場合は、先に仕様を確認する。
- CLI の実装では、安全性を確認できない逆シリアライズや外部入力の動的評価を使わない。開発・検証・AI 作業で取得した外部スクリプトは、内容と出所を確認してからローカルファイルとして実行する。
- セキュリティ用途の乱数は Go の `crypto/rand` または OS の暗号学的乱数を使う。暗号方式、鍵長、通信プロトコルは、組織の適用基準（[CRYPTREC 暗号リスト](https://www.cryptrec.go.jp/list.html)など）に従う。
- プルリクエストの前に SAST の検出事項を確認し、該当する問題を修正する。誤検知と判断した場合は根拠を記録する。

## してはならないこと

- `.env` や認証情報を含むファイルを開く、またはコミットする。
- 開発・検証・AI 作業で本番環境へ接続する、または本番のデータを使う。
- 人間が期待結果を確定したテストを書き換える。変更が必要な場合は理由と影響を報告し、人間の判断を待つ。
- 人間の承認なく依存関係を追加する。

## 作業を止める条件

- 同じ失敗を繰り返した場合、仕様や情報区分が曖昧な場合、禁止事項に当たる操作が必要な場合は、該当する作業を止めて人間に確認する。確認時は判断に必要な事実を伝える。

## プルリクエスト

- 変更の目的、AI を利用した作業範囲、実行したテスト・静的解析・SAST のコマンドと結果を説明に書く。失敗・未実行の項目とその理由も記録する。

## CLI の互換性

- 公開済みのコマンド名、引数、フラグ、環境変数、既定値、標準出力の形式、終了コードは、利用者のスクリプトや同梱の Skill が依存する契約として扱う。変更時は `--help`、利用者向け README、該当する Skill の記述と契約テストをそろえる。
- API のレスポンスは標準出力、診断や進捗、対話プロンプトは標準エラー出力に送る。終了コードは成功を `0`、実行時の失敗を `1`、引数の誤りを `2` とする。対話入力が必要な操作は TTY を確認し、非対話実行では入力待ちを避ける。
- 端末表示では制御文字などをエスケープする。パイプやファイルではデータの出力形式を維持する。CLI の利用範囲は、認証情報と実在の個人情報を含まないデータに限る。
- ダウンロードは `--output PATH` または `--output -` を明示させる。既存ファイルの上書きを防ぎ、失敗時は今回作成した途中ファイルを削除する。中断とタイムアウトは `context.Context` で I/O に伝える。
- API キーは OS の資格情報ストアで扱い、コマンド引数、出力、ログ、エラーへの露出を防ぐ。CLI の入出力を変えるときは、ローカルのテストサーバーを使うサブプロセステストで出力先と終了コードを確認する。

## ビルドと配布

- Windows・macOS・Linux の `amd64` / `arm64` 向けに `CGO_ENABLED=0` でビルドできる状態を保つ。OS に依存する変更では、該当 OS でパス、権限、端末の挙動を確認する。
- バイナリ名、アーカイブ形式（Windows は ZIP、macOS・Linux は tar.gz）、`SHA256SUMS` を配布の契約として扱う。変更時は、スタンドアロンおよび Skill のインストーラー、Homebrew Formula の更新処理を確認し、影響する配布経路を検証する。インストーラーは取得したアーカイブを配置前にチェックサムで検証する。
- 配布アーカイブには `LICENSE` と `THIRD-PARTY-NOTICES.txt` を同梱する。`dist/` の生成物はコミットせず、パッケージの変更は `internal/release/` に反映する。
- CLI の `version` / `--version`、Skill が指定する CLI バージョン、プラグインのメタデータ、`v*` タグの整合を保つ。公開手順は [`README_DEVELOPER.md`](README_DEVELOPER.md) に従う。

## スクリプトの配置

- 公開インストーラーの `install.sh` と `install.ps1` は、既存の公開 URL を維持するためルートに置く。
- Skill のインストーラーと `cli-version.txt` は、配布先のプラグイン内で完結するよう `plugins/rokadoc/skills/rokadoc/scripts/` に置く。
- GitHub Actions のリリース処理は `.github/scripts/`、そのシェルテストは `tests/release/` に置く。シェルスクリプトの改行は LF とする。
