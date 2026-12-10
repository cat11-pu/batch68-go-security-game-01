# batch68-go-security-pkinit-preauthentication

- 模块路径：`gsb/batch68-go-security-pkinit-preauthentication`
- 包名：`task`
- 实现文件：`pkinit_preauthentication.go`
- 核心类型：`PKINITPreauthBroker`
- 用例目录：`tests/`

## 机制

初始认证代理把信任锚表、客户端证书登记与预认证密钥缓存放在同一份共享状态里。锚表保存导入的签发者与主体；客户端登记保存证书标识、链长、证书代、绑定锚、活动预认证密钥与已退役代际；票据表保存已经开始但尚未完成的预认证交换。三侧共用锚上限、客户端上限、链长上限、DH 组上限、票据名额与计数。

登记客户端要求锚已导入、链长在上限内，证书代从一起算；开始预认证要求客户端与 DH 组存在、绑定锚仍在且票据名额未满，票据绑定当时的证书代；完成预认证要求票据仍对应当前证书代、锚仍在且密钥材料非空，安装的预认证代取活动代与已退役代的较大者加一，旧的活动密钥先退役；登录要求证书代、锚、预认证代与密钥材料同时匹配，成功后该代际退役。证书换代与退役都抬高已退役代际，票据可以按扫描预算清扫，过期票据归还名额。调整上限一律接受，存量锚、客户端与活动密钥不因收缩被裁剪，只有之后的登记与预认证按新上限判定；整体状态可以保存与恢复，恢复时证书代与已退役代际只进不退，低于它们的活动密钥不恢复，自身产出的快照不会因存量超过调小后的上限而被拒绝。

## 题

证书换代之后，上一张证书换来的预认证密钥还能完成一次登录；信任锚被移除之后，绑在它上面的客户端仍然用旧密钥登录成功；把信任锚上限从四条调到两条，存量的三个锚仍在用，整份存下来再恢复却被判为超限。验收面一：预认证密钥必须同时绑定客户端证书代、信任锚与预认证代，证书换代、锚被移除或预认证代已被退役之后，旧密钥与旧代际一律拒绝登录；同一客户端的预认证代只增不减，已退役的代际不得再次分配，整份状态恢复时证书代与已退役代际只进不退，低于它们的活动密钥不得复活；调小信任锚、客户端、证书链、DH 组与票据的上限一律接受，存量锚、客户端与活动密钥不得被裁剪，只有之后的登记与预认证按新上限判定；整份状态恢复必须接受自身产出的快照，即使快照里的锚或客户端多于当前上限，也不得丢失或判为错误；过期的票据必须能被一轮清扫关掉并归还票据名额；空标识、空签发者、空主体、重复锚、未知锚、空客户端、空证书、零长链、超长链、重复客户端、未知 DH 组、重复 DH 组、空密钥材料、未知票据、错误密钥材料与错误代际一律拒绝且不改变现有状态。验收面二：客户端扩到二十万、活动预认证密钥累计到三十万条时，单次开始、完成、登录与退役的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次票据清扫翻看的条目不超过六十四条；功能与预算必须一起兑现，缺一边不能交付；既不能为了压缩时延而省掉证书代与预认证代的比较，也不能为了保住代际一致而让宽输入下的时延与内存失控。可观测异常现象：

- 证书换代后旧证书换来的密钥还能登录。- 信任锚被移除后绑定它的客户端仍能登录。- 预认证代被退役后又被重新分配，旧密钥再次可用。- 上限调小后，恢复自产快照被判为超限。- 客户端一多，单次开始与完成从微秒级涨到几十毫秒，活动密钥常驻只增不减。

## 对外方法

`NewPKINITPreauthBroker` 返回可用对象；`Config`、`Generation`、`TrustAnchor`、`TrustAnchors`、`TrustAnchorCount`、`DHGroup`、`DHGroups`、`DHGroupCount`、`Client`、`Clients`、`ClientCount`、`Certificate`、`Preauth`、`Tickets`、`TicketCount`、`Summary`、`Stats`、`LastPreauth`、`LastAuth`、`LastEvict` 只读当前状态；`Configure`、`ImportTrustAnchor`、`RemoveTrustAnchor`、`ImportDHGroup`、`RegisterClient`、`RotateCertificate`、`BeginPreauth`、`CompletePreauth`、`AbortPreauth`、`Authenticate`、`EvictPreauth`、`SweepTickets`、`Snapshot`、`Restore`、`Validate` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-4p/batch68-go-security-pkinit-preauthentication"
export GOCACHE=/home/admin/.cache/author-pkinit
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
