# Worktree 再コードレビュー Round 4 修正結果（2026-08-31）

## 結果

Round 4のP1 1件、P2 4件、P3 1件を修正した。

## 修正内容

- syncの既定出力先を`deploy/generated`と`catalog/generated`へ統一した。
- image tag testを副作用のない`ValidateImageTag`のunit testへ変更した。
- 誤生成された`tools/sync/{generated,deploy,catalog}`配下の生成物を削除した。
- Helm render結果をYAMLとして解析し、Deployment、Pod、Service、PDBのinstance selectorを検証するtestへ置き換えた。
- `--check`前後でdriftしたdeploy/catalog fileが変更されないことを検証した。
- CLIとHelm schemaのtag grammarを揃え、先頭underscore、colon、空白、128/129文字境界を検証した。
- drift一覧をsortして決定的にした。
- `helm-test`から重複する文字列grepを削除した。

## TDD確認

修正前に以下の失敗を確認した。

- 既定出力がrootの`generated/`へ書かれる。
- 有効な先頭underscore tagが拒否される。
- drift一覧が未sortで返る。
- Helm schemaがcolonを含む不正tagを受理する。

修正後は対象testがすべて成功した。Helm selector testはService selectorを一時的に誤値へ変更すると失敗し、復元後に成功するmutation checkも実施した。

## 最終検証

```text
make test
  -> PASS
  -> go test -race ./tools/...
  -> helm lint deploy/chart
  -> int/stg/prd helm template

git diff --check
  -> PASS

テスト実行前後のgit status
  -> 同一。新しい生成物なし
```

コミットは行っていない。
