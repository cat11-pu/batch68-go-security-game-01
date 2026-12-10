# batch68-go-security-scim-group-sync

- 模块路径：`gsb/batch68-go-security-scim-group-sync`
- 包名：`task`
- 实现文件：`scim_group_sync.go`
- 核心类型：`GroupSyncIndex`
- 用例目录：`tests/`

## 机制

身份目录把组目录与成员索引放在同一份共享状态里。每个组有状态、版本、成员数、登记顺序与同步时刻，每个成员有一条反向关系记录它属于哪些组。组目录与成员索引共用一份索引级顺序号、一份成员关系总额度和一个保留代际：每次登记、同步、加入和移出都取得下一个顺序号；同步先校验调用方看到的组版本，再把新名单与旧名单的差量应用到组记录和成员索引上；组成员列表与成员所属组列表必须同时可见。

组被停用时，同步与成员变更都被拒绝，同时记下它进入可回收状态的代际。保留代际耗尽后，带预算的清理按组登记顺序分批回收停用组及其成员关系，每轮最多翻看配置允许的组数，并从中断处继续；尚未到期的停用组保持原样。

快照是一份不透明的自包含冻结件，携带配置、保留代际、索引级顺序号、组记录、成员关系与计数。用冻结件接续出来的实例，对登记、同步、查询与继续清理给出与源实例相同的答案；损坏、截断或前后不一致的冻结件整份拒绝，当前状态不变。

## 可观测行为

- 组与成员关系很少时，同步和反查都很快；规模上来后，同样的操作明显变慢，常驻内存持续上涨。
- 同一个组的两路同步同时到达时，两边都可能显示成功，版本多跳一次而成员只落下一份。
- 撤下成员后，成员反查里仍然挂着这个组。
- 组被停用后，同步仍然写得进去。
- 接续之后，接续前已经同步好的版本号回退。

## 两个验收面

验收面一：同一个组的并发同步只允许一处落定，另一处必须拿到明确的旧版本答复；窄名单下成员归属、组版本、登记顺序与同步时刻逐项可核对，空组标识、空成员、超长标识、重复成员与越界名单的拒绝率达到百分之百，接续之后不得把接续前已撤下的成员重新算作在组。

验收面二：五万个组与二十万条成员关系下，单次同步判定、单次组成员查询与单次成员反查的 p99 都不超过五毫秒、常驻内存不超过六十四兆，单次判定对组存储与成员索引的访问各不超过一次。两个验收面互相制约，不得为压低判定耗时放宽同一组的同步唯一性，也不得为保住唯一性把全部判定串行化而牺牲宽输入下的时延与内存。

## 对外方法

`NewGroupSyncIndex` 返回可用对象；`Config`、`Generation`、`Group`、`Groups`、`RecentGroups`、`GroupMembers`、`MemberGroups`、`IndexSummary`、`GroupCount`、`MemberLinkCount`、`Sequence`、`LastSweep`、`Stats` 只读当前状态；`Configure`、`RotateGeneration`、`RegisterGroup`、`DropGroup`、`SyncGroup`、`AddMember`、`RemoveMember`、`DeactivateGroup`、`ReactivateGroup`、`PeekGroup`、`Sweep`、`Verify`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行方式

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-security-scim-group-sync"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
