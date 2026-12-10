# batch68-go-game-inventory-repair-ledger

- 模块路径：`gsb/batch68-go-game-inventory-repair-ledger`
- 包名：`task`
- 实现文件：`inventory_repair_ledger.go`
- 核心类型：`Ledger`
- 用例目录：`tests/`

## 机制

装备修理账本把装备行、逐玩家耐久索引与修理库存放在同一份共享状态里，三者共用修订号、单次修理翻看预算与材料段。登记装备时写入满耐久并挂到所属玩家；受损按点数下调耐久并让索引换位；修理按缺口计算实际应用量与扣料量，库存不足时整笔拒绝；批量修理按耐久从低到高挑出同一玩家的装备逐件补满，库存用尽即停；转移把装备连同索引条目换到另一个玩家；移除摘掉整行并留下可折叠材料；整理折叠这些材料。实例可以整体保存与恢复，快照对调用方不透明。

## 可观测行为

- 装备很少时修理很快，装备涨到五万件后单次修理明显变慢、常驻内存持续上涨，翻看条目数也随总量增长。
- 同一件装备被两路同时修理时，两边都报成功，库存被扣两次而耐久只涨一份。
- 满耐久的装备仍被扣料，库存与耐久对不上。
- 移除装备后耐久索引里仍能查到它。
- 整理之后已经被移除的装备还能被列出来。

## 两个目标

- 目标一：耐久与库存一致。装备登记、受损、修理、批量修理、转移与移除之后，单件耐久、所属玩家的耐久索引与库存必须互相对得上，满耐久的装备不得再扣料，扣料与耐久上限之间不得出现一份材料换两次修复；同一件装备被两路同时修理时，只允许真正扣一份料。
- 目标二：宽输入下的修理预算。装备扩到五万件时，单次修理判定的 p99 不超过五毫秒，常驻内存不超过六十四兆，单次判定翻看的索引条目不超过配置上限。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

`NewLedger` 返回可用对象；`Config`、`Stock`、`ItemState`、`ItemsOf`、`DurabilityOf`、`WornItems`、`WornCount`、`OwnerSize`、`ItemCount`、`OwnerCount`、`LastRepair`、`LastBatch`、`LastCompaction`、`Summary`、`Stats`、`Generation` 只读当前状态；`Reconfigure`、`LoadStock`、`RegisterItem`、`RemoveItem`、`Repair`、`RepairAll`、`Damage`、`Transfer`、`Compact`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-game-inventory-repair-ledger"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
