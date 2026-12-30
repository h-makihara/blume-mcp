---
title: Serverのデプロイ
description: Serverのデプロイ、Kubernetes、コンテナイメージ、Deploymentとローリング更新のサンプル。
---

# Serverのデプロイ

このサンプルではドキュメントサーバーを Docker Desktop の Kubernetes に配置します。
対象 namespace は `blume-mcp-int`、Deployment は `blume-server` です。

## 起動確認

```bash
kubectl --context docker-desktop -n blume-mcp-int get pods
kubectl --context docker-desktop -n blume-mcp-int rollout status deployment/blume-server
```

`/healthz` は生存確認、`/llms.txt` は文書一覧、`/mcp` は MCP 接続先です。
準備完了になった Pod に Service 経由でリクエストが転送されます。

## 更新

文書を変更したら新しいタグでコンテナイメージをビルドします。
リポジトリの `make deploy-local` で int 環境を更新できます。
