# batch68-go-security-wpa3-sae-handshake

- 模块路径：`gsb/batch68-go-security-wpa3-sae-handshake`
- 包名：`task`
- 实现文件：`wpa3_sae_handshake.go`
- 核心类型：`SAEHandshakeGuard`
- 用例目录：`tests/`

## 机制

SAE 组表、抗洪泛令牌账与 PMKSA 缓存共用同一份站点、组、凭据预算与口令代际。组表一侧逐组保存配置口令、注册时的口令代际与站点数；令牌一侧保存已发放令牌、消耗标记、清扫水位与下一序号；凭据一侧保存每条 PMKSA 的口令代际、使用次数与关联状态。三侧共享站点上限、组上限、凭据预算、令牌预算与翻看预算。

口令代际从第一代开始，只允许按调用方观察到的代际严格前进。组与站点登记时盖上当前代际。握手分两段：第一段校验站点、令牌与代际并观察当前代，第二段复核当前代际仍等于观察代后写入 PMKSA；代际在两段之间变化则第二段被拒。凭据只有与当前代际一致时才能重新关联，旧代凭据留在缓存但不可用。令牌一次一用，按预算清扫时把水位抬到被扫掉的最高序号，被扫掉的令牌无论是否用过都作废。凭据缓存按预算压缩，优先淘汰未关联的旧条目。整体状态可以保存与恢复，恢复不会把口令代际倒退，快照对调用方不透明。

## 题面

口令代际从第一代推进到第二代之后，用上一代缓存下来的会话凭据重新关联仍然成功；握手进行到第二阶段时口令代际已经变化，第二阶段仍然落库并把旧代凭据写进缓存；按预算清扫抗洪泛令牌之后，再拿已经被清掉的令牌发起握手仍然通过。

验收面一：口令代际严格前进，只有与当前口令代际一致的会话凭据可以重新关联，旧代凭据、旧代开启的握手与旧代令牌一律失效；整体状态保存后恢复不得把口令代际退回，旧代凭据在恢复之后仍然不能重新关联；两段式握手必须在第二阶段重新核对开启时观察到的口令代际，代际变化之后第二阶段必须拒绝且不写入凭据；同一令牌只允许开启一次握手，清扫必须把被扫掉的令牌彻底作废，任何被清掉的令牌都不能再次使用；每个组的代际与站点数、每台站点的凭据与关联状态、令牌水位与缓存条目数必须逐项对账；空标识、空口令、重复组、重复站点、未知组或站点、零组号、未发令牌、已用令牌、被清扫令牌、重复开启握手、空提交或空确认、未知握手、旧代凭据重新关联、重复关联、未关联解关联与越界配额一律拒绝且不改变现有状态。

验收面二：站点扩到二十万台、握手累计到一百万次时，单次开启、单次完成与单次重新关联的 p99 不超过五毫秒，常驻内存不超过一百二十八兆，单次完成、关联与按预算清扫翻看的条目不超过六十四条；两面必须同时满足，不得为压低耗时放宽口令代际变化后的旧凭据作废，也不得为保住计数一致牺牲宽输入下的时延与内存。

可观测异常现象：口令代际变化之后，恢复整体状态会让旧代凭据重新可用；握手第一阶段与第二阶段之间换了口令，第二阶段仍然缓存旧代凭据；被清扫掉的抗洪泛令牌还能开启握手；令牌与凭据一多，单次完成从微秒级涨到几十毫秒，缓存常驻只增不减。

## 对外方法

`NewSAEHandshakeGuard` 返回可用对象；`Config`、`Generation`、`PasswordEpoch`、`Group`、`Groups`、`GroupCount`、`STA`、`STAs`、`STACount`、`Token`、`Tokens`、`TokenCount`、`Handshake`、`PendingHandshakes`、`PMKSA`、`PMKSAs`、`PMKSACount`、`AssociatedSTAs`、`AssociatedCount`、`Summary`、`Stats`、`LastToken`、`LastHandshake`、`LastPMKSA`、`LastAssoc`、`LastSweep` 只读当前状态；`Configure`、`ChangePassword`、`RegisterGroup`、`RegisterSTA`、`IssueToken`、`BeginHandshake`、`FinishHandshake`、`AbortHandshake`、`HandshakeOnce`、`Associate`、`Disassociate`、`SweepTokens`、`CompactPMKSA`、`Snapshot`、`Restore`、`Validate` 在桩状态下返回未实现错误。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-4p/batch68-go-security-wpa3-sae-handshake"
export GOCACHE=/home/admin/.cache/author-sae
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
