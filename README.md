# batch68-go-game-guild-war-roster

- 模块路径：`gsb/batch68-go-game-guild-war-roster`
- 包名：`task`
- 实现文件：`guild_war_roster.go`
- 核心类型：`WarRoster`
- 用例目录：`tests/`

## 机制

公会战名单把上场名单和座位索引放在同一份共享状态里，两者共用修订号、单次翻看预算与材料段。开战声明固定座位数与成员上限；上场按座位号从低到高找空位，一名玩家只能占一个座位；指定座位上场会校验座位范围、是否被占与玩家是否已有座位；下场与释放座位把玩家和座位一起摘除；换座交换两个座位上的玩家；锁定冻结名单，解锁恢复变更；结算把战斗归档但保留名单可读。已结束的材料在压缩时折叠成每个存活战斗一条基线。整个过程受单次翻看座位数上限约束，实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 名单很短时选座很快，涨到五万条后选座明显变慢、常驻内存持续上涨，翻看座位数也随总量增长。
- 同一名玩家被两处同时安排上场时，两边都报成功，座位上却只显示一个人。
- 锁定名单之后新来的玩家仍能挤进空位。
- 结算过的战斗还留在座位索引里，空位数字对不上。
- 下场之后玩家的座位没有真正释放，后来的人坐不进去。

## 两个目标

- 目标一：名单与座位一致。上场、下场、指定座位、换座、锁定与结算之后，名单视图、座位索引与计数必须互相对得上，同一个座位不得同时坐两个人；同一名玩家被两处同时安排上场时，只允许真正占到座位一次。
- 目标二：宽输入下的选座预算。名单扩展到五万条时，单次选座的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次选座翻看的座位数不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewWarRoster` 返回可用对象；`Config`、`Wars`、`WarState`、`SeatOf`、`Occupant`、`RosterOf`、`MemberCount`、`FreeSeats`、`LowestFreeSeat`、`LastCompaction`、`RosterSummary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`DeclareWar`、`Enlist`、`Withdraw`、`ReserveSeat`、`ReleaseSeat`、`SwapSeats`、`LockRoster`、`UnlockRoster`、`CloseWar`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-guild-war-roster"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
