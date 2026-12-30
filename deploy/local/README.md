# Docker Desktop int サンプル

`blume-mcp-int` namespace に、有効な `docs/<名前>` ごとのBlumeとDispatcher／サンプルCatalogを配置します。初期状態は次の4つのDeploymentです。

| Deployment | 内容 | 接続先 |
| --- | --- | --- |
| `blume-agent` | 認証設定・ジョブ実行のサンプル文書3ページとMCP | <https://agent.int.blume.localhost> |
| `blume-server` | デプロイ・障害調査のサンプル文書3ページとMCP | <https://server.int.blume.localhost> |
| `blume-dispatcher` | 文書から適切なMCPを選び検索する共通入口 | <https://dispatcher.int.blume.localhost/mcp> |
| `blume-sample-catalog` | Backstage Catalog API形式の固定データ2件 | クラスタ内のみ |

Agent／Server の MCP URL はそれぞれ上記のホストの `/mcp` です。
Dispatcherの `/mcp` は一覧・振り分け・検索・ページ取得の4ツールを提供します。HTTPの `/v1/instances` と `/v1/route` も利用できます。
Agentの業務APIは架空のサンプル仕様で、ジョブ実行やトークン発行は行いません。

文書をブラウザーで見るだけなら、証明書の確認が不要な [AgentのHTTP URL](http://agent.int.blume.localhost) と [ServerのHTTP URL](http://server.int.blume.localhost) も利用できます。

## 前提条件

- Docker Desktop の Kubernetes が起動し、context `docker-desktop` が存在すること。
- Docker context `desktop-linux`、Go、Node.js、Helm、kubectl、OpenSSL、Make が利用できること。
- ローカルでビルドしたイメージを利用できるDocker Desktopの構成。この環境ではcontainerd image storeとkindの3ノード構成で検証。
- 既存の `traefik-int` IngressClass がlocalhostの80/443番ポートに公開されていること。
- そのIngress Controllerが `blume-mcp-int` を監視していること。今回の配置では既存Traefikの監視namespaceに追加済み。
- 既存IngressのnamespaceとPodラベルは [values.yaml](chart/values.yaml) の `ingressSource` に設定済み。この手順はIngress Controllerをインストール・更新しません。

## デプロイと確認

リポジトリのルートから実行します。

```bash
make deploy-local
make smoke-local
kubectl --context docker-desktop -n blume-mcp-int get pods,services,ingress
```

`deploy-local` は既存のテスト、Chartの検証、ローカルイメージのビルド、Helmの更新、HTTPS経由の動作確認を実行します。通常の `deploy/env`、`deploy/generated`、`catalog/generated` を上書きしません。

Helm releaseは `blume-mcp`。タグは文書とビルド入力のハッシュから作り、同じ内容のイメージは再利用します。Agentの文書だけを更新した場合、ServerとDispatcherのイメージは変わりません。新しい `docs/<名前>` も設定から取り込みます。イメージは外部レジストリにpushしません。

初回の全体デプロイ後、対象を限定することもできます。

```bash
INSTANCE=agent make deploy-local
INSTANCE=dispatcher make deploy-local
# 明示タグで更新・以前のローカルイメージへ戻す
INSTANCE=agent LOCAL_TAG=agent-v2 make deploy-local
INSTANCE=agent LOCAL_TAG=agent-v1 make deploy-local
```

対象以外のイメージは配置済みreleaseから維持します。`LOCAL_TAG` がローカルに存在する場合は再利用し、上書きしません。新しいビルドには新しいタグを指定してください。`INSTANCE` はイメージの更新対象であり、文書の削除やreplicasなどの設定変更は全体で同期されます。

ローカル用ワイルドカード証明書はHelmで生成し、Secret `blume-local-tls` に保存します。以前の個別ホスト証明書は初回更新時に置き換わります。HTTPSをブラウザーで開く場合は自己署名証明書の確認が必要です。動作確認スクリプトはこの証明書をクラスタから取得して検証し、OSの信頼設定は変更しません。

curlでAPIを試す場合も、この証明書を指定できます。

```bash
kubectl --context docker-desktop -n blume-mcp-int get secret blume-local-tls \
  -o jsonpath='{.data.tls\.crt}' | openssl base64 -d -A > /tmp/blume-int.crt

curl --cacert /tmp/blume-int.crt \
  https://dispatcher.int.blume.localhost/v1/route \
  -H 'Content-Type: application/json' \
  -d '{"query":"Agentの認証設定","topK":1}'
```

`Agentの認証設定` は `blume-mcp-agent`、`Serverのデプロイ` は `blume-mcp-server` を返します。

`*.localhost` の名前解決に対応しないクライアントでは、curlに `--resolve dispatcher.int.blume.localhost:443:127.0.0.1` を追加してください。MCPクライアントには上記の証明書をそのクライアントの方法で信頼させる必要があります。

## サンプルの削除

```bash
helm uninstall blume-mcp --kube-context docker-desktop --namespace blume-mcp-int
```

Namespaceとローカルのビルドイメージは残ります。
既存Traefikの監視namespaceに追加した `blume-mcp-int` も残ります。
