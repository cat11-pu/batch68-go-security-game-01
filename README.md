# batch68-go-game-battle-pass-mission-tracker

- 模块路径：`gsb/batch68-go-game-battle-pass-mission-tracker`
- 包名：`task`
- 实现文件：`battle_pass_mission_tracker.go`
- 核心类型：`Tracker`
- 用例目录：`tests/`

## 机制

战令任务追踪把任务目录、每名玩家每条任务的进度行与每赛季轨道的进度索引放在同一份共享状态里，三者共用修订号、行数预算与单次翻看预算。登记任务只进目录；推进累加进度并在目标处截断；完成把进度已达标的任务结算一次积分，并把积分写进玩家在轨道上的档位；重置摘掉未结算的进度行；领取按已解锁档位打标。轨道聚合包含已完成任务数、积分、档位与已领取档位，任一路径都要与进度行互相对得上。已结算材料在压缩时折叠成基线，实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 任务很少时推进与领取都很快，进度记录涨到十万条后单次判定明显变慢、常驻内存持续上涨，翻看的条目数也随总量增长。
- 同一名玩家同时提交同一条任务的完成时，两边都报成功，轨道积分却只涨了一份。
- 已完成的任务被重置后又变回可推进，积分与档位没有跟着回退。
- 已经领过的档位仍然显示可领，档位索引与领取记录对不上。
- 重置之后轨道里的已完成数与积分没有减少，索引与进度行长期不一致。

## 两个目标

- 目标一：进度行与轨道索引一致。推进、完成、重置、领取与索引归组之后，单个玩家的任务视图、轨道进度与计数必须互相对得上，一条任务只允许结算一次积分；同一名玩家同时提交同一条任务的完成时，只允许真正完成一次。
- 目标二：宽输入下的判定预算。进度记录扩展到十万条时，单次推进判定与单次档位领取判定的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次判定翻看的索引条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewTracker` 返回可用对象；`Config`、`Missions`、`MissionSpecOf`、`Tracks`、`ProgressOf`、`Pending`、`TrackProgress`、`TrackPoints`、`UnlockedTiers`、`TierCount`、`TierPlayers`、`Claimed`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterMission`、`Advance`、`Complete`、`Reset`、`ClaimTier`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-battle-pass-mission-tracker"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
