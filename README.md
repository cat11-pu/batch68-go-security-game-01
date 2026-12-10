# batch68-go-security-image-attestation-ledger

- 模块路径：`gsb/batch68-go-security-image-attestation-ledger`
- 包名：`task`
- 实现文件：`image_attestation_ledger.go`
- 核心类型：`AttestationLedger`
- 用例目录：`tests/`

## 机制

镜像证明账本把证明存储与策略索引放在同一份共享状态里。策略登记时固定谓词类型；证明签发时必须绑定一个活跃策略与一个镜像，谓词类型要与策略一致，签发时刻同时记下有效期代际。每份证明带版本，校验、撤销与过期都要携带调用方看到的版本；证明只能被校验放行一次，放行时同时改写证明状态、策略名下的有效数与放行数、镜像名下的有效数与放行数。

证明存储、策略索引与镜像索引共用一份证明总额度、一份单镜像额度、一份单策略额度与一个保留代际。签发取得额度，撤销与过期释放额度；已放行、已撤销与已过期的证明保留为外壳，外壳在保留代际耗尽后由带预算的清理按签发顺序分批回收，回收时同步释放策略与镜像槽位，不再持有任何证明的镜像从索引中移除。

快照是一份不透明的自包含冻结件，携带配置、保留代际、账本级顺序号、策略记录、证明记录、镜像汇总与计数。用冻结件接续出来的实例，对签发、校验、撤销、过期与继续清理给出与源实例相同的答案；损坏、截断或前后不一致的冻结件整份拒绝，当前状态不变。

## 可观测行为

- 镜像与证明很少时每一步都很快；累计到五万份之后签发、校验与镜像汇总明显变慢，常驻内存持续上涨。
- 同一份证明在两处同时校验时，两边都显示成功，放行计数多出一次。
- 已经放行的证明还能再被校验。
- 错绑到另一个镜像的证明也能通过。
- 接续之后，接续前已经放行的证明又变回可校验。

## 两个验收面

验收面一：同一份证明的并发校验只允许一处落定，另一处必须拿到明确的已放行答复，放行计数与策略名下有效数只能变一次；窄名单下镜像归属、策略归属、证明版本与放行时刻逐项可核对，空镜像摘要、空证明标识、空策略、越界谓词、重复证明与错绑镜像或策略的拒绝率达到百分之百，接续之后不得把接续前已经放行的证明重新算作可校验。

验收面二：五万份证明与一万个镜像下，单次签发判定、单次校验判定与单次镜像汇总的 p99 都不超过两毫秒、常驻内存不超过六十四兆，单次判定对证明存储与策略索引的访问各不超过一次。两个验收面互相制约，不得为压低判定耗时放宽同一份证明的校验唯一性，也不得为保住唯一性把全部判定串行化而牺牲宽输入下的时延与内存。

## 对外方法

`NewAttestationLedger` 返回可用对象；`Config`、`Generation`、`PeekAttestation`、`ImageAttestations`、`ImageSummary`、`PolicySummary`、`RecentImages`、`PolicyCount`、`AttestationCount`、`ImageCount`、`Sequence`、`LastSweep`、`Stats` 只读当前状态；`Configure`、`RotateGeneration`、`RegisterPolicy`、`DropPolicy`、`Attest`、`Verify`、`RevokeAttestation`、`ExpireAttestation`、`Sweep`、`Validate`、`Snapshot`、`Restore` 在桩状态下返回未实现错误。

## 运行方式

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-3p/batch68-go-security-image-attestation-ledger"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下用例全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
