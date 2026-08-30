# Task 2 再コードレビュー Round 2（2026-08-29）

- 対象コミット: `0bc7868 fix(blume-runtime): fix MCP contract tests per re-review`
- 前回レビュー: `reviews/task-2/re-review-2026-08-29.md`
- 結論: **Approved（Task 2完了）**

## Findings

修正必須の指摘はありません。

## 前回指摘の解消状況

| 前回項目 | 状況 |
|---|---|
| MCP POSTのAccept header不足 | `MCP_HEADERS` に `application/json, text/event-stream` を追加し、両リクエストで再利用して解消 |
| Response bodyの二重読み取り | bodyを一度だけtextで読み、assertion messageと `JSON.parse` に再利用して解消 |
| 4ツールの完全一致 | ツール名をsortし、期待する4名称と `assert.deepEqual` して解消 |
| `.pnpm-store/` の誤commit防止 | 前回コミットの `.gitignore` 追加が維持されている |

## 検証結果

```text
corepack pnpm --dir blume-runtime test
  -> PASS（5/5）
  -> Blume server build、socket bind、HTTP endpoint、MCP initialize、tools/listを含む

corepack pnpm install --frozen-lockfile --offline
  -> PASS（lockfile変更なし）

git diff b456808..0bc7868 --check
  -> PASS
```

## sandboxに関する確認

補足どおり、通常sandbox内でのローカルsocket bindは `listen EPERM` になる場合があります。今回は権限付きで同じ統合テストを実行し、MCP serverの起動から `initialize`、`tools/list` まで成功することを確認しました。したがって、EPERMはTask 2実装の不具合ではありません。

## 非ブロッキングの申し送り

- `GET /mcp` の404確認は、その後の `POST /mcp` 200確認でroute存在も保証されるため冗長ですが、動作上の問題はなく修正必須にはしません。
- Blume依存由来の `@scalar/astro` とAstro 7のpeer warningは前回どおり既知事項です。Task 2のbuild/MCP/llms機能には影響していませんが、OpenAPI/Scalar機能を使う際に再確認してください。
- Task 2以外の未コミット差分はレビュー対象外であり、変更していません。
