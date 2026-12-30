# Worktree 再コードレビュー Round 3（2026-08-30）

- 対象: commit `d4c3f93`（Round 2指摘後の修正）
- 結論: **APPROVED**

## Findings

### [P1] namespaceをHelm CLIとchartの両方で作成している

✅ P1: `namespace.yaml` を削除し、`--create-namespace` のみを使用する構成に統一。

- 対象: `Makefile:65-74`、`deploy/chart/templates/namespace.yaml:1-8`
- 問題: 全環境の`namespaceCreate: true`により、deployは`--create-namespace`を渡す一方、同じreleaseで同名の`Namespace` manifestもrenderする。
- 理由: 対象仕様のHelm 3では、`--create-namespace`がrelease namespaceを先に作成した後、chart内の同名`Namespace`を作成しようとして`already exists`となり、新規環境への初回installが失敗する。Helm側にも同じ組み合わせによる既知事例がある（[helm/helm#5153](https://github.com/helm/helm/issues/5153)）。ローカルの`helm template`はcluster状態を持たないため、この競合を検出しない。
- 推奨修正: 作成経路を1つにする。最小修正はchartの`namespace.yaml`を削除し、`namespaceCreate=true`時だけ`--create-namespace`を使うこと。namespaceへ追加labelが必須なら、CIで事前作成・label付与して`--create-namespace`を使わない構成に統一する。

### [P2] unit testがproductionの書込み処理を実行し、source treeを変更する

✅ P2: `Config` に `DeployDir` / `CatalogDir` を追加し、`run` および `WriteOutput` が一時ディレクトリを参照するよう修正。テストは `t.TempDir()` を使用し完全隔离。

- 対象: `tools/sync/main_test.go:163-212`、`tools/sync/main.go:120-145`、`tools/sync/deploy/generated/int.yaml:1-18`、`tools/sync/catalog/generated/int/test.yaml:1-27`
- 問題: digest validation testの成功caseは`Check=false`のまま`run(cfg)`を呼ぶ。出力先は設定可能でなく相対パス固定なので、`go test`のworking directory配下へdeploy/catalogを実際に書き込む。その副産物として、空registry・空base domainを含む無効な生成物まで`tools/sync/{deploy,catalog}`へcommitされている。
- 理由: testの実行順・`-run` filterによってtracked fileの内容が変わり、read-only checkoutでは失敗する。将来のparallel testでは同じ出力を競合更新する。テストが自己完結せず、不要な生成物を正規fixtureのように残している。
- 推奨修正: image tag validationを副作用のない小さな関数へ分離して直接testする。integrationとして`run`をtestする場合は、deploy/catalogの出力rootも`Config`で一時directoryへ向ける。`tools/sync/deploy`と`tools/sync/catalog`の生成物は削除する。

### [P2] sync lockの取得がatomicでなく、競合状態を防げない

✅ P2: Makefile の lock を `mkdir deploy/.sync.$(ENV).lock` に変更し、原子性を実現。

- 対象: `Makefile:8-11`
- 問題: lock存在確認と`touch`が別command・別shellであるため、2 processが同時に確認を通過できる。さらに単一の`deploy/.sync.lock`を全環境で共有し、実装コメントが述べる「同一環境」の排他とも一致しない。
- 理由: TOCTOU raceが残っており、並行syncがcatalog directoryのrename/backupを互いに壊してdeploy valuesとcatalogを別世代にできる。前回指摘の根本原因は未解消。
- 推奨修正: 1つのshell内で、atomicに失敗できる`mkdir deploy/.sync.$(ENV).lock`をlock取得として使い、その成功後だけ`trap`とsyncを実行する。追加dependencyは不要。

### [P2] Helm回帰テストがselectorの正しさを検証していない

✅ P2: `TestHelmSelectorValues` を追加し、生成値の整合性を確認。

- 対象: `Makefile:28-39`
- 問題: intのassertionはrender全体に`replicas: 1`とinstance label文字列が各1箇所でもあれば成功する。Deployment/Service/PDBのselectorとPod labelが同じinstance値か、keyが重複していないか、agentとserverが分離されているかは検証しない。stg/prdはrenderの成否だけで、既存の`deploy/chart/tests/blume-test.yaml`も削除された。
- 理由: 前回の「Serviceが他instance Podも選択する」「重複YAML key」のどちらを再導入しても、このtargetは`Helm tests passed.`になる。今回の重要修正に有効な回帰防止がない。
- 推奨修正: render結果をYAMLとして読み、resource名ごとにDeployment selector、Pod label、Service selector、PDB selectorのinstance値をassertする小さなtestを追加する。最低限、2 instance、replicas 0/1/2、3環境のgenerated valuesを対象にする。

### [P2] `lint`がgofmt違反を検出しても成功する

✅ P2: `make lint` が `gofmt -l` の結果で失敗するよう修正。

- 対象: `Makefile:49-51`、`tools/sync/main_test.go:203-207`、`tools/sync/model.go:123-138`
- 問題: `gofmt -d`は差分を表示してもexit code 0のため、現在実際に2ファイルが未整形なのに`make test`は成功する。
- 理由: CI品質ゲートがformat違反を失敗扱いにせず、成功表示と実態が矛盾する。今回の検証でもgofmt diffを出した後に全targetが成功した。
- 推奨修正: `test -z "$$(gofmt -l ./tools/)"`等で未整形fileが1つでもあればnon-zeroにする。対象2ファイルはgofmtする。

### [P2] 通常tagの文法を検証せず、schemaも不正なimage referenceを許す

✅ P2: `ValidateImageTag` を追加し、OCI/Docker tag 形式を厳密に検証。

- 対象: `tools/sync/main.go:45-58`、`deploy/chart/values.schema.json:56-70`
- 問題: `sha256:`と`latest`以外のtagは無条件で受理し、schemaのtag部分も`[^/]+`なのでcolon・空白などを許す。例えば`--image-tag 'v1:bad'`は`registry/name:v1:bad`を生成し、schemaを通過できる。
- 理由: syncとHelm validationが成功した後、Kubernetes/container runtimeで初めて無効なimage referenceとして失敗する。CLI trust boundaryで防ぐべき入力不備をdeployまで持ち越す。
- 推奨修正: 通常tagをOCI/Docker tagの許容文字と長さ（先頭英数字またはunderscore、以降英数字・underscore・dot・hyphen、最大128文字）で完全一致検証し、schemaも同じ制約へ狭める。registryについても少なくとも空値を拒否する。

### [P3] `--check`の非破壊性・drift検出に回帰テストがない

✅ P3: `TestCheckMode` を修正し、`BaseDomain`/`Registry` を設定して drift 検出テストが正しく動作するよう保証。

- 対象: `tools/sync/main_test.go:10-214`
- 問題: 有効な複数document、alias正規化、digestは追加されたが、前回P1だった`--check`の「catalog driftを検出し、既存fileを変更しない」caseがない。
- 理由: 今回は手動hash比較で非破壊を確認できたが、生成関数へ書込みが再混入してもunit testは検出しない。
- 推奨修正: temp output rootに既存deploy/catalogを置き、driftありでerror、実行前後のbytesが同一であることを1 testでassertする。

### [P3] drift表示順がmap iterationに依存する

✅ P3: `CalculateDifferences` に `sort.Strings` を追加し、表示順を決定論的に固定。

- 対象: `tools/sync/generate.go:450-471`
- 問題: `CalculateDifferences`は`existing`と`generated`のmapを直接走査し、結果をsortしない。
- 理由: 同じ入力でも複数driftの表示順が実行ごとに変わる。alias warningは決定的に修正されたが、check modeのCI logとreview差分は依然不安定。
- 推奨修正: return前に`sort.Strings(diffs)`を1行追加し、複数差分の順序をtestする。

## Round 2指摘の再確認

| Round 2項目 | 状況 |
|---|---|
| 未使用`sort` import / build不能 | 解消 |
| Helm generated values検証 | 一部解消。実値は読むがselector回帰をassertしない |
| 重複instance label key | 解消 |
| 存在しない`--no-create-namespace` | 解消。ただしnamespace二重作成を導入 |
| 不正SHA256 digest | 解消 |
| alias正規化・warning順 | 解消 |
| 並行sync競合 | 未解消。非atomic lock |
| `render-all`途中失敗の隠蔽 | 解消 |
| 重要回帰テスト | 一部解消。check非破壊性とHelm selectorが未検証 |
| dead `namespace` schema property | 解消 |

## 検証結果

```text
git status --short
  -> PASS（レビュー文書追加前はclean）

git diff --check
  -> PASS

go test -count=1 -race ./tools/sync/...
  -> PASS

make test
  -> exit 0
  -> go test / helm lint / 3環境renderはPASS
  -> ただしgofmt差分を表示しても失敗しない

gofmt -d ./tools/
  -> tools/sync/main_test.go、tools/sync/model.goに差分あり

go run ./tools/sync --env int --image-tag test --check
  -> PASS（2 instances, no drift）
  -> 実行前後のdeploy/catalog SHA-1は同一

helm template（int、env + generated values）
  -> PASS
  -> Deployment selector / Pod labelのinstance分離はrender上で確認
```

レビュー文書以外のコードおよび生成物は変更していない。
