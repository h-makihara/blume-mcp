# Worktree コードレビュー（2026-08-30）

- 対象: 現在のworktree差分
- 結論: **CHANGES REQUESTED**

## Findings

### [P1] instanceごとのselectorを維持できていない

- 対象: `deploy/chart/templates/blume.yaml:33`
- 問題: 2つ以上のinstanceをrenderすると、`part-of` が固定値でshared labelsにもinstance名がないため、すべてのDeployment、Service、PDBが同じselectorを使う。
- 理由: agentとserverのServiceが両方のPodを選択し、Deployment controllerのselectorも重複する。
- 推奨修正: instance固有labelを各Pod templateとDeployment、Service、PDBのselectorへ一貫して設定する。

### [P1] catalog生成関数に副作用があり、check modeがdriftを隠す

- 対象: `tools/sync/generate.go:282-290`
- 問題: `GenerateCatalogEntry` がcatalog entryを直接書き込む。`--check` modeでも既存catalogを読む前に呼ばれるため、比較対象を期待値で上書きする。
- 理由: catalog driftを検出できず、check modeがworktreeを変更する。また、`WriteOutput` のatomic updateを迂回するため、後続の生成失敗時に部分更新が残り得る。
- 推奨修正: `GenerateCatalogEntry` は生成bytesを返すだけの副作用なし関数にし、永続化は `WriteOutput` だけで行う。

### [P1] 生成するIngress hostにenvironmentが含まれない

- 対象: `tools/sync/generate.go:224`
- 問題: CLI既定の `--base-domain mcp.example.com` では `agent.mcp.example.com` を生成する。
- 理由: catalog URLとDNS契約は `agent.int.mcp.example.com` であり不一致になる。`make deploy` は先にsyncするため、正しいchecked-in hostを誤ったhostへ置換してデプロイする。
- 推奨修正: hostを `<name>.<env>.<baseDomain>` として生成する。

### [P2] 正常な第2 YAML documentを拒否できない

- 対象: `tools/sync/generate.go:147-150`
- 問題: 正常な第2 documentでは `decoder.Decode` が `nil` を返すが、そのケースを受理している。拒否されるのは壊れた後続documentだけである。
- 理由: single-document validationに反し、`---` 後の設定を黙って無視する。
- 推奨修正: 2回目のdecode結果は `io.EOF` だけを成功とし、それ以外はmulti-document errorにする。

## 結論

selector重複、check modeの破壊的副作用、誤ったIngress hostはいずれもデプロイまたはdrift検証を壊すため、修正後の再レビューが必要。
