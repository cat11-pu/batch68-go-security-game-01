# batch68-go-security-captive-portal-session

- 模块路径：`gsb/batch68-go-security-captive-portal-session`
- 包名：`task`
- 实现文件：`captive_portal_session.go`
- 核心类型：`CaptivePortalSessions`
- 用例目录：`tests/`

## 机制

访问控制列表表、访客会话表、授权记录与放行决定缓存共用同一份会话上限、列表上限、生存期上限与逻辑时钟。列表一侧逐条保存网络名单与版本；会话一侧保存访客、列表版本与到期时刻；授权一侧保存每条会话的授权记录；判定一侧按访客保存放行结论与产生结论时的列表版本。逻辑时钟从一起步，会话到期按当前时钟与生存期计算。

授权按列表当前版本盖章并写入授权记录；更新列表把版本加一并让所有绑定该列表的会话跟随新版本，同时丢弃放行缓存；重新认证与换绑按列表当前版本重写会话与授权记录。放行判定只在缓存的列表版本等于会话当前版本时复用，否则按当前列表重算。撤销会话清掉缓存决定；清扫过期会话删除会话行、释放会话名额、删除授权记录并清掉缓存。整体状态可以保存与恢复，判定缓存不入快照、恢复后按需重算，快照对调用方不透明。

## 题面

访客会话的访问控制列表收紧之后，检查仍然按收紧前的网络名单放行；把整份会话与授权记录保存下来再恢复，同一条会话又回到旧名单；按预算清扫过期会话之后，新的访客被会话名额挡住，已经过期的会话却还留在授权记录里。

验收面一：访问控制列表更新后，旧名单不得继续放行，会话必须跟随列表的当前版本，缓存决定不得跨版本复用；每条会话与授权记录的列表版本必须一致，恢复之后也要一致；清扫过期会话必须同时释放会话名额、删除授权记录并清掉缓存决定，过期会话不得再生效；每个列表的版本、网络名单与会话数，每台访客的列表版本与到期时刻，以及活跃会话与配额必须逐项对账；空标识、空网络名单、重复网络、重复列表、重复授权、未知列表或访客、零生存期、超过生存期上限、重复撤销与越界配额一律拒绝且不改变现有状态。

验收面二：访客会话扩到二十万个、访问判定累计到一百万次时，单次放行判定、单次列表更新与单次过期清扫的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次判定与清扫翻看的条目不超过六十四条；两面必须同时满足，不得为压低耗时复用跨版本的放行决定，也不得为保住计数一致牺牲宽输入下的时延与内存。

可观测异常现象：列表收紧之后，第二次放行仍然按旧名单通过；保存再恢复之后，会话回到收紧前的名单；清扫之后过期的访客仍被算在活跃会话里，新的访客被名额挡住；访客一多，单次放行从微秒级涨到几十毫秒，放行决定常驻只增不减。

## 对外方法

`NewCaptivePortalSessions` 返回可用对象；`Config`、`Generation`、`Clock`、`ACL`、`ACLs`、`ACLCount`、`PreAuth`、`Session`、`Sessions`、`SessionCount`、`Authorization`、`Authorizations`、`AccessDecision`、`ExpiredSessions`、`ActiveSessions`、`Quota`、`Summary`、`Stats`、`LastACL`、`LastAuthorize`、`LastAccess`、`LastSweep`、`LastRevoke` 只读当前状态；`Configure`、`AdvanceClock`、`DefineACL`、`UpdateACL`、`SetPreAuth`、`AuthorizeGuest`、`Reauthenticate`、`UpdateGuestACL`、`CheckAccess`、`RevokeSession`、`SweepExpired`、`Snapshot`、`Restore`、`Validate` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-4p/batch68-go-security-captive-portal-session"
export GOCACHE=/home/admin/.cache/author-portal
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
