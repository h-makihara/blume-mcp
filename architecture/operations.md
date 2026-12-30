# Blumeの管理・更新方針

## 管理する単位

文書・共通ランタイム・Dispatcherを1つのリポジトリで管理する。文書は `docs/<名前>`、基盤の設計書・実装計画は `architecture/` に置く。`docs/` の通常の直下ディレクトリには必ず `mcp.yaml` を置き、設定忘れを検出する。

Blumeはサービス・担当チーム・公開範囲を単位として分ける。各Blumeは個別のDeployment／Service／Ingressを持つ。Podの個数は各 `mcp.yaml` の環境別 `replicas` で指定する。Dispatcherは独立Deploymentとして運用し、登録済みBlumeのServiceへ接続する。

## 更新と戻し

通常環境では、対象イメージをビルド・pushしてから `make sync ENV=int INSTANCE=agent TAG=<固定タグまたはdigest>` を実行する。生成valuesにある他インスタンスのイメージ参照を維持し、対象だけを書き換える。同じ操作で以前のタグ／digestを指定すると対象だけを戻せる。

生成valuesは環境ごとの選択中イメージを記録するため、Gitで管理する。`make sync ENV=int` はイメージを保持したまま設定を同期する。生成ファイルを削除して全体タグで再生成する操作は通常更新に使用しない。

`INSTANCE` が限定するのはイメージ更新であり、インフラ設定の同期対象ではない。フォルダ削除、enabled、replicas、resourcesなどの変更は生成差分に現れるため、環境全体の差分をレビューする。既存の環境別生成ファイルがない場合や、他の新規Blumeのイメージが未指定の場合、対象限定の更新は不足を補わずエラーにする。

Helm releaseは環境ごとに1つを維持する。Deploymentは独立しているが、Helmの `--atomic` や `helm rollback` の範囲はrelease全体である。チームごとにリリース権限や承認・障害時の戻しを独立させる必要が生じたら、共通Chartを使った複数releaseへ移行する。

## ローカル環境

`make deploy-local` は同期ツールの検証済みインスタンス一覧を使う。共通ランタイム・依存関係・対象文書・サイト設定のハッシュからイメージタグを作り、ローカルにある同一タグのイメージは再利用する。1つの文書だけの変更では他のBlumeとDispatcherのタグは変わらない。共通ランタイムの変更は全Blumeの更新対象になる。

`INSTANCE=agent make deploy-local` は他のBlumeとDispatcherについて、現在のHelm releaseに記録されたイメージを維持する。初回は全体デプロイが必要。`LOCAL_TAG` を指定したタグも不変として扱い、既存イメージを上書きしない。対象を指定し以前のタグを渡すと、そのローカルイメージを再利用して戻せる。

サンプルCatalogの更新は名前・説明・公開URLの変更時だけ必要になる。Blumeのイメージ変更ではCatalogやDispatcherを再起動しない。文書・索引はDispatcherの定期更新で取り込む。TLSは `*.int.blume.localhost` のローカル証明書を使い、Blume追加時にも対応する。

## Dispatcher

`/mcp` は `list_mcp_servers`、`route_query`、`search`、`get_page` を公開する。入口はセッションを持たず、レプリカ間のセッション共有を必要としない。検索の候補・接続先は同じ公開済みカタログ世代から選ぶ。検索先は最良候補と、曖昧な場合の第2候補までに制限する。

下流呼び出しは初期化・通知・読み取り専用tool callを行い、内部URLの許可リストを再検証する。リダイレクトは追従しない。下流応答のサイズと時間を制限し、エラー本文や内部URLをエラー結果に載せない。一部失敗は成功結果とエラー状態を返し、全件失敗は `isError` を返す。

カタログ／索引同期に失敗した際は既存の世代を維持し、`stale` で示す。文書の更新直後は定期取得まで古い索引が使われる。更新確認には直接Blumeの検索とDispatcherの検索・世代・stale状態を確認する。

## 検証

- `make test`: Go raceテスト、静的解析、Chart検証、更新計画の単体テスト。
- `make integration-test`: 公式MCP SDKからDispatcherへの接続と、実Blumeランタイムに対するGo製クライアントの検索・ページ取得。
- `make smoke-local`: 配置済みローカル環境のBlume／Dispatcher HTTP・MCP疎通。

本番のイメージビルド／pushと環境昇格を行うCIワークフロー、手動更新API、Prometheusメトリクス、利用者別認可は別途整備する。
