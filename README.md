# batch68-go-security-mac-verification-window

本批按 15 条测试模板。

- 模块路径：`gsb/batch68-go-security-mac-verification-window`
- 包名：`task`
- 实现文件：`mac_verification_window.go`
- 核心类型：`MACVerificationWindow`
- 用例目录：`tests/`

## 题目

面向链路报文的认证窗口。每条报文携带密钥标识、单调序号、载荷与认证标签；接收端按密钥维护一个滑动接受窗口。窗口内未出现过的序号可以通过，已出现过的序号按重复拒绝，低于窗口下界的序号按过期拒绝。密钥在安装时给出材料，退休后立即失效。

题面以反例起笔：本应被拒绝的旧报文在窗口前移后反而通过；窗口内从未出现过的合法报文被误判为过期；检查点回放后接收端崩溃或重新收下旧报文；消息集中到达时重复项被统计成多次通过。

两个目标：

- 目标一：窗口与认证结论必须正确。窗口内新序号放行、已见序号按重复拒绝、低于下界按过期拒绝；未知与退休密钥一律拒绝；认证标签不符不得进入窗口；检查点恢复后窗口进度、密钥材料、认证能力与计数逐项一致；不自洽的检查点整次拒绝且当前状态不变。
- 目标二：每次校验最多一次认证计算，窗口保留的序号标记不超过配置上限，不出现无界增长。两个目标互相制约，不得为达成一个牺牲另一个。

## 共享状态

1. 密钥表：密钥标识、密钥材料、活跃标记。
2. 每个密钥的窗口进度：下界、上界与窗口内已见序号。
3. 全局窗口代际，恢复后严格前进。
4. 统计：通过、拒绝、认证计算、安装、退休、滑动、恢复，以及活跃密钥数与保留序号数。

## 导出方法

```go
NewMACVerificationWindow(cfg WindowConfig) *MACVerificationWindow
Config() WindowConfig
Configure(cfg WindowConfig) error
Generation() uint64
InstallKey(keyID string, material []byte) error
RetireKey(keyID string) error
ComputeTag(keyID string, sequence uint64, payload []byte) ([]byte, error)
VerifyMAC(msg Message) (VerifyVerdict, error)
Window(keyID string) (KeyInfo, bool)
Keys() []string
Stats() WindowStats
Snapshot() ([]byte, error)
Restore(data []byte) error
```

`Configure`、`InstallKey`、`RetireKey`、`ComputeTag`、`VerifyMAC`、`Snapshot`、`Restore` 在桩状态下返回 `errNotImplemented`；构造函数与只读方法返回可用对象或当前字段。

## 行为要求

1. 配置：窗口大小、密钥上限与保留序号上限必须为正或非负，非法配置返回 `ErrBadConfig`，成功配置替换当前边界且不影响已安装密钥。构造函数对零值给出可用默认值。
2. 密钥：密钥标识与材料不得为空，活跃密钥不得重名，超过密钥上限返回 `ErrKeyCapacity`；退休未知密钥返回 `ErrUnknownKey`，退休后该密钥不再出现在查询中，也不再接受任何报文。
3. 认证标签：由 `ComputeTag` 按密钥材料、密钥标识、序号与载荷生成，同一输入必须稳定。`VerifyMAC` 对每条报文最多做一次认证计算；标签不符返回 `ErrTagMismatch`。
4. 窗口：第一条通过报文的序号成为上界，下界按窗口大小向前推导并饱和到零；后续更大的序号推高上界，下界只前进不后退，下界以下的已见记录不再保留。低于下界的序号返回 `ErrStaleSequence`，窗口内已出现过的序号返回 `ErrReplay`，窗口内未出现过的序号通过并记录。
5. 保留预算：所有密钥的已见序号总数不得超过配置上限；一次通过会使总数越界时返回 `ErrTrackedCapacity`，窗口进度、已见记录与计数均不变。
6. 拒绝语义：空密钥标识返回 `ErrInvalidArgument`，未知或已退休密钥返回 `ErrUnknownKey`；标签不符、过期与重复的报文都不得改变窗口上下界或已见记录，只能增加拒绝计数。
7. 统计：分别累计通过、拒绝、认证计算、安装、退休、滑动与恢复次数，并按当前密钥表派生活跃密钥数与保留序号数。
8. 检查点：序列化版本、代际、全部活跃密钥的材料与窗口进度、每条密钥的已见序号与累计统计。检查点必须覆盖恢复后继续验签所需的全部状态。
9. 恢复：只接受版本 1；密钥标识与材料非空、密钥不重名、下界不大于上界、已见序号位于上下界之间、单密钥已见数不超过窗口大小、密钥数不超过密钥上限、总保留数不超过保留预算，任一不满足返回 `ErrBadSnapshot` 且当前密钥表、窗口进度、代际与计数逐项不变。恢复成功后整体替换状态，代际取当前代际与检查点代际较大者加一，恢复计数加一。
10. 并发：所有导出方法可并发调用；一次校验看到的密钥、窗口与计数必须自洽，不得出现重复通过或计数丢失。

## 运行

```bash
cd "/mnt/d/CC-领域专项/工作区/batch68-go-2p/batch68-go-security-mac-verification-window"
export GOCACHE=/home/admin/.cache/go-build-2p
gofmt -w .
go build ./...
go vet ./...
go test ./... -count=1 -v
```

桩状态下 15 条测试全部失败（15 FAIL / 0 PASS / 0 SKIP），实现完成后应全部通过。
