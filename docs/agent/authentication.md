---
title: Agentの認証設定
description: Agentの認証設定、APIトークン、Bearer認証、権限と401エラーのサンプル手順。
---

# Agentの認証設定

これは架空の Agent サービスのサンプル仕様です。

## APIトークン

Agent はジョブを受け付ける際に Bearer トークンを確認する想定です。
試用データのユーザー `demo-operator` は `jobs:read` と `jobs:run` の権限を持ちます。
このドキュメント MCP 自体にはトークンの発行・認証機能はありません。

## 認証エラーの確認

`401 Unauthorized` の場合はトークンの有効期限と Authorization ヘッダーを確認します。
`403 Forbidden` の場合は実行に必要な `jobs:run` 権限を確認します。
ログにはトークン値を記録せず、リクエスト ID `demo-request-001` で追跡します。
