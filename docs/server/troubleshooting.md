---
title: Serverの障害調査
description: Serverの障害調査、ヘルスチェック、Pod再起動、ImagePullBackOff、ログとメモリ不足のサンプル。
---

# Serverの障害調査

## Podの状態とログ

```bash
kubectl --context docker-desktop -n blume-mcp-int get pods
kubectl --context docker-desktop -n blume-mcp-int logs deployment/blume-server --tail=50
kubectl --context docker-desktop -n blume-mcp-int get events --sort-by=.lastTimestamp
```

`ImagePullBackOff` はイメージ名・タグとローカルイメージの利用可否を確認します。
`CrashLoopBackOff` は起動ログと直前のコンテナ終了理由を確認します。
`OOMKilled` が記録されている場合はメモリの使用量と上限を確認します。

## ヘルスチェック

`/healthz` と `/llms.txt` が HTTP 200 を返すことを確認します。
Service が応答しない場合は Pod の Ready 状態と EndpointSlice を確認します。
ブラウザーだけ接続できない場合は Ingress のホスト名とローカル証明書を確認します。
