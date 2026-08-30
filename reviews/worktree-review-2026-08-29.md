# Worktree コードレビュー（2026-08-29）

- 対象: 現在の未コミットworktree差分
- 結論: **CHANGES REQUESTED**

## Findings

### [P1] `make test` がGoテストを実行しない

- 対象: `Makefile:28`
- 問題: 従来の `go test -race ./tools/...` が削除され、`gofmt`、`go vet`、Helm renderだけになっている。
- 理由: generatorの回帰やraceがあっても品質ゲートが成功する。実際に `make test` はGoテストなしで成功した。
- 推奨修正: `test` recipeへ `go test -race ./tools/...` を戻す。

### [P1] `helm-test` はテストではなく、壊れたchart testも実行されない

- 対象: `Makefile:19-28`、`deploy/chart/tests/blume-test.yaml:43-137`
- 問題: 3環境を `/dev/null` へrenderするだけで、resource数、replicas、labels、securityContextなどを一切assertしない。既存のchart testは同一documentへ複数Kindを要求するなど成立せず、runnerも導入されていない。
- 理由: `make test` が「Helm tests passed」と表示しても仕様違反を検出できない。`helm unittest deploy/chart` は実測で `unknown command` だった。
- 推奨修正: 不正なテストファイルを削除し、既存Goテストまたは標準CLIでrender結果を実際にassertする最小テストを追加する。

### [P1] parallel makeで未検証valuesをデプロイする競合状態

- 対象: `Makefile:30`
- 問題: `sync`、`helm-test`、`render` は独立prerequisiteなので、`make -j deploy` では並列実行される。
- 理由: `helm-test` が古い生成物を検証し、完了後に新しい未検証生成物を `helm upgrade` が読む可能性がある。
- 推奨修正: deploy recipe内で `sync`、test、render、upgradeを明示的に逐次実行するか、依存関係自体を直列化する。

### [P1] ローカルdeployが無条件にクラスタを変更する

- 対象: `Makefile:30-38`、`README.md:19-23`
- 問題: READMEでローカル実行を案内しながら、承認済みCIであることを確認せず直接 `helm upgrade` する。
- 理由: 「実環境への変更はCIの承認環境から」という仕様に反し、誤ったcontextへのデプロイを容易にする。
- 推奨修正: ローカル既定はrenderまでにし、upgradeはCI専用targetへ分離して明示的なCI・承認条件を必須にする。

### [P1] 必須の `spec.enabled` 欠落がdisabledとして受理される

- 対象: `tools/sync/model.go:27`、`tools/sync/generate.go:46-48`
- 問題: `bool` のゼロ値により「未指定」と `false` を区別できない。
- 理由: typoや欠落したinstanceがvalidation errorにならず、生成物から黙って消える。
- 推奨修正: `Enabled *bool` としてnilをエラーにし、検証後に値を参照する。欠落ケースのテストも追加する。

### [P1] namespace固定契約を任意値で破れる

- 対象: `deploy/chart/templates/_helpers.tpl:53-58`、`deploy/chart/values.schema.json:10-12`
- 問題: `namespace` overrideを無検証で採用する。実測で `environment=prd, namespace=wrong-name` が正常renderされた。
- 理由: 必須契約 `blume-mcp-<env>` に反し、Makefileのrelease namespaceとresource namespaceも分離し得る。
- 推奨修正: namespaceはenvironmentから常に導出するか、overrideが導出値と一致しなければHelmを失敗させる。

### [P1] `ingressClassName` が空

- 対象: `deploy/chart/templates/blume.yaml:134`、`deploy/env/int.yaml:5`、`deploy/env/stg.yaml:5`、`deploy/env/prd.yaml:5`
- 問題: 全環境で空文字が設定され、render結果は `ingressClassName:` になる。
- 理由: default IngressClassがないクラスタではIngressが処理されず、公開endpointへ到達できない。
- 推奨修正: 環境valuesで実在するclassを必須指定し、schemaも空文字を拒否する。

### [P2] 共通label契約が不一致

- 対象: `deploy/chart/templates/_helpers.tpl:37-48`、`deploy/chart/templates/blume.yaml:28-38`
- 問題: `app.kubernetes.io/instance` はinstance名ではなくrelease名、Podの `app.kubernetes.io/part-of` はplatform名ではなくinstance名になっている。
- 理由: 仕様の共通labelを満たさず、metadataとPod selectorで同じlabel keyの意味も異なる。
- 推奨修正: root contextとinstance名を受けるhelper一つで、instance、component、part-of、environmentを一貫して生成する。

### [P2] alias重複warningが未実装

- 対象: `tools/sync/generate.go:107-108`
- 問題: `warnings` は宣言されるだけで追加されず、他instanceとのalias重複を検査していない。
- 理由: 仕様上要求されるrouting競合のwarningが出ず、曖昧なdispatch設定を見逃す。
- 推奨修正: 全instance読込後、正規化aliasを集計して重複warningを決定的順序で返す。

### [P2] 有効なMarkdownフォルダを誤って拒否する

- 対象: `tools/sync/generate.go:151-162`
- 問題: `index.md` または `index.mdx` だけを探している。
- 理由: 仕様は「Markdown/MDXが1つもない場合」にだけエラーであり、`guide.md` のみの正当なinstanceが拒否される。
- 推奨修正: directory内の通常ファイルから `.md` または `.mdx` が1つ以上あるか検査する。

### [P2] 複数document YAMLの後続documentを無視する

- 対象: `tools/sync/generate.go:135-140`
- 問題: decoderを1回だけ呼び、EOF確認をしていない。
- 理由: `---` 後の誤設定や未知フィールドがstrict validationを迂回する。
- 推奨修正: 2回目のdecodeが `io.EOF` になることを必須化し、複数documentを拒否する。

### [P2] 正当なOCI registry portを拒否する

- 対象: `deploy/chart/values.schema.json:44-56`
- 問題: image regexがregistry component内のcolonを許さない。
- 理由: `registry.example.com:5000/blume/agent:sha-test` は正当なimage参照だが、実測でschema errorになった。
- 推奨修正: registryのoptional portを扱えるpatternへ修正し、tag形式とdigest形式のテストを追加する。

### [P2] ingress-nginx namespace内の全Podを許可する

- 対象: `deploy/chart/templates/networkpolicy.yaml:22-28`
- 問題: namespaceSelectorだけで、Ingress ControllerのpodSelectorがない。
- 理由: 同namespaceの侵害済み・無関係PodもBlumeへ直接接続でき、「Ingress Controllerからだけ許可」より広い権限になる。
- 推奨修正: 環境に合うIngress Controller pod labelも併用する。

### [P2] 同一環境への並行syncで生成物が世代混在する

- 対象: `tools/sync/generate.go:351-382`
- 問題: catalog置換とdeploy置換の全体を保護するlockがない。
- 理由: 2プロセスが交差すると、一方のcatalogと他方のdeploy valuesが最終状態になる可能性がある。
- 推奨修正: environment単位で全置換処理を排他し、並行実行テストを追加する。

### [P3] 同一backendへのIngress pathが冗長

- 対象: `deploy/chart/templates/blume.yaml:140-174`
- 問題: `/` のPrefixが既に全routeを同じServiceへ渡すのに、`/mcp`、`/llms.txt`、discovery、`/healthz`を重複定義している。
- 理由: 動作を変えずmanifestとテスト対象だけを増やしている。
- 推奨修正: `/` の1 pathへ集約する。

## 検証結果

```text
go test -race ./tools/sync/...
  -> PASS

make test
  -> PASS。ただしGoテストは実行されない

helm lint deploy/chart
  -> PASS

helm unittest deploy/chart
  -> FAIL: unknown command "unittest"

environment=prd, namespace=wrong-name
  -> 正常renderされる（不正）

registry.example.com:5000/blume/agent:sha-test
  -> values schema error（正当なOCI参照を誤拒否）

git diff --check
  -> PASS
```

レビュー中、既存コードおよび生成物は変更していない。
