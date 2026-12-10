# batch68-go-security-sysvipc-namespace-quota

- 模块路径：`gsb/batch68-go-security-sysvipc-namespace-quota`
- 包名：`task`
- 实现文件：`sysvipc_namespace_quota.go`
- 核心类型：`SysVIPCAuthority`
- 用例目录：`tests/`

## 机制

SysV IPC 命名空间权威把对象表、队列消息环与命名空间账放在同一份共享状态里。对象表保存标识、类别、所有者、名称、段大小、挂接数、段内容、队列消息与信号量值；命名空间账保存每个所有者的对象数与共享内存字节；票据表保存已经开始两段式创建但尚未提交的意向。三侧共用对象上限、各类名额、共享内存总量、单段上限、队列容量、票据名额与计数。

一段式创建同时核对对象名额、类别名额、单段上限、共享内存总量与名称占用；两段式准备只登记意向并占一个票据名额，不预留字节或表位，提交时必须按当时的对象表重新核对全部上限与名称，票据无论成功与否都关闭。段可以多次挂接与逐个释放，仍挂接的段不能删除；写入不得超过段大小；队列按容量收发，压缩丢弃已取走的前缀并把读取位置复位到剩余消息开头；信号量按增量调整且不得为负。删除对象归还共享内存字节。上限调整一律接受，存量对象不因收缩被裁剪，只有之后的创建按新上限判定；整体状态可以保存与恢复，恢复自身产出的快照不会因为存量超过当前上限而被判为错误，快照对调用方不透明。

## 题面

消息队列压缩之后，剩下还没取走的消息再也收不到；两段式创建在准备与提交之间被别的创建占走名额或耗尽共享内存后，提交仍然成功并越过上限；共享内存段上限从六十四个调到三十二个，存量的四十八个段还在用，整份保存后再恢复却被判为超限。

验收面一：每次创建都必须在提交时按当时的对象表重新核对对象名额、按类的名额、单段上限、共享内存总量与名称占用，准备阶段放行的意向不得让提交越过任何一道上限；队列压缩必须丢弃已取走的前缀并把读取位置复位到剩余消息的开头，压缩后剩余消息仍按原顺序可收；删除带挂接的段一律拒绝，段的写入不得超过段大小，信号量调整不得为负；调小对象、各类、单段、队列容量、共享内存总量与票据的上限一律接受，存量对象不得被裁剪，只有之后的创建按新上限判定；整份状态恢复必须接受自身产出的快照，即使快照里的对象或字节多于当前上限，也不得丢失、裁剪或判为错误；空所有者、空名称、未知类、重复名称、零或负大小、超单段上限、超队列容量、未知对象、错误类、空消息、队列满、队列空、未挂接的释放与仍挂接的删除一律拒绝且不改变现有状态。

验收面二：对象扩到五十万、共享内存累计到六十四兆时，单次创建、挂接、写入、收发与压缩的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次票据清扫翻看的条目不超过六十四条；两边的指标必须一起守住，单边好看不算数。；不得以放宽提交时的重核换取时延，也不得为保住配额一致而牺牲宽输入下的时延与内存。

可观测异常现象：

- 队列压缩后，剩余消息收不到。
- 两段式创建越过总配额或对象名额。
- 名称为空或已被占用时仍能创建。
- 上限调小后，恢复自产快照被判为超限。
- 对象一多，单次创建与压缩从微秒级涨到几十毫秒，内存只增不减。

## 对外方法

`NewSysVIPCAuthority` 返回可用对象；`Config`、`Generation`、`Object`、`Objects`、`ObjectsOfKind`、`ObjectCount`、`Segment`、`ReadSegment`、`Messages`、`Semaphore`、`OwnerUsage`、`Owners`、`Tickets`、`TicketCount`、`Summary`、`Stats`、`LastCreate`、`LastRemove`、`LastCompact` 只读当前状态；`Configure`、`CreateSegment`、`CreateQueue`、`CreateSemaphore`、`PrepareCreate`、`CommitCreate`、`AbortCreate`、`AttachSegment`、`DetachSegment`、`WriteSegment`、`SendMessage`、`ReceiveMessage`、`CompactQueue`、`SetSemaphore`、`RemoveObject`、`SweepTickets`、`Snapshot`、`Restore`、`Validate` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-4p/batch68-go-security-sysvipc-namespace-quota"
export GOCACHE=/home/admin/.cache/author-ipc
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
