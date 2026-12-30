# Task 4 再コードレビュー Round 2（2026-08-31）

## 結論

**CHANGES REQUESTED**

前回のCLIコンパイルエラー、Backstage `/entities` の配列decode、5秒timeout、bodyの`max+1`検査、gofmtは修正されている。一方、実際の生成済みComponentを発見できず、必須raceテストもpanicで失敗する。部分失敗時の前snapshot保持とSSRF対策も未解決のため、Task 4完了とは判定できない。

## 指摘事項（重要度順）

### [P1] `dispatcher/internal/catalog/client.go:82-88` — 実Componentの`enabled` annotationを読まず、全instanceを除外する

- **問題:** `enabled`を`comp.Spec["enabled"]`のboolとして判定しているが、生成済みComponentでは `metadata.annotations["blume-mcp.openai.example/enabled"]` に文字列`"true"`として格納され、`spec`には存在しない。環境も`cfg.Environment`と比較していない。
- **理由:** `catalog/generated/int/agent.yaml`、`server.yaml`を含む実カタログはすべてこの箇所で除外され、Dispatcherは0 instanceになる。またstg/prdのComponentが混在した場合の環境分離もできない。
- **推奨修正:** `metadata.annotations`から正確なkeyでenabled/environmentを取得し、enabledが厳密に`"true"`かつenvironmentが`cfg.Environment`と一致するComponentだけを採用する。実際の生成済みannotation形式をfixtureとしてfilter testを追加する。

### [P1] `dispatcher/internal/catalog/client.go:107-140` — annotation parserが誤ったkeyを強制し、欠落時はpanicする

- **問題:** 存在しない統合annotation `blume-mcp.openai.example/v1alpha1`をJSONとして読んでいる。`metadata["annotations"].(map[string]interface{})`は存在・型確認なしなので、annotationのないComponentでpanicする。owner/environmentも誤った場所から読み、URLはannotationを使わず組み立てている。
- **理由:** 必須raceテスト `TestDiscoverFiltersNonComponent` はline 112でpanicした。実Componentのnameは`blume-mcp-agent`なので、line 139は存在しないservice `blume-blume-mcp-agent...`を生成する。line 140のMCPURLには`/mcp`もない。さらに実ownerは`spec.owner`、環境は個別annotationであり、stg/prdでも既定のintになる。
- **推奨修正:** `metadata.annotations`を安全に型検査し、`enabled`、`environment`、`llms-url`、`mcp-url`、`priority`、`aliases`を個別keyからparseする。URLは再構築せずannotation値を検証後そのまま保持し、ownerは`spec.owner`から取得する。欠落・型不正はpanicではなく、そのComponentに紐づくerrorとして扱う。

### [P1] `dispatcher/internal/fetcher/fetcher.go:98-150` — 部分失敗・304・全失敗で最後の成功snapshotを上書きする

- **問題:** 毎回空の`docs`から構築し、fetchに失敗したinstanceの旧Documentを引き継がないまま、errorがあっても新snapshotを保存する。全件失敗でも空snapshotを書き込む。304もline 62でerror扱いとなり旧Documentが消える。
- **理由:** 一時的なMCP障害でそのinstanceの検索データが失われ、全障害では利用可能だった全indexが消える。これは「一部失敗は直前の成功版を残す」「初回全失敗時だけreadiness=false」「最後の成功snapshotで縮退動作」という可用性契約に反する。
- **推奨修正:** 現snapshotを入力にしてimmutableな次snapshotを別領域に組み立て、成功instanceだけ置換し、失敗・304instanceは旧Documentを残す。初回全失敗時のみ未readyとし、既存snapshotがある全失敗では公開値を変更せずstale状態だけ更新する。

### [P1] `dispatcher/internal/fetcher/fetcher.go:128-150` — 「atomic snapshot」がreaderへ公開されていない

- **問題:** 実装はJSON fileへの一時書き込みとrenameだけで、現在snapshotを保持・loadするAPIやmemory上のatomic swapがない。`saveSnapshot`は値渡しのcopyだけを更新するため、呼び出し元へ返すsnapshotの`PreviousGeneration`は常に0のままである。
- **理由:** Task 5が安全に読むcurrent snapshotが存在せず、disk renameは並行readerに対するin-memory snapshotの一括公開を実現しない。固定`.tmp`名は並行実行時に競合し、`time.Now().Unix()`は同一秒内の更新で同じgenerationになり得る。初期版はmemory保持という設計にも反する。
- **推奨修正:** disk永続化と`snapshotPath`を削除し、immutable snapshotを`atomic.Pointer[model.Snapshot]`等で保持する最小storeにする。generationはstore内で単調増加させ、公開前にDocument/content sliceをcopyする。並行readerが旧または新の完全なsnapshotだけを見るrace testを追加する。

### [P1] `dispatcher/internal/catalog/client.go:145-169`, `dispatcher/internal/fetcher/fetcher.go:41,153-176` — URL allowlistが依然としてSSRFを防げない

- **問題:** catalog discoveryではMCP/llms URLを検証していない。fetcherはallowlistが空ならline 41の条件でvalidation結果を無視する。validatorはlocalhost、127.0.0.1、任意の`*.svc.cluster.local`を無条件許可し、scheme、userinfo、port、pathを検証しない。raw suffix比較により`evilexample.com`も`example.com`へ一致し、redirect先も未検査である。
- **理由:** 仕様の既定許可範囲はHTTPの`*.blume-mcp-<env>.svc.cluster.local`だけであり、loopbackや別namespaceを許可するとcatalog入力経由のSSRFになる。MCPURLも採用前に検証する契約を満たさない。
- **推奨修正:** 重複するvalidatorを一つにし、`net/url`でabsolute URL、scheme=`http`、userinfoなし、期待pathを検証する。hostnameは環境固有suffixにdot境界付きで一致させ、空allowlistはfail-closedにする。追加許可hostも完全一致またはdot境界付きsuffixとし、`CheckRedirect`で各遷移先へ同じ検査を適用する。

### [P1] `dispatcher/internal/catalog/client_test.go:57-83` — 必須raceテストがpanicして完走しない

- **問題:** 採用対象として用意したComponentにannotationsがなく、production parserがpanicする。検証結果は `go test -race ./... -v` でcatalog package FAILである。
- **理由:** Task 4の必須acceptance commandを満たしておらず、race testが後続caseまで実行されない。fixture自体も実生成物と異なる`spec.enabled`/`spec.environment`を使うため、production契約の回帰を検出できない。
- **推奨修正:** `catalog/generated/<env>/*.yaml`相当のJSON responseをfixtureにし、enabled/type/environment、annotation欠落・型不正、malformed URLをtable testする。parserは不正入力でpanicしないことをassertし、`go test ./internal/catalog ./internal/fetcher -race -v`を通す。

### [P2] `dispatcher/internal/fetcher/fetcher.go:45-94` — 条件付きGETと規定retryが未実装

- **問題:** ETagは保存するだけで`If-None-Match`を送らず、Last-Modified field、`If-Modified-Since`、正常な304再利用がない。retryはtransport errorだけで、429/5xxを即時失敗させ、backoffにjitterがない。
- **理由:** 5分ごとに常に全bodyを取得し、一時的なserver障害から回復しにくい。304を部分失敗として扱うため旧snapshot消失も誘発する。
- **推奨修正:** 旧DocumentのETag/Last-Modifiedをrequestへ設定し、304は旧版成功として扱う。network error、429、retry可能な5xxだけを最大2回、指数backoff+jitterで再試行し、context cancellation中は待機を中断する。各request header・試行回数をtest serverで検証する。

### [P2] `dispatcher/internal/fetcher/fetcher.go:70-73` — Content-Type判定がprefix一致で過剰許可になる

- **問題:** `strings.HasPrefix`なので`text/plain-evil`や`text/markdownx`も許可される。
- **理由:** 仕様はmedia typeが`text/plain`または`text/markdown`の場合だけ許可する契約であり、単なる文字列prefixは同値判定ではない。
- **推奨修正:** 標準libraryの`mime.ParseMediaType`でparameterを分離し、media type本体を2つの許可値と完全一致させる。正規値、charset付き、類似prefix、不正headerをtestする。

### [P2] `dispatcher/cmd/dispatcher/main.go:17-43` — 設定契約とcatalog更新間隔が違う

- **問題:** 設計の`BACKSTAGE_BASE_URL`、`BACKSTAGE_TOKEN_FILE`、`CATALOG_REFRESH_INTERVAL`、`LLMS_REFRESH_INTERVAL`、`ALLOWED_FETCH_HOST_SUFFIX`を読まず、別名の`CATALOG_URL`/`CATALOG_TOKEN`とhardcode値を使う。catalog discoveryもllms fetchも同じ5分tickerで実行され、要求されるcatalog 60秒更新にならない。
- **理由:** deployment側が仕様どおり環境変数とtoken fileを提供しても接続できず、catalog変更の反映が最大5分遅れる。直接token環境変数を要求する点もSecret file契約と異なる。
- **推奨修正:** 仕様の環境変数名を一箇所でparseし、catalog 60秒とllms 5分を分離して設定可能にする。tokenは起動時に指定fileから読み、requestへ渡す。`context.Context`をcatalog/fetch requestへ伝播させる。

### [P2] `dispatcher/internal/fetcher/fetcher_test.go:99-151` — snapshot testがsource treeへ書き込み、allowlist testは何もassertしない

- **問題:** `TestFetchMultiple`は相対path`snapshot.json`へ実fileを書き、通常のtest実行でpackage directoryを汚す。`TestURLAllowlistInFetcher`は結果の`err`を捨てるだけで、handlerも許可Content-Typeを返さない。部分失敗、旧版保持、304、timeout、retry、Last-Modified、content type、atomic swapのtestがない。
- **理由:** testがsecurity behaviorを保証せず、ローカル/CIのworktreeへ副作用を残す。前回の重要要件が実装されていなくてもfetcher packageはPASSしている。
- **推奨修正:** in-memory snapshot storeを使い、fileが本当に必要な場合だけ`t.TempDir()`を使う。allowlist testはrequest未到達と具体的errorをassertし、Task 4で列挙された障害・atomic concurrency caseを追加する。

### [P2] `dispatcher/internal/fetcher/fetcher.go:57,67,94`, `dispatcher/cmd/dispatcher/main.go:59` — 内部URLをerror logへ露出する

- **問題:** fetch errorに完全な`targetURL`を含め、mainがそのerrorをそのままstderrへ出す。
- **理由:** 設計は内部URL、token、response本文全体をerror logへ出さないと明記している。cluster namespace/host/pathがログ収集基盤へ不要に公開される。
- **推奨修正:** errorと構造化logにはinstance名、status、error種別だけを残し、内部endpointは含めない。tokenやresponse本文をwrapしないこともtestする。

### [P3] `dispatcher/go.mod:5-12`, `dispatcher/internal/catalog/client.go:145-169`, `dispatcher/internal/fetcher/fetcher.go:153-176` — 未使用依存とvalidator重複が残っている

- **問題:** 一度もimportされないtestifyと間接依存3件がgo.modに残り、同じ不完全な`URLAllowlist`が2packageへコピーされている。moduleのGo versionも設計の1.25以上ではなく1.23である。
- **理由:** 不要なdependencyと重複実装は保守面・supply-chain面の負担を増やし、実際にcatalog側とfetcher側でfail-open挙動がずれている。
- **推奨修正:** 標準`testing`だけを使う現状なら不要dependencyを削除して`go mod tidy`する。URL policyは一つのpackage/functionへ集約し、project指定のGo versionへ合わせる。

## 検証結果

worktreeを変更しないよう`dispatcher/`を一時ディレクトリへ複製して実行した。

```text
go test -race ./... -v
  FAIL: internal/catalog TestDiscoverFiltersNonComponent
  panic: interface conversion: interface {} is nil, not map[string]interface {}
  location: internal/catalog/client.go:112
  PASS: internal/fetcher

go vet ./...
  PASS

gofmt -l .
  PASS（出力なし）
```

