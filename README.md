# batch68-go-security-sctp-association-cookie

- 模块路径：`gsb/batch68-go-security-sctp-association-cookie`
- 包名：`task`
- 实现文件：`sctp_association_cookie.go`
- 核心类型：`SCTPAssociations`
- 用例目录：`tests/`

## 机制

初始握手表、凭据表、关联表与多宿主地址表共用同一份关联上限、凭据预算、地址预算、生存期与逻辑时钟。初始握手一侧保存关联标识、客户端标签、客户端地址与已签发的凭据；凭据一侧保存服务端标签、签发时刻、到期时刻与安装标记，凭据本身携带全部字段，安装时可以只凭凭据内容判定；关联一侧保存服务端标签、退役标签、地址集合与主地址；地址一侧保存每个地址被哪些关联引用以及其中主地址的个数。

初始握手用客户端标签与至少一个地址开启；收到服务端标签后签发带生存期的凭据。安装关联要把凭据原样回显并复核生存期、服务端标签、是否已安装与关联名额，成功后把地址逐个挂进地址表。分片只接受关联当前的验证标签，重启换标签时把旧标签记为退役并永不接受。过期清理按逻辑时钟删除超期关联与超期凭据，删除关联时释放名额并把地址从地址表摘掉。整体状态可以保存与恢复，快照对调用方不透明。

## 题面

关联建立到一半，先清理一次已经过期的记录，再拿清理前发出的建立凭据安装关联仍然成功；同一个建立凭据还能安装第二次，旧验证标签继续收发分片；清理过期关联之后，地址表与关联名额没有跟着释放，新的关联被名额挡住。

验收面一：同一条建立凭据只允许建立一次关联，凭据超过生存期或用过之后安装一律拒绝；安装时必须复核凭据的生存期、服务端标签与是否已用；关联重启换验证标签之后，旧标签不得再发送或接收任何分片，只有当前标签有效；每条关联的验证标签、退役标签、地址集合与主地址，多宿主地址表与关联表，关联名额与凭据名额必须逐项对账；空标识、零客户端标签、零服务端标签、空地址、重复地址、重复初始握手、重复凭据、未知关联或凭据、标签不符、重复重启、空分片、未知地址、移除主地址与越界配额一律拒绝且不改变现有状态。

验收面二：关联扩到二十万条、分片累计到一百万条时，单次安装、单次重启与单次分片收发的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次安装与过期清理翻看的条目不超过六十四条；两面必须同时满足，不得为压低耗时放宽凭据的生存期与一次性，也不得为保住计数一致牺牲宽输入下的时延与内存。

可观测异常现象：清理之后，过期凭据仍能建立关联；同一条凭据第二次安装也成功；重启换标签之后，旧标签仍能收发；过期清理之后地址表与名额停在原处，新关联被名额挡住；关联一多，单次安装从微秒级涨到几十毫秒，地址与凭据记录常驻只增不减。

## 对外方法

`NewSCTPAssociations` 返回可用对象；`Config`、`Generation`、`Clock`、`Init`、`Inits`、`InitCount`、`Cookie`、`Cookies`、`CookieCount`、`Association`、`Associations`、`AssociationCount`、`Address`、`Addresses`、`AddressCount`、`Quota`、`Summary`、`Stats`、`LastInit`、`LastInstall`、`LastChunk`、`LastExpire` 只读当前状态；`Configure`、`AdvanceClock`、`SendInit`、`ReceiveInitAck`、`InstallAssociation`、`RestartAssociation`、`SendChunk`、`ReceiveChunk`、`AddAddress`、`RemoveAddress`、`SetPrimaryAddress`、`CloseAssociation`、`ExpireAssociations`、`Snapshot`、`Restore`、`Validate` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-4p/batch68-go-security-sctp-association-cookie"
export GOCACHE=/home/admin/.cache/author-sctp
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
