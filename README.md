# batch68-go-game-ability-charge-regen

本批按 15 条测试模板。

- 模块路径：`gsb/batch68-go-game-ability-charge-regen`
- 包名：`task`
- 实现文件：`ability_charge_regen.go`
- 核心类型：`ChargeRegen`
- 用例目录：`tests/`

## 机制

每个玩家为每个技能持有一份充能池：充能上限、当前充能、单格回复间隔，以及一份尚未走满一格的部分进度。游戏主循环按固定节拍推进回复：把距上次推进的时间累加进部分进度，每走满一个间隔补一格，补到上限为止，到顶后部分进度归零。消耗只扣一格；补满把当前充能拉回上限并把部分进度归零。技能可以注册、退场、调整回复间隔，注册表有活动数量上限。

整个实例可以整体保存与恢复。恢复后，对外可见的充能视图、上限、间隔、时间基准与计数必须与保存时一致，并继续接受消耗与补满。

## 可观测行为

- 重启之后，技能格长时间停在灰态，充能计数不再上涨。
- 同一节拍里两个玩家同时推进，同一个技能一次补出两格，甚至超过上限。
- 充能耗尽后无论等多久都提示充能不足。
- 保存前后技能列表、上限与间隔都对得上，但继续推进仍然不回复。

## 两个目标

- 目标一：充能账目一致。消耗只扣一格，补满回到上限，回复按间隔累加且不超过上限；未知或已退场的技能不得扣格；从保存点继续后，已经消耗的充能必须按原来的进度继续回复。
- 目标二：推进预算。每次推进只允许把整张充能表从头到尾走一遍，活动技能数量固定时，推进一次的工作量与推进次数无关；注册表最多容纳 8192 个活动技能。

两个目标互相制约，不得为达成一个牺牲另一个。

## 对外方法

构造函数返回可用对象；`Config`、`Now`、`ChargeState`、`Stats` 只读当前状态；`Configure`、`RegisterAbility`、`RetireAbility`、`TuneRefill`、`SpendCharge`、`RefillCharges`、`AdvanceRegen`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-2p/batch68-go-game-ability-charge-regen"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
