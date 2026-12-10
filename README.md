# batch68-go-game-raid-lockout-reset

- 模块路径：`gsb/batch68-go-game-raid-lockout-reset`
- 包名：`task`
- 实现文件：`raid_lockout_reset.go`
- 核心类型：`RaidLockout`
- 用例目录：`tests/`

## 机制

副本冷却板把副本登记表、队伍成员索引、逐队伍逐副本的冷却行与 BOSS 清理记录放在同一份共享状态里，它们共用修订号、开团计数与单次操作翻看预算。副本登记时确定 BOSS 数量与冷却时长；队伍登记时建立成员归属索引；开团为队伍与副本建出一条冷却行并记下到期时刻；清 BOSS 只在冷却未到的行里记录一次；到期重置把已清 BOSS 全部清空并重新计时；成员可以在队伍之间迁移但同一名玩家只属于一支队伍；整理把到期且已失效的冷却行摘除。实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 队伍很少时开团与重置很快，涨到五万条冷却记录后单次重置明显变慢、常驻内存持续上涨，翻看条目数也随总量增长。
- 同一支队伍在同一个副本上被两路同时重置时，两边都报成功，重置计数却多记一份。
- 冷却还没到的队伍也能被重置，已清 BOSS 提前清空。
- 重置之后旧的 BOSS 清理记录还留着，下一次开团直接算已清。
- 成员已经全部离队的队伍仍能开团；整理之后仍在冷却中的队伍记录被清掉。

## 两个目标

- 目标一：冷却与清理一致。开团、清 BOSS、到期重置、成员变动与整理之后，队伍的冷却视图、Boss 清理索引与成员归属必须互相对得上，冷却未到的队伍不得被重置，同一支队伍同一个副本只允许存在一条冷却记录，重置后已清 BOSS 必须全部清空；同一支队伍在同一个副本上被两路同时重置时，只允许真正重置一次。
- 目标二：宽输入下的重置预算。队伍与冷却记录扩到五万条时，单次重置判定的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次判定翻看的队伍与冷却条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewRaidLockout` 返回可用对象；`Config`、`Lockout`、`TeamLockouts`、`RaidTeams`、`BossCleared`、`ClearedCount`、`ClearedBosses`、`LockoutCount`、`ActiveLockouts`、`Raids`、`RaidInfo`、`Teams`、`TeamInfo`、`Members`、`TeamSize`、`LastReset`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Configure`、`RegisterRaid`、`RegisterTeam`、`AddMember`、`RemoveMember`、`StartLockout`、`ClearBoss`、`ResetLockout`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-raid-lockout-reset"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
