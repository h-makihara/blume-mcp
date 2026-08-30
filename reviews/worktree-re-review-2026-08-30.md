# Worktree 再コードレビュー（2026-08-30）

- 対象: `reviews/worktree-review-2026-08-29.md` 指摘後の未コミットworktree差分
- 結論: **CHANGES REQUESTED**

## Findings

### [P1] NetworkPolicyが標準ingress-nginx Controllerを選択せず、IngressからBlumeへ接続できない

- 対象: `deploy/chart/templates/networkpolicy.yaml:26-28`
- 問題: 許可元podに `app.kubernetes.io/ingress-controller: ingress-nginx` を要求しているが、公式ingress-nginx chartのController podはこのlabelを持たない。公式chartは `app.kubernetes.io/component: controller` と標準のname/instance labelsを付与する。
- 理由: README記載どおり標準ingress-nginxを導入してもNetworkPolicyが許可元を1 Podも選択せず、Ingress経由の全リクエストが遮断される。
- 推奨修正: 公式chartの `app.kubernetes.io/name: ingress-nginx` と `app.kubernetes.io/component: controller` を使う。release名を固定する場合だけinstance labelも加える。
- 参考: https://github.com/kubernetes/ingress-nginx/blob/main/charts/ingress-nginx/templates/controller-deployment.yaml

### [P1] IngressClass名が公式ingress-nginxの既定値と一致しない

- 対象: `deploy/chart/values.yaml:5`、`deploy/env/int.yaml:4`、`deploy/env/stg.yaml:4`、`deploy/env/prd.yaml:4`
- 問題: `ingressClass: ingress-nginx` を設定しているが、公式ingress-nginx chartの既定IngressClass名は `nginx`。
- 理由: documented prerequisiteとして標準chartを導入したクラスタでは、生成IngressがControllerに取り込まれず公開endpointへ到達できない。
- 推奨修正: 標準構成なら `nginx` を使う。組織固有名を使う場合は環境valuesへ実在するclass名を設定し、その前提をREADMEへ明記する。
- 参考: https://github.com/kubernetes/ingress-nginx/blob/main/charts/ingress-nginx/README.md

### [P1] `make test` と `make deploy` がHelmの仕様テストを実行しない

- 対象: `Makefile:24-33`、`Makefile:41-44`、`deploy/chart/tests/blume-test.yaml:1-150`
- 問題: `make test` はGo format/vet/testだけで `helm lint`、3環境render、manifest assertionを実行しない。`make deploy` は `make test` ではなくGo lintだけを呼ぶ。chart testはrunner未導入のままで、`helm unittest deploy/chart` は `unknown command` になる。
- 理由: 今回のIngressClassやNetworkPolicy selectorのようなchart回帰が品質ゲートを通過し、そのままdeployされる。
- 推奨修正: 既存Goテストまたは標準CLIでrender結果をassertする実行可能な `helm-test` を用意し、`test: lint go-test helm-test`、deploy内は `$(MAKE) test` とする。使えない `blume-test.yaml` は削除する。

### [P2] 有効な2つ目のYAML documentを依然として受理する

- 対象: `tools/sync/generate.go:147-153`
- 問題: 2回目の `Decode` が有効なdocumentを読んだ場合は `err == nil` なので、外側の `if err != nil` に入らず正常終了する。
- 理由: `---` 後の設定を黙って無視し、single-document strict validationを満たさない。コメントと実装も矛盾している。
- 推奨修正: 2回目の戻り値が `io.EOF` の場合だけ受理し、`nil` は複数documentエラー、それ以外はtrailing YAML decode errorとして返す。実際に有効な2 documentを渡す回帰テストを追加する。

### [P2] 標準instance label契約が未解消で、NetworkPolicyもinstanceを区別しない

- 対象: `deploy/chart/templates/_helpers.tpl:37-40`、`deploy/chart/templates/blume.yaml:29-41`、`deploy/chart/templates/networkpolicy.yaml:13-17`
- 問題: Pod/selectorの `app.kubernetes.io/instance` は全instanceで `blume-mcp` のまま、独自label `blume-mcp.openai.example/instance` で区別している。NetworkPolicyにはその独自labelすらなく、agent/server両方を選択する同一policyが2件生成される。
- 理由: 仕様の `app.kubernetes.io/instance: <name>` を満たさず、標準toolingでinstanceを識別できない。NetworkPolicy名と対象Podも一致しない。
- 推奨修正: instance固有resourceとPod/selectorでは標準 `app.kubernetes.io/instance: <name>` を使い、独自instance labelを削除する。NetworkPolicyも同じinstance labelで対象を限定する。

### [P2] CI guardがコメントどおり `CI=1` を要求していない

- 対象: `Makefile:35-38`
- 問題: `test -n "$(CI)"` なので `CI=0`、`CI=false`、任意文字列でもdeployを許可する。実測で `make -n deploy CI=0 ...` はupgradeまで進む内容を出力した。
- 理由: accidental local deploy防止として追加したguardが、記載された契約より弱い。
- 推奨修正: `[ "$(CI)" = "1" ]` の完全一致にする。可能ならCI側の承認jobだけが呼ぶtarget名へ分離する。

### [P2] aliasの「正規化後の重複warning」と決定的出力が未実装

- 対象: `tools/sync/generate.go:192-203`
- 問題: aliasをそのままmap keyにしており、大文字小文字や前後空白を正規化しない。またmap iteration順のままwarningを追加する。
- 理由: `Agent` と `agent` など実質同じaliasの競合を見逃し、複数warningの出力順も実行ごとに変わり得る。
- 推奨修正: routing契約に合わせてaliasを正規化してから集計し、warningをsortして返す。

### [P2] 同一環境への並行syncによる世代混在をコメントだけで残している

- 対象: `tools/sync/generate.go:316-321`、`tools/sync/generate.go:360-391`
- 問題: catalog directoryとdeploy fileの置換全体に排他がなく、「外部lockingなしでは未対応」というコメントを加えただけになっている。
- 理由: 2プロセスが交差すると、一方のcatalogと他方のdeploy valuesが最終状態になり得る。CIと手動syncの重複実行をコードもworkflowも防いでいない。
- 推奨修正: environment単位のlockを追加するか、CI concurrency制御をリポジトリ内で必須化し、並行実行を拒否する。

### [P2] generatorが無効なsha256 digestを正常生成する

- 対象: `tools/sync/main.go:34-42`、`tools/sync/generate.go:221-226`、`tools/sync/main_test.go:309-313`
- 問題: `sha256:` prefixだけでdigest扱いし、64桁hexを検証しない。テストも `sha256:abc123` を正常値として固定している。
- 理由: `make sync` はHelm schemaが拒否する無効なimage参照を正常生成し、generatorとchartの入力契約が一致しない。
- 推奨修正: digestは `sha256:` + 64 lowercase hexだけを受理し、短いdigestをvalidation errorにする。

### [P2] 旧副作用で生成されたcatalogがソースtree内に残っている

- 対象: `tools/sync/catalog/generated/int/agent.yaml:1`、`tools/sync/catalog/generated/int/server.yaml:1`
- 問題: 正規出力先 `catalog/generated/...` とは別に、Go package配下へ生成物が残っている。
- 理由: check mode/file-I/O副作用修正がcleanupまで完了しておらず、誤ったcatalogを参照・commitする余地がある。副作用を再現する回帰テストもない。
- 推奨修正: `tools/sync/catalog/` を削除し、`--check` がcatalog driftを検出しても既存fileを変更しないテストを追加する。

### [P2] `namespaceCreate=false` をdeploy CLIが無視する

- 対象: `Makefile:46-52`、`deploy/chart/templates/namespace.yaml:1`
- 問題: chart側でNamespace生成を無効化しても、deployは常に `--create-namespace` を渡す。
- 理由: 組織管理namespaceでは「存在しなければ失敗する」境界を期待するが、typoや未作成namespaceをHelmが黙って作成する。
- 推奨修正: 組織管理namespace向けdeployでは `--create-namespace` を渡さない。両モードを1 targetで扱わないなら、明示的にtargetを分ける。

### [P2] READMEの実行例が現在のMakefile契約と一致しない

- 対象: `README.md:13-23`
- 問題: `make render ... TAG=...` はTAGを使わずsyncもしない。`make deploy ...` は必須になった `CI=1` を記載せず必ず失敗するうえ、ローカル実行を案内している。
- 理由: 利用者がstale generated valuesをrenderするか、記載どおりのdeployで理由不明の失敗になる。
- 推奨修正: ローカル手順を `make sync` と `make render-local` に分け、deployは承認済みCI専用であることを明記する。

### [P3] 無視されるnamespace設定がvaluesに残っている

- 対象: `deploy/chart/values.yaml:2`、`deploy/chart/values.schema.json:17-20`
- 問題: namespaceはhelperで常にenvironmentから導出されるのに、valuesとschemaは設定項目として受理する。
- 理由: overrideできるように見えるdead configurationであり、設定しても無視される。
- 推奨修正: `namespace` propertyと既定値を削除する。

## 前回主要指摘の状況

| 項目 | 状況 |
|---|---|
| Deployment/Service/PDBのselector重複 | 機能上は解消。ただし標準instance labelとNetworkPolicyは未解消 |
| `GenerateCatalogEntry` のfile-I/O副作用 | 解消。関数はbytes生成のみになった |
| ingress hostのenvironment欠落 | 解消。`<name>.<env>.<baseDomain>` を生成する |
| 有効な2つ目のYAML document拒否 | 未解消。`Decode` がnilのcaseを受理する |

## 検証結果

```text
go test -count=1 -race ./tools/sync/...
  -> PASS

make test
  -> PASS。ただしHelm lint/chart assertionは実行されない

helm lint deploy/chart
  -> PASS

helm template（int/stg/prd）
  -> PASS

helm unittest deploy/chart
  -> FAIL: unknown command "unittest"

rendered Ingress
  -> ingressClassName: ingress-nginx

rendered NetworkPolicy
  -> app.kubernetes.io/ingress-controller: ingress-nginx を要求

make -n deploy CI=0 ENV=int TAG=sha-review
  -> guardを通過し、helm upgradeまで出力

git diff --check
  -> PASS
```

レビュー文書以外のコードおよび生成物は変更していない。
