# Worktree 再コードレビュー Round 2（2026-08-30）

- 対象: `reviews/worktree-re-review-2026-08-30.md` 指摘後の未コミットworktree差分
- 結論: **CHANGES REQUESTED**

## Findings

### [P1] 未使用importによりsync generatorがbuild不能

- 対象: `tools/sync/generate.go:9`
- 問題: `sort` をimportしているが使用していない。
- 理由: `go test -count=1 -race ./tools/sync/...` はbuild failure、`make test` は `go vet` で停止する。generatorもdeployも実行不能。
- 推奨修正: 未使用importを削除する。alias warningをsortする意図なら、先に実装して実際に使用する。

### [P1] `helm-test` がgenerated valuesもmanifest仕様も検証していない

- 対象: `Makefile:25-37`、`deploy/chart/tests/blume-test.yaml:1-150`
- 問題: `helm-test` は環境valuesだけを `/dev/null` へrenderし、`deploy/generated/<env>.yaml` を重ねず、件数・selector・labels・securityContext等をassertしない。stg/prdの環境valuesは `instances: []` なので、実質Namespaceしか検証しない。既存chart testはrunner未導入で一度も実行されない。
- 理由: `Helm tests passed.` と表示しても、今回の重複label keyやinstance selector、実際のgenerated valuesの不整合を検出できない。
- 推奨修正: 3環境すべてenv valuesとgenerated valuesを重ね、render結果を既存Goテストまたは標準CLIでassertする。実行しない `blume-test.yaml` は削除する。

### [P2] 同一YAML mappingへ `app.kubernetes.io/instance` を二重出力する

- 対象: `deploy/chart/templates/_helpers.tpl:37-40`、`deploy/chart/templates/blume.yaml:23-41`、`deploy/chart/templates/blume.yaml:115-119`、`deploy/chart/templates/blume.yaml:172-177`
- 問題: `selectorLabels` が `app.kubernetes.io/instance: blume-mcp` を出力した直後に、同じmappingへ `app.kubernetes.io/instance: agent|server` を再度出力する。render済みDeployment metadata、Deployment selector、Pod labels、Service selector、PDB selectorに重複keyがある。
- 理由: YAML上のkeyは一意であるべきで、parser依存のlast-value-winsになる。manifestの意味がtoolごとに変わり得て、品質ゲートも見逃している。
- 推奨修正: 共通selector helperからinstance keyを外し、instance resource側で標準instance labelを1回だけ出力する。release識別が必要なら別labelを使う。

### [P2] `namespaceCreate=false` 経路が存在しないHelm flagで必ず失敗する

- 対象: `Makefile:59-68`
- 問題: false時に `HELM_EXTRA="--no-create-namespace"` を渡すが、`helm upgrade` にそのflagはない。`helm upgrade --help` には `--create-namespace` だけが存在する。
- 理由: 組織管理namespaceを選択したdeployが `unknown flag` で停止する。
- 推奨修正: false時は追加flagを空にし、true時だけ `--create-namespace` を渡す。

### [P2] 不正digestをvalidation errorにせず、さらに不正なtagへ変換する

- 対象: `tools/sync/generate.go:223-238`、`tools/sync/main.go:34-42`、`tools/sync/main_test.go:309-313`
- 問題: `sha256:` prefixがあっても64桁hexでなければdigestとして拒否せず、tag形式へfallbackする。例えば `sha256:abc123` は `image:sha256:abc123` となりcolonを含む無効なtagになる。既存テストは同じ入力を有効digestとして期待しており、実装とも矛盾している。uppercase hexもgeneratorはdigest扱いするがHelm schemaはlowercaseだけを許可する。
- 理由: `make sync` がchart schemaを通らない生成物を正常終了で作れる。
- 推奨修正: CLI境界で `sha256:[a-f0-9]{64}` を完全一致検証し、prefix付き不正値は即時errorにする。テストfixtureも正しい64桁digestへ直し、短縮digestを失敗caseにする。

### [P2] aliasの正規化・決定的warningが未実装

- 対象: `tools/sync/generate.go:194-205`
- 問題: aliasを未加工でmap keyにしており、caseや前後空白を正規化しない。map iteration順のままwarningを返すため、複数warningの順序も非決定的。
- 理由: 仕様の「正規化後に重複warning」を満たさず、CI出力が揺れる。
- 推奨修正: routing契約に合わせてaliasを正規化して集計し、warningをsortして返す。現在の未使用 `sort` importはこの処理でのみ使えばよい。

### [P2] 同一環境への並行sync競合をコメントだけで残している

- 対象: `tools/sync/generate.go:328-333`、`tools/sync/generate.go:391-407`
- 問題: catalogとdeploy fileの置換全体に排他がなく、外部lockingを要求するコメントだけが追加されている。リポジトリ内にCI concurrency設定やlock実装はない。
- 理由: CIと手動syncなどが重なると、catalogとdeploy valuesが別世代になり得る。
- 推奨修正: environment単位のlockを実装するか、CI workflowのconcurrency制御をリポジトリ内で必須化する。

### [P2] `render-all` が途中環境の失敗を隠す

- 対象: `Makefile:10-14`
- 問題: shell loopに `set -e` がなく、intまたはstgのsyncが失敗しても後続環境を実行し、最後のprdが成功すればtarget全体が成功する。
- 理由: 一部環境だけ古い生成物のままでもCIが成功扱いにできる。
- 推奨修正: loop先頭で `set -e` を有効にするか、各 `$(MAKE)` 失敗時に即exitする。

### [P2] 重要な修正に回帰テストが追加されていない

- 対象: `tools/sync/main_test.go:13-875`
- 問題: 有効な2 document YAML、正規化alias重複、check modeでcatalog driftを検出してfileを変更しないこと、正しい/不正な64桁digestのcaseがない。
- 理由: 前回のP1/P2不具合を実装だけで直しており、今回のdigest実装と既存testの矛盾も検出できていない。
- 推奨修正: `TestDiscover`、`TestRunImageTagValidation`、check mode testへ各1 caseずつ追加する。新しいtest helperやframeworkは不要。

### [P3] 無視されるnamespace設定がschemaに残っている

- 対象: `deploy/chart/values.schema.json:17-20`
- 問題: namespaceはenvironmentから常に導出されるのに、schemaは設定可能なpropertyとして受理する。
- 理由: 指定しても無視されるdead configurationであり、利用者を誤解させる。
- 推奨修正: `namespace` propertyをschemaから削除する。

## 前回指摘の状況

| 項目 | 状況 |
|---|---|
| ingress-nginx Controller pod selector | 解消 |
| IngressClass既定値 | 解消。`nginx` に統一 |
| Helm lintを品質ゲートへ追加 | 一部解消。lint/renderは実行するがassertionとgenerated values検証がない |
| 有効な2 document YAML拒否 | 実装は解消。回帰テストなし |
| standard instance label / NetworkPolicy分離 | selector分離は解消。ただし重複YAML keyを導入 |
| CI guard `CI=1` 完全一致 | 解消 |
| alias正規化・決定的warning | 未解消 |
| 並行sync競合 | 未解消 |
| digest validation | 未解消。invalid digestがinvalid tagへ変換される |
| `tools/sync/catalog` の残骸 | 解消 |
| `namespaceCreate=false` | 新たに存在しないHelm flagを使用 |
| READMEとMakefile契約 | 解消 |
| dead namespace values | values.yamlからは削除、schemaに残存 |

## 検証結果

```text
go test -count=1 -race ./tools/sync/...
  -> FAIL: tools/sync/generate.go:9:2: "sort" imported and not used

make test
  -> FAIL: go vetで同じ未使用importを検出

helm lint deploy/chart
  -> PASS

helm template（int/stg/prd、env + generated values）
  -> PASS。ただしrender結果にapp.kubernetes.io/instanceの重複keyあり

make helm-test
  -> PASS。ただしgenerated valuesとmanifest内容をassertしない

helm upgrade --help
  -> --create-namespaceのみ。--no-create-namespaceは存在しない

git diff --check
  -> PASS
```

レビュー文書以外のコードおよび生成物は変更していない。
