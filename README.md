# blume-mcp

Blume MCP のドキュメントを環境別に生成・デプロイし、Dispatcher から用途に合う MCP インスタンスを検索するための GitOps リポジトリです。

## 構成と管理単位

1つのリポジトリで文書・共通ランタイム・デプロイ設定を管理し、実行時はDispatcherとBlumeごとのDeployment／Serviceに分離します。Blumeはサービス・担当チーム・公開範囲を単位に分け、ページや小さなカテゴリごとには増やしません。

- `docs/<名前>/`: 配信する文書と、そのBlumeの `mcp.yaml`。
- `architecture/`: 基盤の設計書・実装計画。配信対象には含めません。
- `blume-runtime/`: 全Blumeで共有するビルド・起動方式。
- `dispatcher/`: 接続先の発見・ルーティング・集約MCP。
- `deploy/generated/<環境>.yaml`: 生成した構成と、各Blumeで選択中のイメージ。

Helm releaseは環境ごとに1つです。通常の更新・戻しは対象Blumeのイメージだけを変更します。環境全体を戻す `helm rollback` は、Blume単体の戻しには使用しません。詳細は[運用設計](architecture/operations.md)を参照してください。

## 前提条件

ローカルでの生成・検証には、次のツールが必要です。

- Go 1.20 以上
- Helm 3
- GNU Make
- Node.js 22.12以上（ビルドとローカル更新計画のテスト）

`make integration-test` には `pnpm install --frozen-lockfile` 済みの依存関係も必要です。

Kubernetes へデプロイする場合は、あわせて次の環境が必要です。

- Ingress Controller（例: namespace `ingress-nginx` の `ingress-nginx`）
- `external-dns`、または Ingress ホスト向けのワイルドカード DNS
- cert-manager の `ClusterIssuer`（デフォルト: `letsencrypt-prod`）

## MCPドキュメントを追加する

1. `docs/<MCP名>/` ディレクトリを作成します。`<MCP名>` は Kubernetes の DNS ラベルとして使える名前にしてください。`dispatcher` と `sample-catalog` は基盤用の予約名です。
2. ディレクトリ内に `mcp.yaml` と、少なくとも1つの `.md` または `.mdx` ファイルを配置します。
3. `mcp.yaml` の `metadata.name` をディレクトリ名と一致させます。

既存の [`docs/agent/mcp.yaml`](docs/agent/mcp.yaml) と [`docs/agent/index.md`](docs/agent/index.md) を雛形として利用できます。

```yaml
apiVersion: blume-mcp.openai.example/v1alpha1
kind: MCPDocumentation
metadata:
  name: example
  title: Example MCP Documentation
  description: Example機能と利用方法を検索・参照するMCP
  owner: group:default/platform-team
  lifecycle: production
  tags:
    - example
spec:
  enabled: true
  replicas:
    int: 1
    stg: 1
    prd: 2
  resources:
    requests:
      cpu: 100m
      memory: 128Mi
    limits:
      cpu: 500m
      memory: 512Mi
  dispatcher:
    priority: 100
    aliases:
      - example
      - サンプル
```

## 設定を生成・検証する

通常は対象Blumeを指定して生成ファイルを更新します。`ENV` は `int`、`stg`、`prd`、`TAG` はビルド・push済みイメージの固定タグまたは `sha256:...` を指定します。同期処理そのものはイメージをビルド・pushしません。

```bash
make sync ENV=int INSTANCE=agent TAG=sha-agent-new
# Agentだけ以前のイメージに戻す
make sync ENV=int INSTANCE=agent TAG=sha-agent-previous
# 選択中のイメージをすべて維持して、文書メタデータ・リソース設定を同期する
make sync ENV=int
```

このコマンドは `deploy/generated/<環境>.yaml` とカタログを更新します。`INSTANCE` はイメージ更新の対象です。他のBlumeのイメージは保持しますが、文書の追加・削除や設定変更は全体で同期するため、デプロイ前に差分を確認してください。未知の名前や、未指定の新規Blumeにイメージがない場合は書き込まずに失敗します。

初回、または全Blumeを同じタグに更新する場合に限り、`INSTANCE` を省略して `make sync ENV=int TAG=sha-all` を実行します。既存の生成ファイルは選択中のイメージを記録するためGitで管理します。

全環境の生成ファイルをまとめて更新する場合は、次を実行します。

```bash
make render-all
```

現在の生成ファイルを変更せずに Helm マニフェストを確認する場合は、次を実行します。このコマンドは Kubernetes クラスタへ接続しません。

```bash
make render-local ENV=int
```

Go のテスト、静的解析、Helm Chart の lint、全環境のレンダリング検証をまとめて実行します。

```bash
make test
make integration-test
```

## Dispatcherをローカルで起動する

Dispatcher は Backstage Catalog から MCP インスタンスを取得し、各インスタンスのドキュメントを検索して、問い合わせに適した候補を返します。

最低限、次の環境変数が必要です。

| 環境変数 | 必須 | デフォルト | 説明 |
| --- | --- | --- | --- |
| `ENVIRONMENT` | はい | なし | 対象環境。例: `int` |
| `BACKSTAGE_BASE_URL` | はい | なし | Backstage のベースURL |
| `BACKSTAGE_TOKEN_FILE` | いいえ | なし | Backstage 認証トークンを格納したファイル |
| `HTTP_ADDR` | いいえ | `:8080` | HTTP API の待受アドレス |
| `CATALOG_REFRESH_INTERVAL` | いいえ | `60s` | Catalog の更新間隔 |
| `LLMS_REFRESH_INTERVAL` | いいえ | `5m` | MCPドキュメントの更新間隔 |
| `FETCH_TIMEOUT` | いいえ | `5s` | 外部取得処理のタイムアウト |
| `MCP_CALL_TIMEOUT` | いいえ | `8s` | 下流MCP呼び出し全体の制限（初期化を含む、最大10秒） |
| `MAX_CONTENT_SIZE` | いいえ | `5242880` | 取得するコンテンツの最大バイト数 |
| `ALLOWED_FETCH_HOST_SUFFIX` | いいえ | なし | 追加で許可する取得先ホストのサフィックス |
| `ROUTER_TOP_K` | いいえ | `3` | デフォルトで返す候補数（1〜10） |
| `ROUTER_MIN_SCORE` | いいえ | `0.20` | 候補として採用する最小スコア |
| `ROUTER_AMBIGUITY_DELTA` | いいえ | `0.05` | 複数候補を曖昧とみなすスコア差 |

起動例:

```bash
cd dispatcher
ENVIRONMENT=int \
BACKSTAGE_BASE_URL=https://backstage.example.com \
HTTP_ADDR=127.0.0.1:8080 \
go run ./cmd/dispatcher
```

Backstage が認証を必要とする場合は、トークンを直接環境変数へ設定せず、ファイルを用意して `BACKSTAGE_TOKEN_FILE` にそのパスを指定してください。

## Dispatcher HTTP APIを利用する

以降の例では、Dispatcher が `127.0.0.1:8080` で起動しているものとします。

### 生存確認

```bash
curl http://127.0.0.1:8080/healthz
```

### 準備完了確認

初回の Catalog 読み込みが完了していない場合、`/readyz` は HTTP 503 と `{"status":"not_ready"}` を返します。

```bash
curl -i http://127.0.0.1:8080/readyz
```

### MCPインスタンス一覧

```bash
curl http://127.0.0.1:8080/v1/instances
```

### 問い合わせのルーティング

`topK` は省略可能です。省略時は `ROUTER_TOP_K` の値が使われます。

```bash
curl -X POST http://127.0.0.1:8080/v1/route \
  -H 'Content-Type: application/json' \
  -d '{"query":"Agentの認証設定","topK":3}'
```

レスポンスには、Catalog の世代、データが古いかどうかを示す状態、スコア順の候補が含まれます。

```json
{
  "generation": "...",
  "stale": false,
  "candidates": [
    {
      "name": "agent",
      "score": 0.8,
      "reason": "...",
      "mcpUrl": "https://..."
    }
  ]
}
```

## Docker Desktopのint環境で試す

サンプル文書を含む Agent／Server、Dispatcher、試用用 Catalog をまとめて起動できます。

```bash
make deploy-local
```

このターゲットは Docker context `desktop-linux`、Kubernetes context `docker-desktop`、namespace `blume-mcp-int` を明示して使用します。ローカルでイメージをビルドし、Helm で配置したあと、MCP検索とDispatcherのルーティングを確認します。

接続先、前提条件、証明書、再デプロイ・削除の手順は [ローカルデプロイ手順](deploy/local/README.md) を参照してください。サンプル Catalog は固定データを返す試用用サーバーです。

## DispatcherをMCPの共通入口にする

MCPクライアントのStreamable HTTP接続先を `https://dispatcher.<環境>.<ドメイン>/mcp` に設定します。次の読み取り専用ツールを利用できます。

| ツール | 引数 | 内容 |
| --- | --- | --- |
| `list_mcp_servers` | なし | 公開URL付きの一覧と更新状態 |
| `route_query` | `query`, 任意の `topK` | 候補と理由 |
| `search` | `query` | 上位候補を検索。曖昧な場合は最大2つへ並列問い合わせ |
| `get_page` | `server`, `path` | 指定ページの取得。検索結果の `server` と `route` を渡す |

検索結果には `generation`、`stale`、`results`、`errors`、`partial` が含まれます。1つの検索先が失敗しても成功した結果を返し、全検索先が失敗した場合はMCPツール結果の `isError` を立てます。候補なしは空結果です。下流呼び出しは登録済み内部Service URLだけを使い、全体の制限は10秒です。

Dispatcherはセッションを保持しないJSON応答のStreamable HTTPを実装しています。対応プロトコルは `2025-03-26`／`2025-06-18`、GETによるSSE購読は405を返します。下流のJSON／SSE応答はどちらも受信できます。

通常のHelm Chartでも、対象環境の `deploy/env/<環境>.yaml` に次を設定するとDispatcherを配置できます。接続先とイメージを設定するまでは無効です。

```yaml
dispatcher:
  enabled: true
  image: registry.example.com/blume-mcp/dispatcher:sha-dispatcher
  host: dispatcher.int.mcp.example.com
  replicas: 2
  backstageBaseUrl: http://backstage.blume-mcp-int.svc.cluster.local:7007
  backstageTokenSecret: backstage-readonly # tokenキーを持つ既存Secret。認証不要なら空文字
```

Dispatcherのバージョンはこの設定で独立して固定され、Blumeの `make sync` では変更されません。

## CIからデプロイする

`make deploy` は誤操作防止のため CI 専用です。クラスタを変更せずに確認する場合は `make render-local`、Docker Desktopで試す場合は `make deploy-local` を使用してください。

CI では `CI=1` を設定し、対象環境とイメージタグを指定して実行します。

```bash
CI=1 make deploy ENV=int INSTANCE=agent TAG=sha-agent-new
```

デプロイ処理では、テスト、生成ファイルの同期、Helm Chart の検証、`helm upgrade --install` が順番に実行されます。

## 現在の制約

Helm release単位の独立した承認・ロールバックは未分離です。必要になった段階でBlume単位のreleaseへ分割します。Dispatcherの手動更新API・Prometheusメトリクス・利用者ごとの認可は未実装です。異なる公開権限の文書は同じDispatcherに登録せず、既存のIngress／認証基盤の公開範囲に合わせて配置してください。
