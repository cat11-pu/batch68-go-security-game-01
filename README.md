# batch68-go-game-raid-signup-roster

- 模块路径：`gsb/batch68-go-game-raid-signup-roster`
- 包名：`task`
- 实现文件：`raid_signup_roster.go`
- 核心类型：`Roster`
- 用例目录：`tests/`

## 机制

副本报名表把副本容量、职业配额索引与逐玩家报名行放在同一份共享状态里，三者共用修订号、单次放行翻看预算与材料段。登记副本写入容量；登记职业写入该副本的配额；报名先校验玩家、副本、职业与重复，再按副本剩余容量与职业剩余配额决定立即确认还是进入等待，并给出按报名时刻排序的位置；撤回摘掉整行并释放已确认名额；放行按报名顺序把等待行提升为已确认，受本次上限、副本剩余容量与职业剩余配额三重约束；空闲副本可以退役；整理折叠已撤回的报名行。实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 报名很少时放行很快，报名涨到五万条后单次放行明显变慢、常驻内存持续上涨，翻看条目数也随总量增长。
- 同一名玩家在同一个副本上被两路同时报名时，两边都报成功，职业索引里却出现两行。
- 撤回之后已确认的名额没有释放，副本人数对不上。
- 相同职业的配额早已满员却还能继续放行。
- 整理之后已经撤回的报名还能被列出来。

## 两个目标

- 目标一：报名与配额一致。报名、撤回、放行与整理之后，玩家的报名位置、职业配额索引与人数必须互相对得上，已放行的报名不得再占等待名额，未放行的报名不得被算成已确认；同一名玩家在同一个副本被两路同时报名时，只允许真正占一个位置。
- 目标二：宽输入下的放行预算。报名扩到五万条时，单次放行判定的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次判定翻看的报名条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewRoster` 返回可用对象；`Config`、`Raids`、`RaidInfo`、`Classes`、`ClassQuota`、`SignupState`、`SignupsOf`、`RosterOf`、`ClassRoster`、`ClassCount`、`ConfirmedCount`、`WaitingCount`、`PositionOf`、`LastConfirm`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterRaid`、`RetireRaid`、`RegisterClass`、`Signup`、`Withdraw`、`Confirm`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-raid-signup-roster"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
