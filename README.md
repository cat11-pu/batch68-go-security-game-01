# batch68-go-game-buff-stack-compaction

- 模块路径：`gsb/batch68-go-game-buff-stack-compaction`
- 包名：`task`
- 实现文件：`buff_stack_compaction.go`
- 核心类型：`BuffRegistry`
- 用例目录：`tests/`

## 机制

增益登记表把玩家层数表和到期计时索引放在同一份共享状态里，两者共用修订号、单次翻看预算与材料段。叠加只增加层数并把到期时间推后，层数越过种类上限时按上限截断；刷新只推后到期时间，不改层数；移除按层扣减，扣到零时整行结束；清空与推进时钟都会成批结束行。已经结束的材料在压缩时折叠成每个存活玩家一条基线，材料段合并，修订号前进；单次操作翻看的条目数受配置上限约束。整个实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 层数记录增加后，单次压缩的工作量与常驻内存明显上升。
- 同一名玩家被两处同时叠加同一个增益时，两边都可能报成功，层数却只涨了一份。
- 增益过期之后，计时索引里仍留着已经结束的条目，最早到期时间不再可信。
- 压缩之后，已经过期的增益又能被刷新。
- 玩家格子满时新增益被拒绝，腾出一个位置后可以再叠加。

## 两个目标

- 目标一：层数一致。叠加、刷新、移除、清空与过期之后，玩家层数视图、计时索引与计数必须互相对得上；已经过期的增益不得再被刷新，同一名玩家在同一增益上的同时叠加只允许按实际叠加次数计入。
- 目标二：宽输入下的压缩预算。层数记录扩展到十万条时，单次压缩的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次翻看条目数不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewBuffRegistry` 返回可用对象；`Config`、`PlayerBuffs`、`BuffState`、`StackCount`、`ActiveCount`、`EarliestExpiry`、`IndexSize`、`BuffKinds`、`Players`、`LastCompaction`、`RegistrySummary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterBuff`、`Apply`、`Refresh`、`RemoveStack`、`ClearPlayer`、`Advance`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-buff-stack-compaction"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
