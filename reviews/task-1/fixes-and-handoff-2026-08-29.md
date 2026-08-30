# Task 1 修正箇所・申し送り（2026-08-29）

## 修正箇所

- `tools/sync/generate.go`
  - カタログ置換後にDeployment valuesのrenameが失敗した場合、置換前のカタログを復元するロールバックを追加。
  - カタログのバックアップ先を固定名から一意な一時パスへ変更し、残存ファイルや並行実行との衝突を回避。
  - 実際の保証範囲に合わせて`WriteOutput`のコメントを修正。
- `tools/sync/main_test.go`
  - Deployment valuesの置換失敗時にカタログが復元される回帰テストを追加。修正前の失敗と修正後の成功を確認済み。
  - `--env`未指定時に`int`および`blume-mcp-int`が生成されるテストを追加。
  - 同一入力からDeployment valuesとBackstage Location indexが同一bytesで生成されるテストを追加。
  - validation失敗時に既存のdeploy/catalog生成物が変更されないテストを追加。

## 申し送り

- 対象はTask 1のsyncジェネレーターとテストのみ。Task 2以降には変更を加えていない。
- 実リポジトリの保存済み生成物は、現在のtag（int=`sha-int`、stg=`sha-stg`、prd=`sha-prd`）で全環境`--check`成功。
- 一時ディレクトリで`make render-all TAG=sha-smoke`を実行し、int/stg/prdそれぞれにdeploy 1ファイルとcatalog 3ファイルが生成され、全環境`--check`成功。
- `go test -race ./tools/sync/...`、`go vet ./tools/...`、`gofmt -d ./tools/`、`git diff --check`を実行して問題なし。
- ローカルのGo toolchainと`go.mod`はGo 1.20。指示書記載のGo 1.25以上への更新は、対応toolchainを用意した時点で別途実施・再検証が必要。
- コミットは行っていない。
