# batch68-go-game-guild-bank-compaction

- 模块路径：`gsb/batch68-go-game-guild-bank-compaction`
- 包名：`task`
- 实现文件：`guild_bank_compaction.go`
- 核心类型：`GuildBank`
- 用例目录：`tests/`

## 机制

公会银行把物品总量、成员持有、预占表和账目放在同一份共享状态里。存入只增加公会库存；提取把可用库存转入成员持有；预占只冻结一份可用量（登记量、剩余量、修订号），不移动库存；结算按数量把冻结量交给成员并扣减剩余量，剩余量归零后预占结束；取消把未结算的剩余量整笔归还。已结清或已取消的账目在压缩时折叠成每个物品一条存活基线，账目段合并，修订号前进；单次操作翻看的账目条目数受配置上限约束。整个实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 账目数量增加后，单次压缩的工作量与常驻内存明显上升。
- 同一物品被两个人同时提取时，两边都可能报成功，库存被扣掉两份。
- 预占结算之后，可用量没有回到物品视图。
- 压缩之后，已经结清的预占又能结算一次。
- 预占表满时新预占被拒绝，释放一条后空位可以复用。

## 两个目标

- 目标一：账目一致。预占、部分结算、取消与压缩之后，库存总量、成员持有、预占剩余量与可用量必须互相对得上；已经结清的预占不得再次生效，同一物品的同时提取只允许一处成功。
- 目标二：宽输入下的压缩预算。账目扩展到五万条时，单次压缩的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次翻看条目数不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewGuildBank` 返回可用对象；`Config`、`Balance`、`MemberHolding`、`ItemNames`、`LookupReservation`、`ReservationCount`、`LastCompaction`、`LedgerSummary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`Deposit`、`Withdraw`、`Transfer`、`Reserve`、`SettleReservation`、`CancelReservation`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-guild-bank-compaction"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
