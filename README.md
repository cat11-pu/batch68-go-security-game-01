# batch68-go-game-world-boss-loot-split

- 模块路径：`gsb/batch68-go-game-world-boss-loot-split`
- 包名：`task`
- 实现文件：`world_boss_loot_split.go`
- 核心类型：`WorldBossLootSplit`
- 用例目录：`tests/`

## 机制

世界 BOSS 分赃账本把 BOSS 登记表、参与者贡献记录、贡献名次索引、掉落记录与分配摘要放在同一份共享状态里，共用同一份代际、编号与批量预算。登记 BOSS 后，玩家第一次贡献会自动加入并取得参与顺序，之后贡献累计并受单人上限约束；名次按贡献从高到低排列，贡献相同时按参与顺序排列。掉落登记为待分配；分配时按参与者人数均分，每位参与者取得基础份额，余数按参与顺序发给前面的参与者，一条掉落只能分配一次；分配摘要记录人数、基础份额与余数，参与者的份额由参与顺序稳定推出，分配后加入的玩家没有份额。批量分配按掉落登记顺序和配置预算分批推进；配置变更推进代际，合法快照恢复到新实例后，BOSS、贡献、名次、掉落、分配与计数都能继续推进。

## 可观测行为

- 参与者和掉落都很少时结果正常，参与记录涨到十万条后单次贡献计入与名次查询明显变慢、常驻内存持续上涨。
- 同一条掉落被两路同时分配时，两边都报成功，赏金总额多记一份。
- 贡献相同的参与者名次来回变化，名次索引不稳定。
- 分配之后再有人加入，旧掉落的份额也跟着变。
- 批量分配一轮翻看的条目随掉落总量增长，配置预算形同虚设。

## 两个目标

- 目标一：贡献与分赃一致。BOSS、贡献记录、名次索引、掉落与分配记录必须共用同一份参与顺序和同一份编号，同一条掉落只能分配一次，按参与顺序的均分与余数份额必须精确、既不漏发也不超发；空标识、重复 BOSS、零或负贡献、超过单人贡献上限、未知 BOSS、参与者已满、重复掉落、零或负掉落量、未知掉落、没有参与者的掉落与重复分配必须被拒绝且不改变既有记录。
- 目标二：宽输入下的分赃预算。参与记录达到十万时，单次贡献计入、单次名次查询与单轮批量分配的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次名次查询的候选比较不超过八次；每轮批量分配最多翻看配置规定的掉落条数，掉落再多也不得抬高单轮开销。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

构造函数返回可用对象。`Config`、`Generation`、`Boss`、`Bosses`、`BossCount`、`Contribution`、`Ranking`、`Rank`、`ParticipantCount`、`TotalContribution`、`Loot`、`Loots`、`LootCount`、`Allocation`、`Share`、`AwardsTotal`、`Stats` 只读当前状态；`Configure`、`RegisterBoss`、`AddContribution`、`AddLoot`、`AllocateLoot`、`AllocateBatch`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-world-boss-loot-split"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
