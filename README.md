# batch68-go-security-session-token-epoch

本批按 15 条测试模板。

- 模块路径：`gsb/batch68-go-security-session-token-epoch`
- 包名：`task`
- 实现文件：`session_token_epoch.go`
- 核心类型：`SessionEpochGate`
- 用例目录：`tests/`

## 机制

会话令牌按代际签发：每个代际持有一份不公开的证明材料，令牌带着编号、身份、代际号与证明。校验时把令牌的代际与当前代际对照一次，并用当前代际的材料验证证明。轮换创建下一代并让上一代退休，退休代际签发的令牌不再有效；保留的代际数量有上限，超过上限时丢弃最旧的一代。每个代际的会话数量也有上限。整个实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 轮换过几轮之后，从旧检查点继续，上一代的会话又能通过校验。
- 轮换与校验同时发生时，刚作废的会话偶尔还能通过。
- 新代际签发的会话在轮换之后反而被拒绝。
- 保留的代际越多，一次校验越慢。
- 同一份检查点恢复到新实例后，现有会话的去留与预期不一致。

## 两个目标

- 目标一：代际一致。轮换之后只有当前代际的会话可以通过校验；从检查点继续后旧代际不得复活，新代际的正常会话必须继续可用。
- 目标二：单次校验预算。每次校验只做一次代际对照，保留的代际数量增加也不增加校验开销。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

构造函数返回可用对象；`Config`、`EpochManifest`、`Lookup`、`Generation`、`Stats` 只读当前状态；`Configure`、`IssueSession`、`RetireSession`、`ValidateSession`、`RotateEpoch`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-2p/batch68-go-security-session-token-epoch"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
