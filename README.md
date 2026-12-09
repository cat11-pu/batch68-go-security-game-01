# batch68-go-game-drop-table-seed

本批按 15 条测试模板。

- 模块路径：`gsb/batch68-go-game-drop-table-seed`
- 包名：`task`
- 实现文件：`drop_table_seed.go`
- 核心类型：`DropTableSet`
- 用例目录：`tests/`

## 机制

掉落表按物品与权重登记，每张表有独立的随机流：登记时给定一个种子，之后每次抽取沿着流前进一个位置，按累计权重挑出一件物品，并把本次取值与位置一起返回。同一种子、同一张表必须给出同一串结果；不同的表各自前进、互不干扰。表可以重新播种，重新播种后位置归零。整套表可以整体保存与恢复，恢复后对外可见的表定义、种子、位置与计数必须与保存时一致。

## 可观测行为

- 同一张表两次开箱给出完全一样的物品序列。
- 从检查点继续后，前几抽与检查点之前完全相同。
- 同一张表上两件物品几乎同时掉落时，相邻两个位置发出同一件物品。
- 抽取计数比实际发出的物品少。
- 某张表在检查点之后反复只出第一件物品。

## 两个目标

- 目标一：每个检查点之后继续抽取时，下一抽必须接在原来的抽取位置上，已经发出的序列不能重新发一遍；两张表各自推进时不得互相带偏；发出的物品必须来自登记过的条目与权重。
- 目标二：每次抽取只消耗一次随机取值，连续抽取的发货数量与取值次数严格对应；单张表的条目数与一次批量抽取的条数都受配置上限约束。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

构造函数返回可用对象；`Config`、`Seed`、`Position`、`Entries`、`Tables`、`Stats` 只读当前状态；`Configure`、`DefineTable`、`RemoveTable`、`Drop`、`DropBatch`、`Reseed`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-2p/batch68-go-game-drop-table-seed"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
