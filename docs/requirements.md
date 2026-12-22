# rokadoc-cli の要件一覧

公開仕様と配布仕様に対応するテストを記載する。Go のテスト名では `REQ-001` を `REQ_001` と表記する。シェルテストは実行時に要件 ID とテスト名を表示する。

| 要件 ID | 要件 | テスト |
| --- | --- | --- |
| REQ-001 | CLI コマンドは仕様どおりの REST メソッド、パス、認証ヘッダー、パラメーターを使い、応答を出力する。直接入力とファイル入力を指定順に送り、クエリ全体を URL エンコード後 16 MiB までに制限する。 | [`TestRESTCommandContracts_REQ_001`](../contract_test.go)、[入力順とクエリサイズ](../request_test.go) |
| REQ-002 | スペース名は完全一致で解決し、候補が複数ある場合はスペース ID の指定を求める。空の指定、重複、誤った場所への指定を拒否する。 | [`TestSpaceSelection_REQ_002`](../contract_test.go)、[`TestInvalidSelectors_REQ_002`](../request_test.go) |
| REQ-003 | 失敗時は終了コードと診断を返す。接続先のリダイレクトや資格情報の表示を避け、既存ファイルを保護し、操作全体で同じ期限を使用し、タイムアウトや部分応答で失敗したダウンロードの途中ファイルを削除する。HTTP/2 デバッグ時は認証付き通信を拒否する。 | [`TestFailuresProtectCredentialsAndOutput_REQ_003` と `TestDownloadTimeoutRemovesIncompleteFile_REQ_003`](../contract_test.go)、[ダウンロードと期限](../request_test.go)、[HTTP/2、認証、TLS](../security_test.go)、[資格情報ストアと対話入力](../credentials_test.go) |
| REQ-004 | Agent Flow のイベントを逐次出力し、完了・入力待ち・エラー・異常切断を識別する。 | [`TestAgentFlowTerminalEvents_REQ_004`](../contract_test.go)、[`TestEventFraming_REQ_004` と `TestLiveCREvent_REQ_004`](../security_test.go) |
| REQ-005 | CLI のヘルプと同梱 Skill のコマンド・必須引数を一致させ、ローカル MCP サーバーの `mcp serve` 以外の MCP コマンドを拒否する。 | [`TestSkillCommandReferenceMatchesCLI_REQ_005`](../tests/skill_reference_test.go)、[`TestMCPCommandsAreUnavailable_REQ_005`](../contract_test.go)、[`TestHelpAndDiagnostics_REQ_005`](../request_test.go)、[必須項目の照合](../tests/required_fields_test.go) |
| REQ-006 | 配布アーカイブに対象 OS の実行ファイル、ライセンス、第三者通知を含め、チェックサムを生成する。 | [`TestReleasePackageContents_REQ_006`](../internal/release/package_test.go) |
| REQ-007 | ワンライナーによる直接実行の注意点と、タグを固定してスクリプトの SHA-256 を照合する手順を併記する。いずれのインストーラーも配布パッケージを検証し、照合に失敗した場合は既存インストールを保護する。 | [`TestStandaloneInstaller_REQ_007`](../tests/userinstall/install_test.go)、[`TestVerifiedInstallerGuide_REQ_007`](../tests/installation_guide_test.go) |
| REQ-008 | Skill のインストーラーは既存 CLI を再利用し、未導入時は同梱バージョンのパッケージを検証して配置する。 | [`TestSkillInstaller_REQ_008`](../tests/skillinstall/installer_test.go) |
| REQ-009 | バージョンとタグを同期する。手動の Release は既存タグを拒否し、公開の再試行には同じタグで Publish を使う。Renovate は同一 PR の再実行時に既存のリリースコミットとタグを再利用する。 | [手動リリース](../tests/release/test-manual-release.sh)、[Renovate リリース](../tests/release/test-renovate-release.sh) |
| REQ-010 | Homebrew Formula は対象リリースと OS・CPU 別のチェックサムを参照し、同じ版の更新を再実行できる。旧版の再実行で新しい版を巻き戻さない。 | [Homebrew Formula 更新](../tests/release/test-homebrew-formula.sh) |
| REQ-011 | 端末に直接表示する応答は制御文字などをエスケープする。パイプやファイルの出力形式を維持し、バイナリを端末に直接書き出さない。 | [`TestTerminalOutput_REQ_011`](../contract_test.go) |
| REQ-012 | エンタープライズ版向けに OIDC でサインインする。`auth login --method oidc` は Discovery で発行者を照合し、PKCE 付き認可コードフロー（ループバック）または Device Code フローでトークンを取得する。トークンは取得時の Base URL と IdP の設定に結び付け、分割して OS の資格情報ストアに保存する。設定と一致しないトークンは送信しない。トークンは API に `Authorization: Bearer` で送る。期限切れ時はリフレッシュトークンで更新し、失敗時はトークンや IdP の説明文を表示せずに再ログインを求める。API キーの既存の保存内容と動作を維持する。 | [`TestOIDCBearerRefresh_REQ_012` ほか](../oidc_test.go) |
| REQ-013 | 既定ではプロキシの環境変数を使わず直接接続する。`ROKADOC_USE_PROXY=1` のときだけ、rokadoc API と OIDC の IdP への通信に `HTTPS_PROXY` と `NO_PROXY` を適用する。`ROKADOC_USE_PROXY` の不正値は資格情報を読む前に終了コード `2`、`http`・`https` 以外または不正なプロキシ URL は終了コード `1` で拒否する。TLS の証明書検証を維持し、プロキシ URL、プロキシの認証情報、API キー、トークンを出力しない。 | [`TestProxyOptIn_REQ_013` ほか](../proxy_test.go) |
| REQ-014 | `mcp serve` はローカルの MCP クライアント（Claude Desktop、Cowork など）に標準入出力でツールを提供する。対話が必要な `auth login` と、資格情報を消す `auth logout` を除く全操作を対象とし、REST の契約、スペースの選択、ファイル保護、資格情報の非表示は CLI と同じ規則に従う。参照以外のツールは読み取り専用と表示しない。標準出力にはプロトコルのメッセージだけを書き出す。並列の呼び出しでも OIDC のトークンを 1 回だけ更新する。Windows と macOS 向けに Claude Desktop の拡張（`.mcpb`）を配布し、チェックサムに含める。 | [`TestMCPToolContracts_REQ_014` ほか](../mcp_test.go)、[`TestDesktopExtensionContents_REQ_014`](../internal/release/extension_test.go) |
