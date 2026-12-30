# BlumeマルチMCPプラットフォーム Implementation Plan

> 2026-09-26更新: 文書配置、対象別イメージ更新・戻し、ローカルビルド、集約MCPの現在の運用契約は [operations.md](operations.md) とREADMEを参照。本書の共通タグ更新・未実装項目の記述より、そちらを優先する。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `docs/<name>/` を追加して同期コマンドを実行すると、Blume製MCPサーバーがフォルダ単位でKubernetesへ追加され、Go製Dispatcherが問い合わせを適切なMCPへ振り分け、Backstageで全サービスを参照できる基盤を構築する。

**Architecture:** Gitを唯一の構成ソースとし、同期処理が `docs/*/mcp.yaml` を検証して生成valuesとBackstageカタログを作る。Helmは生成valuesを反復してBlume Deployment/Service/Ingressを作成し、DispatcherはBackstage Catalog APIから接続先を発見して各サイトの `llms.txt` を定期取得・索引化する。

**Tech Stack:** Blume 1.5系、Node.js 22.12以上、Go 1.25以上、Model Context Protocol Streamable HTTP、Backstage、Helm 3、Kubernetes、Ingress、PostgreSQL（Backstage）、OCIイメージレジストリ。

**Spec:** 本書「第1部 設計仕様」

## Global Constraints

- Kubernetes namespaceは必ず `blume-mcp-<env>` とし、`env` は `int`、`stg`、`prd` のいずれかだけを許可する。
- `env` 未指定時は `int` とする。
- `docs/` の直下1階層をMCP単位とし、ディレクトリ名はDNSラベルとして有効な小文字英数字とハイフンのみ、先頭末尾は英数字、最大40文字とする。
- 1つの `docs/<name>/` から1つのBlume Deployment、Service、Ingress、Backstage Componentを生成する。
- Blume MCPはオプトインとする。`docs/<name>/mcp.yaml` の `enabled: true` があるフォルダだけをデプロイ対象にする。
- Blume MCPはStreamable HTTPの `/mcp`、`/llms.txt`、`/llms-full.txt`、`/.well-known/mcp.json`、`/healthz` を同一ホストで公開する。
- Ingressホスト名は `<name>.<env>.<baseDomain>`、Dispatcherは `dispatcher.<env>.<baseDomain>`、Backstageは `backstage.<env>.<baseDomain>` とする。
- DispatcherはBackstageをカタログ／ディスカバリの参照元として使い、Kubernetes APIを直接参照しない。
- Backstageは実行時ルーティングの可用性を直接担わない。Dispatcherは最後に成功したカタログと索引をメモリに保持し、Backstageや個別MCPの一時障害時も縮退動作する。
- 秘密情報をGit、ConfigMap、生成values、ログへ出力しない。SecretまたはExternal Secrets相当から注入する。
- すべてのコンテナは非root、read-only root filesystem、固定イメージタグ（`latest` 禁止）で動かす。
- 実装ではテストを先に追加し、各タスク終了時に独立して検証可能な状態にする。

---

# 第1部 設計仕様

## 1. 結論と実現可能性

この構成は実現可能である。Blumeは `llms.txt` と `llms-full.txt` を生成でき、MCPを有効化するとStreamable HTTPの `/mcp` と4つの読み取り専用ツール（`search_docs`、`get_page`、`list_pages`、`get_navigation`）を提供する。MCPは静的出力では動かないため、KubernetesではNodeアダプターを使ったserver outputで起動する必要がある。Blume公式要件ではNode.js 22.12以上が必要である。

唯一の注意点は、Helmテンプレートが任意のリポジトリディレクトリを直接走査できないことだ。Helmの `.Files` はチャートに同梱されたファイルだけを参照でき、親チャート外のファイルは読めない。このため、次の二段階を正式仕様とする。

1. `make sync ENV=int` が `docs/*/mcp.yaml` を走査・検証し、`deploy/generated/int.yaml` と `catalog/generated/int/*.yaml` を決定的に生成する。
2. `helm upgrade --install` が生成valuesの `instances` 配列を反復し、フォルダ単位のKubernetesリソースを作る。

この方式なら、新しいフォルダの追加後にdeploy/syncするだけでPod、Service、Ingress、Backstageエンティティが増える。フォルダ削除時は生成valuesから消えるため、次回Helm upgradeで対応リソースも削除される。削除は差分レビューと明示的な確認をCIで必須にする。

### 公式仕様の根拠

- [Blume AI設定](https://useblume.dev/docs/configuration/ai): `llms.txt`、MCPの有効化、`/mcp`、server output要件、ディスカバリ文書。
- [Blume Deployment](https://useblume.dev/docs/deployment): Nodeアダプターを含むデプロイ方式。
- [Blume GitHub README](https://github.com/haydenbleasel/blume): Node.js要件とAI-ready機能。
- [Helm: Accessing Files Inside Templates](https://docs.helm.sh/docs/v3/chart_template_guide/accessing_files/): `.Files` のスコープ制約。
- [Backstage Software Catalog](https://backstage.io/docs/features/software-catalog/): Git上のmetadata YAMLを収集するカタログモデル。
- [Backstage Descriptor Format](https://backstage.io/docs/features/software-catalog/descriptor-format/): `catalog-info.yaml` の標準形式。

## 2. 採用アプローチ

### 採用: 共有Blumeランタイムイメージ + インスタンス別コンテンツイメージ + 生成values

Blumeの依存関係と起動方式は共通化し、各 `docs/<name>` はビルド時に個別OCIイメージへ焼き込む。各MCPは独立Deploymentとして動かす。同期処理が全インスタンスを列挙し、1つのHelm releaseでまとめて管理する。

利点:

- フォルダ追加の運用が単純で再現可能。
- インスタンスごとの障害、スケール、ロールアウトを分離できる。
- Pod起動時にGitや外部ストレージをマウントしないため、実行環境が不変になる。
- `llms.txt` と検索索引がコンテンツと同じイメージに固定される。

代替案として、全ドキュメントを1コンテナに収容する方式はPod数を減らせるが、障害分離と個別Ingress要件を満たしにくいため採用しない。フォルダごとに個別Helm releaseを作る方式は独立性が高いが、release数とGitOps設定が増えるため初期版では採用しない。将来、チームごとの独立リリースが必要になった場合はArgo CD ApplicationSetまたはFluxへ移行できるよう、`mcp.yaml` の契約を維持する。

## 3. 全体アーキテクチャ

```text
Git repository
  docs/<name>/{mcp.yaml, Markdown/MDX}
        |
        v
  tools/sync (validate + discover + generate)
        |------------------------|
        v                        v
  deploy/generated/<env>.yaml   catalog/generated/<env>/*.yaml
        |                        |
        v                        v
      Helm                  Backstage Catalog
        |                        |
        |                        | Catalog API
        v                        v
  +----------------+       +------------------+
  | Blume MCP Pods |<------| Go Dispatcher    |
  | agent, server… | /mcp  | discovery/index  |
  | /llms.txt      |------>| router/proxy     |
  +-------+--------+       +--------+---------+
          |                         |
          v                         v
  Ingress + DNS             Ingress + DNS
  <name>.<env>.<domain>     dispatcher.<env>.<domain>
```

### コンポーネント責務

| コンポーネント | 責務 | 永続状態 |
|---|---|---|
| `tools/sync` | フォルダ検出、設定検証、生成values・カタログ生成、差分表示 | なし |
| Blume instance | 人間向けDocs、`llms.txt`、個別MCPツール | ビルド済みイメージのみ |
| Dispatcher | カタログ同期、`llms.txt`取得、索引化、候補選択、MCP転送 | 初期版はメモリ、再構築可能 |
| Backstage | 所有者、ライフサイクル、タグ、URL、関係のカタログ表示 | PostgreSQL |
| Helm chart | Namespace内のKubernetesリソース生成 | Helm release |
| Ingress Controller / DNS | TLS終端とホスト名解決 | クラスタ側管理 |

## 4. リポジトリ構成

```text
.
├── README.md
├── Makefile
├── package.json
├── pnpm-lock.yaml
├── docs
│   ├── agent
│   │   ├── mcp.yaml
│   │   ├── index.md
│   │   └── guides
│   │       └── overview.md
│   └── server
│       ├── mcp.yaml
│       └── index.md
├── blume-runtime
│   ├── Dockerfile
│   ├── package.json
│   ├── blume.config.ts
│   └── scripts
│       └── build-instance.mjs
├── dispatcher
│   ├── cmd/dispatcher/main.go
│   ├── internal/catalog
│   ├── internal/config
│   ├── internal/fetcher
│   ├── internal/index
│   ├── internal/mcpclient
│   ├── internal/router
│   ├── internal/server
│   ├── internal/telemetry
│   ├── testdata
│   ├── Dockerfile
│   ├── go.mod
│   └── go.sum
├── backstage
│   ├── app-config.yaml
│   ├── app-config.production.yaml
│   ├── catalog-info.yaml
│   ├── Dockerfile
│   └── packages
├── catalog
│   ├── base
│   │   ├── system.yaml
│   │   ├── dispatcher.yaml
│   │   └── backstage.yaml
│   └── generated
│       ├── int
│       ├── stg
│       └── prd
├── deploy
│   ├── chart
│   │   ├── Chart.yaml
│   │   ├── values.yaml
│   │   ├── values.schema.json
│   │   └── templates
│   │       ├── namespace.yaml
│   │       ├── blume.yaml
│   │       ├── dispatcher.yaml
│   │       ├── backstage.yaml
│   │       ├── networkpolicy.yaml
│   │       ├── serviceaccount.yaml
│   │       └── tests.yaml
│   ├── env
│   │   ├── int.yaml
│   │   ├── stg.yaml
│   │   └── prd.yaml
│   └── generated
├── tools
│   └── sync
│       ├── main.go
│       └── main_test.go
└── .github/workflows
    ├── validate.yaml
    ├── build-images.yaml
    └── deploy.yaml
```

## 5. MCPインスタンス定義

各フォルダに次の `mcp.yaml` を必須とする。

```yaml
apiVersion: blume-mcp.openai.example/v1alpha1
kind: MCPDocumentation
metadata:
  name: agent
  title: Agent MCP Documentation
  description: Agent機能と利用方法を検索・参照するMCP
  owner: group:default/platform-team
  lifecycle: production
  tags:
    - agent
    - documentation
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
      - agent
      - エージェント
```

検証規則:

- `metadata.name` は親ディレクトリ名と完全一致する。
- `metadata.title`、`metadata.description`、`metadata.owner`、`metadata.lifecycle` は必須。
- `spec.enabled` は必須boolean。
- `replicas` は環境ごとに0以上10以下。`prd` のenabled instanceは1以上。
- `resources.requests` と `resources.limits` は必須。
- `dispatcher.priority` は0〜1000。大きい値を同点時の優先に使う。
- aliasは正規化後に他インスタンスと重複してもよいが、同期時にwarningを出す。
- Markdown/MDXが1つもないenabledフォルダはエラーにする。

## 6. Blumeランタイム

各イメージのビルド時に `DOCS_INSTANCE=<name>` と `SITE_URL=https://<name>.<env>.<baseDomain>` を渡し、共通 `blume.config.ts` が対象フォルダだけをcontent sourceにする。

```ts
import { defineConfig } from "blume";

const name = process.env.DOCS_INSTANCE;
const site = process.env.SITE_URL;

if (!name || !site) {
  throw new Error("DOCS_INSTANCE and SITE_URL are required");
}

export default defineConfig({
  title: process.env.DOCS_TITLE ?? name,
  description: process.env.DOCS_DESCRIPTION,
  content: {
    sources: [{ type: "filesystem", root: `../docs/${name}` }],
  },
  deployment: {
    output: "server",
    adapter: "node",
    site,
  },
  ai: {
    llmsTxt: { enabled: true },
    mcp: {
      enabled: true,
      route: "/mcp",
      name,
    },
  },
});
```

Blumeのバージョンはlockfileとコンテナで固定する。`mcp.yaml` はBlumeのコンテンツに含めない。Docker build contextはリポジトリルートとし、ビルド対象フォルダと共通ランタイムだけを最終イメージへ含める。最終イメージはNode.js 22.12以上、非rootユーザー、ポート4321、`NODE_ENV=production` とする。

Readiness probeは `GET /llms.txt`、liveness probeは軽量な `GET /healthz` を使う。Blumeが `/healthz` を提供しない場合はNodeアダプターの前段に薄いhealth handlerを追加する。MCPの初期化リクエストをprobeに使ってはならない。

## 7. 同期処理と生成values

`tools/sync` はGo標準ライブラリとYAMLライブラリ1つだけで実装する。入力は `--env`、`--base-domain`、`--registry`、`--image-tag`。`--env` 省略時は `int`。

処理順:

1. `docs/` 直下を辞書順で列挙する。
2. 隠しフォルダ、通常ファイル、`_` 始まりの共有フォルダを除外する。
3. 各 `mcp.yaml` をstrict decodeし、未知フィールドをエラーにする。
4. enabled instanceだけを生成対象にする。
5. ホスト、Service名、イメージ名、`llms.txt` URL、MCP URLを計算する。
6. `deploy/generated/<env>.yaml` を安定したキー順で生成する。
7. `catalog/generated/<env>/<name>.yaml` と同階層の `index.yaml` を生成する。
8. 前回生成物との差分を表示し、`--check` 時は差分があれば終了コード1を返す。
9. 検証に失敗した場合は一切の生成物を更新しない。

生成values例:

```yaml
environment: int
namespace: blume-mcp-int
baseDomain: mcp.example.com
instances:
  - name: agent
    title: Agent MCP Documentation
    image: registry.example.com/blume-mcp/agent:sha-0123456
    host: agent.int.mcp.example.com
    replicas: 1
    mcpPath: /mcp
    llmsPath: /llms.txt
    catalogEntityRef: component:default/blume-mcp-agent
    resources:
      requests: { cpu: 100m, memory: 128Mi }
      limits: { cpu: 500m, memory: 512Mi }
```

`make sync` は生成だけ、`make deploy` は `sync`、`helm lint`、`helm template`、`helm upgrade --install --atomic --wait` を順番に実行する。実環境への変更はCIの承認環境から行い、ローカルの既定コマンドはrenderまでとする。

## 8. Kubernetes / Helm設計

### Releaseとnamespace

- Release名: `blume-mcp`
- Namespace: `blume-mcp-{{ .Values.environment }}`
- `environment` 既定値: `int`
- values schemaで `int|stg|prd` 以外を拒否する。
- Namespaceはchartで作成可能にするが、組織標準で別管理の場合は `namespace.create=false` を使う。

### Blumeリソース

`templates/blume.yaml` は `.Values.instances` をrangeし、各instanceについて以下を生成する。

- `Deployment/blume-<name>`
- `Service/blume-<name>`
- `Ingress/blume-<name>`
- `PodDisruptionBudget/blume-<name>`（replicasが2以上の場合）

共通label:

```yaml
app.kubernetes.io/name: blume-mcp
app.kubernetes.io/instance: <name>
app.kubernetes.io/component: documentation-mcp
app.kubernetes.io/part-of: blume-mcp-platform
blume-mcp.openai.example/environment: <env>
```

ServiceはClusterIP、port 80からtargetPort 4321へ転送する。IngressはTLSを必須とし、`ingressClassName`、TLS Secret、cert-manager annotationは環境valuesから与える。ワイルドカード証明書 `*.int.<baseDomain>` などを推奨する。

DNSは次のいずれかで実現する。

- 推奨: external-dnsがIngress `spec.rules[].host` からDNSレコードを自動生成する。
- 代替: `*.int.<baseDomain>`、`*.stg.<baseDomain>`、`*.prd.<baseDomain>` のワイルドカードDNSをIngress Controllerへ向ける。

HelmはDNSプロバイダ自体を構成しない。クラスタ前提条件としてIngress Controller、DNS、TLS issuerをREADMEに明記する。

### NetworkPolicy

- Ingress ControllerからBlume、Dispatcher、Backstageへのingressを許可する。
- DispatcherからBlume ServiceとBackstage Serviceへのegressを許可する。
- BackstageからPostgreSQL、許可済みGitホストへのegressを許可する。
- その他のnamespace内通信はdenyを基本とする。

## 9. Backstageカタログ設計

BackstageはカタログのUIと所有関係の管理に使う。ルーティング用のメタデータはComponent annotationに格納する。独自KindやBackstageプラグインは初期版では作らない。

生成されるComponent例:

```yaml
apiVersion: backstage.io/v1alpha1
kind: Component
metadata:
  name: blume-mcp-agent
  title: Agent MCP Documentation
  description: Agent機能と利用方法を検索・参照するMCP
  tags: [agent, documentation, mcp, blume]
  annotations:
    blume-mcp.openai.example/enabled: "true"
    blume-mcp.openai.example/environment: "int"
    blume-mcp.openai.example/mcp-url: "http://blume-agent.blume-mcp-int.svc.cluster.local/mcp"
    blume-mcp.openai.example/public-mcp-url: "https://agent.int.mcp.example.com/mcp"
    blume-mcp.openai.example/llms-url: "http://blume-agent.blume-mcp-int.svc.cluster.local/llms.txt"
    blume-mcp.openai.example/priority: "100"
    blume-mcp.openai.example/aliases: "agent,エージェント"
  links:
    - url: https://agent.int.mcp.example.com
      title: Documentation
    - url: https://agent.int.mcp.example.com/.well-known/mcp.json
      title: MCP Discovery
spec:
  type: mcp-server
  lifecycle: production
  owner: group:default/platform-team
  system: blume-mcp-platform
```

Backstageにはさらに次を登録する。

- `System/blume-mcp-platform`
- `Component/blume-mcp-dispatcher`
- `Component/blume-mcp-backstage`
- 各 `Component/blume-mcp-<name>`
- 所有者Groupは組織の既存カタログを参照する。検証環境用には `Group/platform-team` を同梱してよい。

Backstageへの取り込みは、環境ごとにGit上の `catalog/generated/<env>/index.yaml` を1つのLocationとして登録し、indexから同環境の各Componentへ相対参照させる。Backstageは真実の一次ソースではなくGit由来の読み取りモデルとして扱う。

## 10. Go製Dispatcher

### 外部インターフェース

Dispatcherは次を提供する。

| Method / Path | 用途 |
|---|---|
| `POST /v1/route` | 問い合わせに対する候補MCP一覧とスコア理由を返す |
| `POST /mcp` | 集約MCPのStreamable HTTP endpoint |
| `GET /v1/instances` | 現在有効なMCP、同期状態、索引世代を返す |
| `POST /-/refresh` | 管理者認証済みの手動再同期 |
| `GET /healthz` | プロセス生存確認 |
| `GET /readyz` | 初回カタログと索引同期完了確認 |
| `GET /metrics` | Prometheusメトリクス |

`POST /v1/route`:

```json
{
  "query": "Agentの認証設定を知りたい",
  "topK": 3
}
```

```json
{
  "generation": "2026-08-28T12:00:00Z/42",
  "candidates": [
    {
      "name": "agent",
      "score": 0.91,
      "reason": "title, alias and llms sections matched",
      "mcpUrl": "https://agent.int.mcp.example.com/mcp"
    }
  ]
}
```

### 内部インターフェース

```go
type Instance struct {
	Name        string
	Title       string
	Description string
	MCPURL      string
	LLMSURL     string
	Priority    int
	Aliases     []string
}

type Catalog interface {
	ListInstances(ctx context.Context) ([]Instance, error)
}

type Document struct {
	Instance string
	Title    string
	URL      string
	Section  string
	Text     string
}

type Index interface {
	Replace(ctx context.Context, generation string, docs []Document) error
	Search(ctx context.Context, query string, limit int) ([]Match, error)
}

type Router interface {
	Route(ctx context.Context, query string, topK int) ([]Candidate, error)
}

type MCPClient interface {
	CallTool(ctx context.Context, endpoint, tool string, arguments json.RawMessage) (json.RawMessage, error)
}
```

### カタログ同期

DispatcherはBackstage Catalog APIを60秒間隔（設定可能）で照会し、次の条件をすべて満たすComponentだけを採用する。

- `spec.type=mcp-server`
- annotation `enabled=true`
- annotation `environment` が自身の `ENVIRONMENT` と一致
- MCP URLとllms URLが構文上有効
- URLのhostが許可されたcluster domainまたは許可リストに一致

SSRF対策として、カタログ内の任意URLを無条件にfetchしてはならない。既定では `*.blume-mcp-<env>.svc.cluster.local` のHTTPだけを許可し、public URLは表示用に限定する。

### `llms.txt` 取得

- 同期直後と5分間隔で取得する。
- request timeout 5秒、body上限5MiB、最大2回retry、指数backoff + jitter。
- `ETag` と `Last-Modified` を保存し、条件付きGETを使う。
- content typeが `text/plain` または `text/markdown` でない場合は拒否する。
- 取得成功した全instanceから新しい索引を別領域に構築し、完了後にatomic swapする。
- 一部instanceが失敗した場合はそのinstanceの直前の成功版を残す。
- 初回同期で全instanceが失敗した場合だけreadinessをfalseにする。

### ルーティングアルゴリズム（初期版）

外部LLMを必須にせず、決定的なローカル検索で始める。

1. Unicode NFKC、lowercase、空白正規化を行う。
2. instanceのname、title、description、aliasesに対する完全一致・部分一致を高く加点する。
3. `llms.txt` の見出しと説明を文書単位に分割し、BM25で検索する。
4. instanceごとに上位3文書のスコアを集約する。
5. `priority` は同点解消にだけ使い、低関連度を逆転させない。
6. top scoreが `ROUTER_MIN_SCORE` 未満なら候補なしを返す。
7. top 2の差が `ROUTER_AMBIGUITY_DELTA` 未満なら両方を候補として返す。

初期実装はGoの軽量なインメモリ索引を使う。永続Vector DB、Embedding API、LLM分類器は必要性が測定できるまで導入しない。

### 集約MCPの挙動

Dispatcherの `/mcp` は次の読み取り専用ツールを公開する。

- `list_mcp_servers`: カタログ済みinstance一覧を返す。
- `route_query`: 問い合わせに合う候補MCPと理由を返す。
- `search`: 上位候補を選び、そのBlume MCPの `search_docs` を呼び出す。
- `get_page`: `server` と `path` を必須にし、指定Blume MCPの `get_page` を呼び出す。

`search` は候補が曖昧な場合、上位最大2サーバーへ並列に問い合わせ、結果に `server` を付けて返す。無制限fan-outは禁止する。下流MCP call timeoutは8秒、全体deadlineは10秒。書き込み系ツールは公開しない。

### エラー契約

- 入力不正: HTTP 400 / MCP InvalidParams
- 候補なし: HTTP 200で空配列 / MCPでは説明付き空結果
- Backstage同期障害: 最終成功スナップショットを使用し、`stale=true`
- 個別MCP障害: 他候補があれば部分結果、なければHTTP 502 / MCP InternalError
- timeout: HTTP 504、instance名を構造化ログに記録
- 内部URL、token、レスポンス本文全体をエラーログへ出さない

## 11. 設定値

Dispatcher環境変数:

```text
ENVIRONMENT=int
BACKSTAGE_BASE_URL=http://backstage.blume-mcp-int.svc.cluster.local:7007
BACKSTAGE_TOKEN_FILE=/var/run/secrets/backstage/token
CATALOG_REFRESH_INTERVAL=60s
LLMS_REFRESH_INTERVAL=5m
FETCH_TIMEOUT=5s
MCP_CALL_TIMEOUT=8s
ROUTER_TOP_K=3
ROUTER_MIN_SCORE=0.20
ROUTER_AMBIGUITY_DELTA=0.05
ALLOWED_FETCH_HOST_SUFFIX=.blume-mcp-int.svc.cluster.local
LOG_LEVEL=info
```

Helm valuesは秘密でない値だけを持つ。tokenは既存Secret名を参照し、Podにread-only volumeとしてマウントする。

## 12. セキュリティ

- 外部IngressにはTLSを必須化する。
- Dispatcherの `/v1/route` と `/mcp` は組織の認証proxy、OAuth2 Proxy、またはIngress認証を通す。`/healthz` は認証不要、`/-/refresh` は管理者だけに許可する。
- Backstageは公式の認証providerを構成し、guest accessをprdで無効化する。
- DispatcherからのBackstage API呼び出しはread-only service tokenを使う。
- NetworkPolicyとURL allowlistの両方でSSRFを防ぐ。
- コンテナに `runAsNonRoot: true`、`allowPrivilegeEscalation: false`、`readOnlyRootFilesystem: true`、`seccompProfile: RuntimeDefault`、全capability dropを設定する。
- image digest、SBOM、脆弱性scan、署名検証をCI/CDの段階ゲートにする。
- `llms.txt` に秘密や個人情報を置かない。公開範囲はDocs/Ingressの認可範囲と一致させる。

## 13. 可観測性と運用

最低限のメトリクス:

```text
dispatcher_catalog_refresh_total{result}
dispatcher_catalog_instances
dispatcher_llms_fetch_total{instance,result}
dispatcher_llms_fetch_duration_seconds{instance}
dispatcher_index_documents
dispatcher_route_total{result,instance}
dispatcher_route_duration_seconds
dispatcher_mcp_call_total{instance,tool,result}
dispatcher_mcp_call_duration_seconds{instance,tool}
```

ログはJSONで `request_id`、`instance`、`tool`、`duration_ms`、`result`、`catalog_generation` を含める。query本文は既定でログに残さず、長さとhashだけを記録する。

推奨アラート:

- catalog refreshが15分以上成功していない。
- enabled instanceの `llms.txt` 取得が3回連続失敗。
- Dispatcher 5xx率が5分で2%超。
- MCP p95 latencyが10分で8秒超。
- Deployment unavailable replicasが5分継続。

## 14. CI/CDフロー

Pull Request:

1. `tools/sync --env int --check` でmetadataと生成物を検証。
2. 全 `docs/*` に対してBlume build、リンク検証、`llms.txt` 存在確認。
3. Go unit/integration test、race test、static analysis。
4. `helm lint`、3環境の `helm template`、schema検証。
5. 生成manifestに対するpolicy検証。
6. 追加・変更・削除されるMCP instance一覧をPR summaryへ表示。

Merge後:

1. 変更されたdocs instanceだけを内容hashベースのタグでbuild/pushする。
2. DispatcherとBackstageは該当ソース変更時だけbuild/pushする。
3. `int` 用生成valuesへdigest固定のimage参照を書き込む。
4. Helm dry-run差分を保存する。
5. `int` へ `--atomic --wait` でデプロイ。
6. smoke test成功後、同じGit commitとlockfileからstg、prd用イメージを承認付きで再現ビルドする。`deployment.site` が絶対URLとしてビルド成果物へ入るため環境間でdigestは異なるが、各環境ではdigest固定でデプロイする。

削除検知時は自動適用せず、PRラベルまたは保護環境の承認を必須にする。

## 15. テスト戦略

### Unit

- sync: ディレクトリ列挙、strict YAML、命名、既定env、安定順序、disabled除外。
- catalog: Backstageレスポンスのfilter、annotation validation、URL allowlist。
- fetcher: ETag、body上限、timeout、部分失敗、atomic swap。
- router: alias一致、日本語query、同点、閾値、曖昧候補。
- MCP client: initialize、tool call、protocol error、timeout。

### Integration

- `httptest.Server` でBackstageと2つのBlume MCPを模擬し、catalog → fetch → route → tool proxyを通す。
- 同期中に1台が500を返しても以前の索引が残ることを検証する。
- 悪意あるcatalog URL（loopback、metadata IP、外部host）が拒否されることを検証する。

### Helm

- env未指定でnamespaceが `blume-mcp-int`。
- `int|stg|prd` 以外がschema error。
- instance 2件からDeployment/Service/Ingressが各2件。
- host、TLS、labels、resources、securityContextが期待通り。
- disabled instanceがmanifestに出ない。

### End-to-End

kindまたはk3dに `agent` と `server` をデプロイし、次を確認する。

```bash
curl -fsS https://agent.int.mcp.example.com/llms.txt
curl -fsS https://agent.int.mcp.example.com/.well-known/mcp.json
curl -fsS https://dispatcher.int.mcp.example.com/readyz
curl -fsS -X POST https://dispatcher.int.mcp.example.com/v1/route \
  -H 'content-type: application/json' \
  -d '{"query":"agent authentication","topK":2}'
```

テスト環境ではローカルDNSまたはIngress host mappingを用い、本番DNSへ変更を加えない。

## 16. 受け入れ条件

- `ENV` 未指定の `make render` が `blume-mcp-int` namespaceを生成する。
- `docs/agent` と `docs/server` がある状態で、各1つのDeployment/Service/Ingressがrenderされる。
- `docs/example` と有効な `mcp.yaml`、Markdownを追加してsyncすると、既存リソースを変更せずexample用3リソースとBackstage Componentが追加される。
- disabledフォルダはビルドもデプロイもされない。
- 各IngressでDocs、`/llms.txt`、`/mcp`、discovery documentへ到達できる。
- DispatcherがBackstageから3インスタンスを発見し、それぞれの `llms.txt` を取得する。
- agent固有queryはagentを1位、server固有queryはserverを1位に返す。
- Dispatcherの集約MCPから下流Blumeの `search_docs` と `get_page` を呼べる。
- Backstage停止中も最終成功カタログでルーティングでき、状態がstaleとして観測できる。
- 個別MCP停止時に無関係なMCPとDispatcherは稼働を続ける。
- stg/prdでnamespace、host、replicas、Secret参照が環境別valuesに従う。
- CIが無効な名前、欠落metadata、生成物差分、Helm schema違反を拒否する。

## 17. 非対象（初期版）

- LLMによる問い合わせ分類。
- Embedding生成、Vector DB、RAG回答生成。
- Backstage独自プラグインまたは独自Kind。
- MCPへの書き込み系ツール。
- 複数クラスタ横断ルーティング。
- ユーザー別の細粒度文書認可。必要な場合はMCP instanceを認可境界ごとに分ける。

---

# 第2部 Codex実装タスク

## Task 1: リポジトリ契約とsyncジェネレーター

**Files:**

- Create: `tools/sync/main.go`
- Create: `tools/sync/main_test.go`
- Create: `tools/sync/model.go`
- Create: `tools/sync/generate.go`
- Create: `docs/agent/mcp.yaml`
- Create: `docs/agent/index.md`
- Create: `docs/server/mcp.yaml`
- Create: `docs/server/index.md`
- Create: `Makefile`

**Interfaces:**

- Consumes: `docs/*/mcp.yaml` とCLI flags `--env`, `--base-domain`, `--registry`, `--image-tag`, `--check`。
- Produces: `deploy/generated/<env>.yaml` と `catalog/generated/<env>/*.yaml`。後続タスクはこのschemaだけを参照する。

- [ ] **Step 1: 失敗するテーブル駆動テストを書く**

  `int` 既定値、フォルダ名とmetadata.name不一致、未知フィールド、disabled除外、辞書順、空Docsを個別caseにする。一時ディレクトリを使い、実リポジトリを変更しない。

- [ ] **Step 2: テストが期待理由で失敗することを確認する**

  Run: `go test ./tools/sync/... -run TestDiscover -v`

  Expected: `Discover` 未定義または検証未実装によるFAIL。

- [ ] **Step 3: 最小のmodel、discover、validationを実装する**

  YAML strict decode、DNS名正規表現、env enum、Markdown存在確認を実装する。検証エラーは `docs/agent/mcp.yaml: metadata.name must match directory name` のようにパスを含める。

- [ ] **Step 4: 決定的生成のテストと実装を追加する**

  同じ入力を2回処理したbytesが一致すること、出力途中でvalidation errorが起きても既存生成物が変わらないことを検証する。

- [ ] **Step 5: Task 1を検証する**

  Run: `go test ./tools/sync/... -race && go run ./tools/sync --env int --base-domain mcp.example.com --registry registry.example.com/blume-mcp --image-tag test`

  Expected: PASSし、agent/serverを含む2種類の生成物が作られる。

- [ ] **Step 6: コミットする**

  ```bash
  git add tools/sync docs Makefile deploy/generated catalog/generated
  git commit -m "feat: generate MCP deployment and catalog metadata"
  ```

## Task 2: 共通Blume server runtimeとinstance image

**Files:**

- Create: `blume-runtime/package.json`
- Create: `blume-runtime/blume.config.ts`
- Create: `blume-runtime/scripts/build-instance.mjs`
- Create: `blume-runtime/Dockerfile`
- Create: `package.json`
- Create: `pnpm-workspace.yaml`
- Create: `.dockerignore`
- Test: `blume-runtime/scripts/build-instance.test.mjs`

**Interfaces:**

- Consumes: `DOCS_INSTANCE`, `DOCS_TITLE`, `DOCS_DESCRIPTION`, `SITE_URL` と `docs/<name>`。
- Produces: port 4321で `/mcp`, `/llms.txt`, `/llms-full.txt`, `/.well-known/mcp.json`, `/healthz` を提供するOCI image。

- [ ] **Step 1: 環境変数不足とpath traversalを拒否するテストを書く**
- [ ] **Step 2: `node --test blume-runtime/scripts/build-instance.test.mjs` がFAILすることを確認する**
- [ ] **Step 3: `blume.config.ts` とbuild wrapperを実装する**
- [ ] **Step 4: agent instanceをbuildし、生成物を検査する**

  Run: `DOCS_INSTANCE=agent SITE_URL=https://agent.int.mcp.example.com pnpm --dir blume-runtime build`

  Expected: server build成功、`llms.txt` とMCP routeが有効。

- [ ] **Step 5: コンテナを起動してHTTP smoke testを行う**

  Run: `docker build --build-arg DOCS_INSTANCE=agent --build-arg SITE_URL=https://agent.int.mcp.example.com -t blume-agent:test -f blume-runtime/Dockerfile .`

  Expected: 非rootで起動し、`/llms.txt` とdiscovery documentが200。

- [ ] **Step 6: コミットする**

  ```bash
  git add blume-runtime package.json pnpm-workspace.yaml pnpm-lock.yaml .dockerignore
  git commit -m "feat: build isolated Blume MCP instances"
  ```

## Task 3: Helm chartで複数Blume instanceを展開

**Files:**

- Create: `deploy/chart/Chart.yaml`
- Create: `deploy/chart/values.yaml`
- Create: `deploy/chart/values.schema.json`
- Create: `deploy/chart/templates/_helpers.tpl`
- Create: `deploy/chart/templates/namespace.yaml`
- Create: `deploy/chart/templates/blume.yaml`
- Create: `deploy/chart/templates/serviceaccount.yaml`
- Create: `deploy/chart/templates/networkpolicy.yaml`
- Create: `deploy/chart/templates/tests.yaml`
- Create: `deploy/env/int.yaml`
- Create: `deploy/env/stg.yaml`
- Create: `deploy/env/prd.yaml`
- Test: `deploy/chart/tests/*.yaml`

**Interfaces:**

- Consumes: Task 1の `instances` 配列と環境values。
- Produces: instanceごとのDeployment/Service/Ingress/PDB、および共通namespace/security resources。

- [ ] **Step 1: 2 instance、既定int、不正env、disabledなしのchart testを書く**
- [ ] **Step 2: `helm lint deploy/chart` とchart testがFAILすることを確認する**
- [ ] **Step 3: values schemaとhelpersを実装する**
- [ ] **Step 4: Blumeリソースrangeを実装する**
- [ ] **Step 5: securityContext、probe、resources、TLS、checksum annotationを追加する**
- [ ] **Step 6: 3環境をrenderして検証する**

  Run: `for env in int stg prd; do helm template blume-mcp deploy/chart -f deploy/env/$env.yaml -f deploy/generated/$env.yaml; done`

  Expected: 全環境でrender成功し、namespaceとhostがenvごとに分離。

- [ ] **Step 7: コミットする**

  ```bash
  git add deploy/chart deploy/env
  git commit -m "feat: deploy one Blume workload per docs folder"
  ```

## Task 4: Dispatcherのcatalog discoveryとllms取得

**Files:**

- Create: `dispatcher/go.mod`
- Create: `dispatcher/cmd/dispatcher/main.go`
- Create: `dispatcher/internal/config/config.go`
- Create: `dispatcher/internal/catalog/client.go`
- Create: `dispatcher/internal/catalog/client_test.go`
- Create: `dispatcher/internal/fetcher/fetcher.go`
- Create: `dispatcher/internal/fetcher/fetcher_test.go`
- Create: `dispatcher/internal/model/model.go`
- Create: `dispatcher/testdata/catalog.json`
- Create: `dispatcher/testdata/agent-llms.txt`
- Create: `dispatcher/testdata/server-llms.txt`

**Interfaces:**

- Consumes: Backstage Catalog API Component responseとinstance `llms.txt`。
- Produces: 検証済み `[]model.Instance` と世代付き `[]model.Document` snapshot。

- [ ] **Step 1: Catalog filteringとURL allowlistの失敗テストを書く**
- [ ] **Step 2: catalog packageだけ実行しFAILを確認する**

  Run: `cd dispatcher && go test ./internal/catalog -v`

- [ ] **Step 3: Backstage clientとannotation parserを実装する**
- [ ] **Step 4: ETag、5MiB上限、timeout、部分失敗のfetcherテストを書く**
- [ ] **Step 5: fetcherとatomic snapshot buildを実装する**
- [ ] **Step 6: race testを含めて検証する**

  Run: `cd dispatcher && go test ./internal/catalog ./internal/fetcher -race -v`

- [ ] **Step 7: コミットする**

  ```bash
  git add dispatcher
  git commit -m "feat: discover MCP instances and fetch llms indexes"
  ```

## Task 5: Dispatcherの検索・ルーティング

**Files:**

- Create: `dispatcher/internal/index/memory.go`
- Create: `dispatcher/internal/index/memory_test.go`
- Create: `dispatcher/internal/router/router.go`
- Create: `dispatcher/internal/router/router_test.go`
- Modify: `dispatcher/internal/model/model.go`

**Interfaces:**

- Consumes: Task 4のDocument snapshotとquery。
- Produces: `Route(ctx, query, topK) ([]model.Candidate, error)`。

- [ ] **Step 1: 英語、日本語alias、曖昧query、閾値未満のテストを書く**
- [ ] **Step 2: router testが未実装理由でFAILすることを確認する**
- [ ] **Step 3: 正規化、tokenize、BM25、instance集約を最小実装する**
- [ ] **Step 4: priorityが関連度を逆転させないテストを追加する**
- [ ] **Step 5: benchmarkを追加し、100 instance・10,000 sectionでroute p95相当が単体実行50ms未満を目標に確認する**
- [ ] **Step 6: 検証してコミットする**

  ```bash
  cd dispatcher
  go test ./internal/index ./internal/router -race -bench=.
  git add internal/index internal/router internal/model
  git commit -m "feat: route queries with local deterministic search"
  ```

## Task 6: Dispatcher HTTP APIと集約MCP

**Files:**

- Create: `dispatcher/internal/server/http.go`
- Create: `dispatcher/internal/server/http_test.go`
- Create: `dispatcher/internal/mcpclient/client.go`
- Create: `dispatcher/internal/mcpclient/client_test.go`
- Create: `dispatcher/internal/server/mcp.go`
- Create: `dispatcher/internal/server/mcp_test.go`
- Modify: `dispatcher/cmd/dispatcher/main.go`

**Interfaces:**

- Consumes: Task 5 Router、Task 4 snapshot、下流Blume Streamable HTTP MCP。
- Produces: `/v1/route`、`/v1/instances`、`/-/refresh`、`/mcp`、health/readiness/metrics。

- [ ] **Step 1: HTTP契約のhandlerテストを書く**
- [ ] **Step 2: 400、空候補、stale、partial result、timeoutのFAILを確認する**
- [ ] **Step 3: HTTP handlerとdeadline propagationを実装する**
- [ ] **Step 4: MCP initializeとtool callのmock serverテストを書く**
- [ ] **Step 5: MCP client、4つの集約tool、最大2候補fan-outを実装する**
- [ ] **Step 6: 全Dispatcher testを検証する**

  Run: `cd dispatcher && go test ./... -race && go vet ./...`

- [ ] **Step 7: コミットする**

  ```bash
  git add dispatcher
  git commit -m "feat: expose routing API and aggregate MCP server"
  ```

## Task 7: DispatcherコンテナとHelm deployment

**Files:**

- Create: `dispatcher/Dockerfile`
- Create: `deploy/chart/templates/dispatcher.yaml`
- Modify: `deploy/chart/values.yaml`
- Modify: `deploy/chart/values.schema.json`
- Modify: `deploy/chart/templates/networkpolicy.yaml`
- Modify: `deploy/env/int.yaml`
- Modify: `deploy/env/stg.yaml`
- Modify: `deploy/env/prd.yaml`

**Interfaces:**

- Consumes: Dispatcher image、Backstage internal URL、read-only token Secret。
- Produces: `dispatcher.<env>.<baseDomain>` とcluster内Dispatcher Service。

- [ ] **Step 1: render assertionsを追加する**
- [ ] **Step 2: multi-stage非root Dockerfileを実装する**
- [ ] **Step 3: Deployment/Service/Ingress/HPA/PDBを実装する**
- [ ] **Step 4: NetworkPolicy、Secret file mount、probe、metrics portを実装する**
- [ ] **Step 5: image scanとmanifest検証を実行する**
- [ ] **Step 6: コミットする**

  ```bash
  git add dispatcher/Dockerfile deploy
  git commit -m "feat: deploy dispatcher with secure defaults"
  ```

## Task 8: Backstageアプリとカタログ取り込み

**Files:**

- Create: `backstage/`（公式scaffolderが生成する最小アプリ）
- Create: `backstage/catalog-info.yaml`
- Create: `catalog/base/system.yaml`
- Create: `catalog/base/dispatcher.yaml`
- Create: `catalog/base/backstage.yaml`
- Create: `catalog/generated/int/index.yaml`
- Create: `deploy/chart/templates/backstage.yaml`
- Modify: `deploy/chart/values.yaml`
- Modify: `deploy/chart/values.schema.json`

**Interfaces:**

- Consumes: Git上の `catalog/generated/index.yaml` とPostgreSQL Secret。
- Produces: Catalog APIと `backstage.<env>.<baseDomain>` UI。

- [ ] **Step 1: 最小Backstageアプリを生成し、Software Catalogだけを有効にする**
- [ ] **Step 2: production configでPostgreSQL、auth、catalog Locationを設定する**
- [ ] **Step 3: generated Componentのschema testを書く**
- [ ] **Step 4: System、Dispatcher、Backstage、instance間の関係を登録する**
- [ ] **Step 5: HelmへBackstage Deployment/Service/IngressとSecret参照を追加する**
- [ ] **Step 6: Catalog APIからinstance Componentを取得できることを検証する**
- [ ] **Step 7: コミットする**

  ```bash
  git add backstage catalog deploy
  git commit -m "feat: catalog MCP services in Backstage"
  ```

## Task 9: CI/CDと差分安全性

**Files:**

- Create: `.github/workflows/validate.yaml`
- Create: `.github/workflows/build-images.yaml`
- Create: `.github/workflows/deploy.yaml`
- Create: `scripts/changed-instances.sh`
- Modify: `Makefile`
- Modify: `README.md`

**Interfaces:**

- Consumes: Git diff、生成物、OCI registry credentials、Kubernetes deployment credentials。
- Produces: 検証済みdigest imageとint/stg/prdへの昇格可能なrelease。

- [ ] **Step 1: PR validation workflowを実装する**
- [ ] **Step 2: 変更instanceだけをbuildするmatrix生成を実装する**
- [ ] **Step 3: 環境別ビルドのdigestを対応する生成valuesへ渡し、`latest` を拒否する**
- [ ] **Step 4: 削除instance検知時の承認gateを実装する**
- [ ] **Step 5: int自動、stg/prd承認付きのdeploy jobを実装する**
- [ ] **Step 6: workflow lintとdry-runを行う**
- [ ] **Step 7: コミットする**

  ```bash
  git add .github scripts Makefile README.md
  git commit -m "ci: validate build and deploy MCP platform"
  ```

## Task 10: E2E、運用ドキュメント、最終検証

**Files:**

- Create: `tests/e2e/platform_test.go`
- Create: `docs/operations/deploy.md`
- Create: `docs/operations/add-instance.md`
- Create: `docs/operations/remove-instance.md`
- Create: `docs/operations/troubleshooting.md`
- Create: `docs/operations/security.md`
- Modify: `README.md`

**Interfaces:**

- Consumes: 完成したchart、agent/server image、Dispatcher、Backstage。
- Produces: 再現可能なE2E証跡と運用runbook。

- [ ] **Step 1: kind/k3d向けE2E fixtureと失敗するplatform testを書く**
- [ ] **Step 2: 2つのBlume instance、Dispatcher、Backstage、PostgreSQLをデプロイする**
- [ ] **Step 3: 受け入れ条件の正常系を自動検証する**
- [ ] **Step 4: Backstage停止、1 MCP停止、stale indexの障害系を自動検証する**
- [ ] **Step 5: 追加・無効化・削除runbookを実際のコマンドで検証する**
- [ ] **Step 6: 全体検証を実行する**

  ```bash
  go test ./tools/sync/... -race
  cd dispatcher && go test ./... -race && go vet ./...
  cd ..
  pnpm --dir blume-runtime test
  helm lint deploy/chart
  make render-all
  go test ./tests/e2e/... -v
  ```

  Expected: すべて成功。生成差分なし。受け入れ条件を満たす。

- [ ] **Step 7: 最終コミットする**

  ```bash
  git add tests docs README.md
  git commit -m "test: verify Blume MCP platform end to end"
  ```

---

# 第3部 Codexへの実行指示

Codexは次の順序を守ること。

1. 本書を最初から最後まで読む。
2. 作業開始前に既存リポジトリ、`AGENTS.md`、使用可能なツール、dirty worktreeを確認する。
3. Task 1から順番に実施し、タスクを飛ばさない。
4. 各タスクではテストを先に追加し、意図した理由で失敗することを確認してから最小実装を行う。
5. 既存コードやユーザー変更を上書きしない。競合する場合は作業を止めて報告する。
6. Blume、Backstage、MCP SDKのAPIが本書と現在のversionで異なる場合は、公式ドキュメントとlockfileを優先し、差異と採用判断をADRに記録する。
7. Helmだけで `docs/*` を直接走査しようとしない。必ずsync生成物を境界にする。
8. DispatcherにLLM、Vector DB、独自Backstageプラグインを追加しない。
9. 外部URL fetchをallowlistなしで実装しない。
10. 各タスク完了時に実行したテスト、結果、変更ファイル、残るリスクを短く報告する。
11. 最終完了を宣言する前に第16節の全受け入れ条件とTask 10の全コマンドを再実行する。

## 実装開始時の推奨プロンプト

```text
outputs/blume-mcp-platform-codex-implementation-guide.md を唯一の実装仕様として読み、
Task 1から順番にテスト駆動で実装してください。既存のAGENTS.mdとユーザー変更を優先し、
各Taskの完了時にテスト結果と差分をレビューしてから次へ進んでください。
環境未指定時はint、namespaceはblume-mcp-<env>です。
Helmはdocsディレクトリを直接走査せず、tools/syncが生成するvaluesを使用してください。
```

## 最終判断

設計は実装可能であり、Blumeのserver output + MCP機能、生成valuesを使うHelm、Backstage Catalog API、ローカル決定的ルーターの組み合わせで要件を満たせる。初期版では「Gitが一次ソース」「Backstageはカタログ」「Dispatcherは可用性を保つキャッシュ付き利用者」と責務を分離することが、運用上もっとも重要である。
