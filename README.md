# batch68-go-game-guild-bank-ledger

本批按 15 条测试模板。

- 模块路径：`gsb/batch68-go-game-guild-bank-ledger`
- 包名：`task`
- 实现文件：`guild_bank_ledger.go`
- 核心类型：`GuildVaultBook`
- 用例目录：`tests/`

## 机制

公会仓库把物品库存、成员储物格和预占账本放在同一份共享状态里。成员存入物品后库存增加；预占只登记一份提取资格（登记量与剩余量），不移动库存；提取按数量把库存转入该成员的储物格，剩余量随之减少，归零后预占结束；取消预占把未提取的剩余量整笔归还。预占账本记录每一次登记与终态，关闭仓库时把账本收尾，重开时按收尾账本重建。账本修订号每次成功写入前进，预占句柄带上登记时的修订号。整个实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 重开之后，已经提取完或已经取消的预占仍能再次提取，库存被多扣。
- 关闭前部分提取的预占，重开之后显示为从未提取。
- 多人同时往同一个物品上存取时，最后的库存比逐笔相加少。
- 预占取消之后，可用量没有回到库存视图。
- 账目数量增加后，单次存取的工作量明显上升。

## 两个目标

- 目标一：账目一致。预占、部分提取、取消、关闭重开之后，库存、成员储物格、预占剩余量与可用量必须互相对得上；已经结束的预占不得再次生效。
- 目标二：单次操作预算。每次存取最多翻看三十二条账目，容量上限内预占数量增加也不抬高单次开销。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

构造函数返回可用对象；`Config`、`VaultStock`、`Locker`、`Lookup`、`Stats`、`Generation` 只读当前状态；`Configure`、`PlaceDeposit`、`ClaimReservation`、`SettleWithdrawal`、`ReleaseClaim`、`CloseVault`、`ReopenVault`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-2p/batch68-go-game-guild-bank-ledger"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
