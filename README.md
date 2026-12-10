# batch68-go-game-world-event-schedule

- 模块路径：`gsb/batch68-go-game-world-event-schedule`
- 包名：`task`
- 实现文件：`world_event_schedule.go`
- 核心类型：`Schedule`
- 用例目录：`tests/`

## 机制

世界活动排期把活动日历、报名行与按玩家归组的参与索引放在同一份共享状态里，三者共用修订号、报名总数预算、玩家预算与单次翻看预算。登记活动只进日历；报名校验等级、容量、重复与玩家上限后占一个座位；退报把座位与玩家索引一起摘除；开启把待开活动转成开启态并把当前报名数写进开启报告；关闭结束活动；到期回收先关闭过窗的活动，再移除已关闭且已过窗的活动并连带清掉报名。整个过程受单次翻看条目上限约束，实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 活动只有几十场时开启与报名都很快，排期涨到五万条后单次开启明显变慢、常驻内存持续上涨，翻看的条目数也随总量增长。
- 同一个活动被两处同时开启时，两边都报成功，报名索引却只记了一次。
- 退报之后名额没有归还，容量与报名人数长期对不上。
- 活动到期回收之后，玩家的参与索引里仍留着已经结束的活动。
- 关闭之后再报名仍被接受，开启计数与关闭计数对不上。

## 两个目标

- 目标一：报名与名额一致。活动登记、报名、退报、开启、关闭与到期回收之后，单个活动的报名视图、玩家参与的索引与计数必须互相对得上，一个名额只允许占一次；同一个活动被两处同时开启时，只允许真正开启一次。
- 目标二：宽输入下的判定预算。活动与报名记录扩展到五万条时，单次开启判定与单次报名判定的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次判定翻看的索引条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewSchedule` 返回可用对象；`Config`、`Events`、`EventOf`、`SignupOf`、`EventSignups`、`SeatsLeft`、`PlayerSignups`、`PlayerEvents`、`Earliest`、`LastOpen`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`RegisterEvent`、`Signup`、`Withdraw`、`Open`、`Close`、`Reap`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-world-event-schedule"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
