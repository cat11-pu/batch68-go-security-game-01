# batch68-go-game-battle-pass-season-settle

- 模块路径：`gsb/batch68-go-game-battle-pass-season-settle`
- 包名：`task`
- 实现文件：`battle_pass_season_settle.go`
- 核心类型：`SeasonSettleLedger`
- 用例目录：`tests/`

## 机制

战令赛季结算账本把赛季积分账本与补发索引、待发队列放在同一份共享状态里，共用同一份赛季上限、补发预算、代际与序号。登记赛季时一并登记档位表；赛季开放期间累计与兑换积分，未兑换积分留在玩家行上；赛季关闭后，按未兑换积分落在的档位清算成补发额度，写入补发索引与该赛季的待发队列；补发按创建顺序发出，已发额度与待发位置可随时核对；赛季归档前必须把待发队列发空，归档后已结算的积分记录可整批回收，结算记录与补发记录继续保留。

## 可观测行为

- 记录只有几十条时结算与查询都很快，涨到十万条后单次结算明显变慢、常驻内存持续上涨，单次结算比较的档位候选也随档位表增长。
- 同一个玩家同一赛季被两路同时结算时，两边都报成功，补发额度与结算统计多记一份，已结算标记仍只有一份。
- 赛季已经关闭，未兑换积分却仍按开放中的状态计算。
- 补发预算在多个玩家之间对不上，有的玩家超额拿到补发。
- 赛季归档后已结算的积分记录仍占着内存，恢复检查点后已结算标记与补发额度对不上。
- 待发队列里已经发出去的记录又被发了一次。

## 两个目标

- 目标一：赛季积分与补发一致。积分账本、补发索引与待发队列必须共用同一份赛季上限、补发预算、代际与序号；按档位清算后的补发额度、待发位置、已结算标记与统计必须逐项对得上；同一个玩家在同一个赛季只允许结算一次；空标识、重复赛季、未知赛季、未关闭赛季就结算、积分不足档位、超额补发与重复结算都必须被拒绝且不改变既有记录。
- 目标二：宽输入下的结算预算。积分与补发记录达到十万条时，单次结算判定的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次结算对档位候选的比较次数不超过八次；每轮批量结算最多检查配置规定的玩家数，记录再多也不得抬高单轮开销。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

构造函数返回可用对象。`Config`、`Generation`、`Season`、`Seasons`、`SeasonCount`、`SeasonTiers`、`Points`、`SeasonPoints`、`PointsCount`、`SeasonPointsLeft`、`Settlement`、`SettledCount`、`SettleTotal`、`Backfill`、`PendingBackfills`、`PendingCount`、`TierBackfills`、`TierBackfillCount`、`BackfillCount`、`BackfillTotal`、`BackfillBudgetLeft`、`Stats` 只读当前状态；`Configure`、`RegisterSeason`、`AwardPoints`、`RedeemPoints`、`CloseSeason`、`ArchiveSeason`、`ReclaimSettled`、`Settle`、`SettleBatch`、`IssueBackfill`、`IssueNext`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

档位表最多二百条，结算用二分探查档位，因此单次结算的档位候选比较不超过八次。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-battle-pass-season-settle"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败，实现完成后应全部通过。
