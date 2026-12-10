# batch68-go-infra-sparse-extent-trim

卷上三个 extent 清空之后发起一次异步裁剪，扫描报回三个候选；扫描已经结束、裁剪还没提交时，其中一块被重新分配并写入了新内容，提交之后那次写入归零，读回来是空的。裁剪预览拿到的候选位图改掉一位，下一轮扫描就把那一位指向的 extent 一起裁了。卷从检查点恢复之后，新分配的 extent 与更早的 extent 报出同一个分配代际，按代际判断先后彻底失效。

验收面一：裁剪提交只能释放扫描起点之前就已分配、且自扫描起没有写入的 extent，扫描结束后新分配或新写入的 extent 必须原样保留，内容、字节数与分配代际都不变；同一批候选按 extent 序号升序释放，单次提交不超过配置批量，没释放完的候选留到下一轮；裁剪预览返回的候选位图是副本，调用方改写它不得影响后续扫描、提交与查询；快照恢复之后 extent 表、分配代际与裁剪水位成对，每一条已分配 extent 的代际互不相同，水位等于最近一次提交裁剪产生的修订；未分配的 extent 上写入、清零或释放，越界序号，空载荷，超过 extent 容量的写入，未知扫描标识，过期代际的提交，重复提交，超出挂起计划容量一律拒绝且不改变现有状态。

验收面二：extent 扩到十万个、累计分配四十万次、同时挂起的裁剪扫描不超过四个时，单次分配、单次写入、单次扫描与单次提交的 p99 不超过五毫秒，裁剪吞吐不低于每秒二十万个 extent，常驻内存不超过六十四兆字节，单次判定翻看的 extent 不超过二百五十六条；每一轮裁剪提交之后空闲位图与 extent 表必须同步收缩，已释放的 extent 不得继续留在候选账上；两面必须同时满足，不得为压低耗时省掉逐位核对与代际比对，也不得为保住代际成对把每次提交做成全表重扫。

可观测异常现象：扫描结束后新分配并写入的 extent 在提交裁剪后内容归零，读回是空的，报告却只显示裁掉了两个；预览返回的位图改一位，之后提交就多裁了那一位对应的 extent；从检查点恢复后，新分配的 extent 与更早的 extent 拿到同一个分配代际，按代际判断新旧全部失效；同一批候选两次提交的释放顺序不同，序号从小到大与从大到小的插入顺序给出两种结果；extent 一多，单次扫描与提交从微秒级涨到几十毫秒，位图常驻随已释放的 extent 一起增长。

- 模块路径：`gsb/batch68-go-infra-sparse-extent-trim`
- 包名：`task`
- 实现文件：`sparse_extent_trim.go`
- 核心类型：`SparseExtentTrim`
- 用例目录：`tests/`

## 机制

稀疏卷把 extent 表与裁剪位图放在同一份共享状态里。extent 表一侧逐槽保存载荷字节数、分配代际与写入次数；裁剪位图一侧为每一轮挂起的扫描保存候选集合与扫描起点。两个子系统共用同一份 extent 预算、挂起预算、检查点保留数、分配序列、裁剪水位、代际与计数。

分配取最低的空槽并给出一个此前没有出现过的分配代际；写入把载荷追加进已分配的 extent，清零把载荷丢掉而保留槽位与代际，释放把槽位还回空闲池。异步扫描把没有载荷的 extent 记为候选，并记住扫描开始时的分配序列；提交时逐位复核，只有仍在扫描起点之前分配、且自扫描起没有写入的候选才会被释放，扫描之后重新分配或重新写入的 extent 一律保留；每轮提交最多释放配置批量，其余的留到下一轮，释放顺序按序号升序。预览返回位图的副本。检查点记录裁剪水位、存活数与修订；快照带配置、extent 表、分配序列、水位、检查点与计数，恢复后逐项一致，坏载荷整份拒绝。

## 对外方法

`NewSparseExtentTrim` 返回可用对象；`Config`、`Generation`、`ExtentCount`、`LiveCount`、`FreeCount`、`Extent`、`Extents`、`TrimPreview`、`PendingTrims`、`TrimWatermark`、`Checkpoints`、`Summary`、`Stats`、`LastTrim`、`LastWrite` 只读当前状态；`Configure`、`Allocate`、`Write`、`Zero`、`Free`、`BeginTrim`、`CommitTrim`、`AbortTrim`、`Checkpoint`、`Snapshot`、`Restore`、`Validate` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-4p/batch68-go-infra-sparse-extent-trim"
export GOCACHE=/home/admin/.cache/author-sparse-extent
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
